<?php
declare(strict_types=1);

require_once __DIR__ . '/bridge.php';

const IG_TASK_QUEUE = '/usr/local/emhttp/plugins/dynamix/include/TaskQueue.php';
const IG_TASK_COMMAND = 'impactguard-capture';
const IG_ACTIVITY_CHANNEL = 'impactguard-capture';
const IG_NGINX_SOCKET = '/var/run/nginx.socket';
const IG_NOTIFY_COMMAND = '/usr/local/emhttp/plugins/dynamix/scripts/notify';
const IG_NOTIFY_POLICY = '/boot/config/plugins/impactguard/notifications.cfg';
const IG_CAPTURE_RESULT_DIR = '/run/impactguard';
const IG_CAPTURE_RESULT_TTL = 120;
const IG_CAPTURE_HISTORY_WARNING = 'Inventory refreshed. The history copy could not be saved.';

function ig_native_release(): string
{
    $metadata = @file_get_contents('/etc/unraid-version', false, null, 0, 256);
    return is_string($metadata) && preg_match('/^version="?([0-9]+\.[0-9]+\.[0-9]+)"?\r?$/m', $metadata, $match) === 1
        ? $match[1] : '';
}

function ig_native_task_supported(string $release, bool $queueAvailable, bool $workerAvailable): bool
{
    return preg_match('/\A7\.4\.[0-9]+\z/', $release) === 1 && $queueAvailable && $workerAvailable;
}

function ig_task_queue_available(): bool
{
    return ig_native_task_supported(ig_native_release(), is_file(IG_TASK_QUEUE), is_executable(__DIR__ . '/scripts/' . IG_TASK_COMMAND));
}

function ig_load_task_queue(): bool
{
    if (!ig_task_queue_available()) {
        return false;
    }
    global $docroot;
    $docroot ??= '/usr/local/emhttp';
    require_once IG_TASK_QUEUE;
    return function_exists('task_create') && function_exists('task_read');
}

function ig_native_task_id(mixed $id): bool
{
    return is_string($id) && preg_match('/\A[a-f0-9]{13}\z/', $id) === 1;
}

function ig_native_task_result(mixed $task, ?string $id = null): ?array
{
    if (!is_array($task) || !ig_native_task_id($task['id'] ?? null) || ($id !== null && $task['id'] !== $id) ||
        ($task['type'] ?? '') !== 'plugins' || ($task['cmd'] ?? '') !== IG_TASK_COMMAND ||
        ($task['plg'] ?? '') !== 'impactguard') {
        return null;
    }
    $status = $task['status'] ?? '';
    if ($status === 'aborting') {
        $status = 'running';
    }
    if (!in_array($status, ['queued', 'running', 'done', 'error'], true)) {
        return null;
    }
    return ['status' => $status, 'task_id' => $task['id']];
}

function ig_create_capture_task(callable $create): ?array
{
    // All native parameters are constants. The WebGUI resolves this command
    // inside plugin scripts and appends its own "nchan" argument.
    return ig_native_task_result($create('plugins', IG_TASK_COMMAND, ig_t('Refresh ImpactGuard inventory'),
        'impactguard', '', 0, 0));
}

function ig_capture_task_outcome(?array $response): ?string
{
    if (($response[0] ?? 0) === 429) {
        return 'rate-limited';
    }
    if (($response[0] ?? 0) !== 200 || strlen($response[2]) > 256) {
        return null;
    }
    $body = json_decode($response[2], true, 3);
    return ($body['status'] ?? null) === 'ok' && ($body['warning'] ?? null) === IG_CAPTURE_HISTORY_WARNING
        ? 'history-warning' : null;
}

function ig_capture_result_path(array $task, string $directory): ?string
{
    if (ig_native_task_result($task) === null || !is_int($task['started'] ?? null) || $task['started'] <= 0 ||
        !function_exists('posix_geteuid')) {
        return null;
    }
    $stat = @lstat($directory);
    if ($stat === false || ($stat['mode'] & 0177777) !== 0040700 || $stat['uid'] !== posix_geteuid()) {
        return null;
    }
    return $directory . '/.capture-task-' . $task['id'];
}

function ig_save_capture_task_outcome(array $task, string $outcome, string $directory = IG_CAPTURE_RESULT_DIR): void
{
    $path = ig_capture_result_path($task, $directory);
    if ($path === null || ($task['status'] ?? null) !== 'running' || !in_array($outcome, ['rate-limited', 'history-warning'], true)) {
        return;
    }
    // Unraid stores done/error but discards the worker result. Save only fixed
    // detail for this task under the plugin's existing private runtime directory.
    $temporary = @tempnam($directory, '.capture-task-write-');
    if ($temporary === false) {
        return;
    }
    try {
        $record = $task['started'] . "\n" . $outcome . "\n";
        if (dirname($temporary) === $directory && @file_put_contents($temporary, $record) === strlen($record)) {
            @rename($temporary, $path);
        }
    } finally {
        if (is_file($temporary)) {
            @unlink($temporary);
        }
    }

    // Keep the files long enough for concurrent WebGUI tabs to poll the same
    // task. The package also removes this prefix on uninstall.
    $expired = time() - IG_CAPTURE_RESULT_TTL;
    $entries = @opendir($directory);
    if ($entries === false) {
        return;
    }
    try {
        for ($i = 0; $i < 512 && ($name = readdir($entries)) !== false; ++$i) {
            if (preg_match('/\A\.capture-task-(?:[a-f0-9]{13}|write-[a-zA-Z0-9]+)\z/', $name) !== 1) {
                continue;
            }
            $candidate = $directory . '/' . $name;
            $stat = @lstat($candidate);
            if ($stat !== false && ($stat['mode'] & 0177777) === 0100600 && $stat['uid'] === posix_geteuid() && $stat['mtime'] < $expired) {
                @unlink($candidate);
            }
        }
    } finally {
        closedir($entries);
    }
}

function ig_read_capture_task_outcome(array $task, string $directory = IG_CAPTURE_RESULT_DIR): ?string
{
    $path = ig_capture_result_path($task, $directory);
    $expected = match ($task['status'] ?? null) {
        'done' => 'history-warning',
        'error' => 'rate-limited',
        default => null,
    };
    if ($path === null || $expected === null) {
        return null;
    }
    $stat = @lstat($path);
    $now = time();
    if ($stat === false || ($stat['mode'] & 0177777) !== 0100600 || $stat['uid'] !== posix_geteuid() || $stat['size'] > 64 ||
        $stat['mtime'] < max($task['started'], $now - IG_CAPTURE_RESULT_TTL) || $stat['mtime'] > $now) {
        return null;
    }
    $record = @file_get_contents($path, false, null, 0, 65);
    return $record === $task['started'] . "\n" . $expected . "\n" ? $expected : null;
}

function ig_publish_capture_hint(): void
{
    ig_publish_native(IG_ACTIVITY_CHANNEL, 'ready');
}

function ig_publish_native(string $channel, string $message): void
{
    // Messages contain no host identities or capture
    // details. The WebGUI's native publisher can restart nginx on failure;
    // this optional hint uses the same socket with a bounded best effort.
    if (!in_array($channel, [IG_ACTIVITY_CHANNEL, 'plugins'], true) ||
        !function_exists('curl_init') || !file_exists(IG_NGINX_SOCKET) || is_file('/tmp/publishPaused')) {
        return;
    }
    $curl = curl_init('http://localhost/pub/' . $channel . '?buffer_length=1');
    if ($curl === false) {
        return;
    }
    curl_setopt_array($curl, [
        CURLOPT_UNIX_SOCKET_PATH => IG_NGINX_SOCKET,
        CURLOPT_POST => true,
        CURLOPT_POSTFIELDS => $message,
        CURLOPT_CONNECTTIMEOUT_MS => 250,
        CURLOPT_TIMEOUT_MS => 750,
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_FAILONERROR => true,
    ]);
    curl_exec($curl);
    curl_close($curl);
}

function ig_native_cli(): bool
{
    return PHP_SAPI === 'cli' && function_exists('posix_geteuid') && posix_geteuid() === 0;
}

function ig_notifications_enabled(string $path = IG_NOTIFY_POLICY): bool
{
    // The opt-in is a literal flag in a fixed file on the boot device.
    if (!is_file($path) || is_link($path)) {
        return false;
    }
    $setting = @file_get_contents($path, false, null, 0, 65);
    return is_string($setting) && strlen($setting) <= 64 && trim($setting) === 'enabled=yes';
}

function ig_native_notification(string $reason, bool $enabled): ?array
{
    if (!$enabled) {
        return null;
    }
    $label = match ($reason) {
        'pool-degraded' => ig_t('ImpactGuard observed a degraded storage pool.'),
        'array-emulated' => ig_t('ImpactGuard observed an emulated array slot.'),
        'mount-missing' => ig_t('ImpactGuard verified a missing workload path.'),
        default => '',
    };
    if ($label === '') {
        return null;
    }
    return [IG_NOTIFY_COMMAND, '-e', 'ImpactGuard', '-s', $label, '-d', $label,
        '-i', 'warning', '-l', '/ImpactGuard', '-x', 'add'];
}
