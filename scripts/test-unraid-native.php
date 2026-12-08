<?php
declare(strict_types=1);
require_once __DIR__ . '/../integrations/unraid7/web/native.php';

function check_native(bool $condition, string $label): void
{
    if (!$condition) {
        throw new RuntimeException($label);
    }
}

foreach (['7.2.9', '7.3.6', '7.4.1-rc.1', ''] as $release) {
    check_native(!ig_native_task_supported($release, true, true), 'Native task support must be version-gated');
}
check_native(ig_native_task_supported('7.4.1', true, true), 'Unraid 7.4.1 task support');
check_native(!ig_native_task_supported('7.4.1', false, true), 'Missing task queue must allow the fallback');
check_native(!ig_native_task_supported('7.4.1', true, false), 'Missing command must allow the fallback');

$payload = ['type' => 'plugins', 'cmd' => IG_TASK_COMMAND, 'plg' => 'impactguard',
    'id' => '123456789abcd', 'status' => 'queued', 'pid' => 12345, 'log' => 'private fixture field'];
check_native(ig_create_capture_task(static function (...$arguments) use ($payload) {
    check_native($arguments === ['plugins', 'impactguard-capture', 'Refresh ImpactGuard inventory',
        'impactguard', '', 0, 0], 'Native task arguments must be fixed and deduplicated');
    return $payload;
}) === ['status' => 'queued', 'task_id' => '123456789abcd'], 'Task response must omit process and log fields');
foreach (['type' => 'docker', 'cmd' => 'other-capture', 'plg' => 'dynamix', 'id' => '../../secrets', 'status' => 'unknown'] as $key => $value) {
    check_native(ig_native_task_result(array_replace($payload, [$key => $value])) === null,
        'Invalid or unrelated native task must stay private');
}
check_native(ig_native_task_result($payload, '123456789abce') === null, 'Task identity must match the requested identity');
check_native(ig_native_task_result(array_replace($payload, ['status' => 'aborting']))['status'] === 'running',
    'Wait until the native queue finishes stopping an aborted task');

$config = tempnam(sys_get_temp_dir(), 'impactguard-native-');
try {
    check_native($config !== false && !ig_notifications_enabled($config), 'Native notifications are disabled by default');
    file_put_contents($config, "enabled=yes\n");
    check_native(ig_notifications_enabled($config), 'Exact local opt-in enables notifications');
    file_put_contents($config, 'enabled=yes' . str_repeat(' ', 64) . 'invalid');
    check_native(!ig_notifications_enabled($config), 'Oversized opt-in must fail closed');
} finally {
    if ($config !== false) {
        unlink($config);
    }
}
check_native(ig_native_notification('pool-degraded', false) === null, 'Disabled policy must not use native notifier');
check_native(ig_native_notification('private fixture path', true) === null, 'Unrecognized reason must not become a notification');
foreach (['pool-degraded', 'array-emulated', 'mount-missing'] as $reason) {
    $command = ig_native_notification($reason, true);
    check_native($command !== null && $command[0] === IG_NOTIFY_COMMAND &&
        array_slice($command, -4) === ['-l', '/ImpactGuard', '-x', 'add'], 'Eligible alert uses fixed native notifier fields');
}
echo "Native task and opt-in notification fixtures passed.\n";

$source = __DIR__ . '/../integrations/unraid7/web';
$fixture = sys_get_temp_dir() . '/impactguard-native-' . bin2hex(random_bytes(8));
mkdir($fixture, 0700);
mkdir($fixture . '/scripts', 0700);
try {
    copy($source . '/bridge.php', $fixture . '/bridge.php');
    copy($source . '/i18n.php', $fixture . '/i18n.php');
    file_put_contents($fixture . '/scripts/impactguard-capture', '#!/bin/bash' . "\n");
    chmod($fixture . '/scripts/impactguard-capture', 0700);
    $native = strtr(file_get_contents($source . '/native.php'), [
        "'/etc/unraid-version'" => var_export($fixture . '/version', true),
        "'/var/run/nginx.socket'" => var_export($fixture . '/missing-nginx.socket', true),
        "'/usr/local/emhttp/plugins/dynamix/include/TaskQueue.php'" => var_export($fixture . '/queue.php', true),
        // The Unix executable mode is asserted for every packaged worker.
        // The Windows PHP fixture has no executable mode for this script.
        'is_executable(__DIR__' => (PHP_OS_FAMILY === 'Windows' ? 'is_file(__DIR__' : 'is_executable(__DIR__'),
    ]);
    file_put_contents($fixture . '/native.php', $native);
    file_put_contents($fixture . '/queue.php', <<<'PHP'
<?php
function task_create($type, $command, $title, $plugin, $action, $start, $button) {
    return ['id' => '123456789abcd', 'status' => 'running', 'type' => $type, 'cmd' => $command, 'plg' => $plugin];
}
function task_read($id) {
    return ['id' => $id, 'status' => 'done', 'type' => 'plugins', 'plg' => 'impactguard',
        'cmd' => $id === '123456789abcd' ? 'impactguard-capture' : 'another-command'];
}
PHP);
    file_put_contents($fixture . '/api.php', strtr(file_get_contents($source . '/api.php'), [
        'ig_has_webgui_session()' => 'fixture_session()',
        'ig_host_checked_csrf()' => 'fixture_csrf()',
        'ig_run(' => 'fixture_run(',
    ]));
    file_put_contents($fixture . '/request.php', <<<'PHP'
<?php
$_SERVER['REQUEST_METHOD'] = $argv[1];
$_SERVER['QUERY_STRING'] = $argv[2];
$_POST = json_decode($argv[5], true);
function fixture_session(): bool { global $argv; return $argv[3] === '1'; }
function fixture_csrf(): bool { global $argv; return $argv[4] === '1'; }
function fixture_run(array $args, int $timeout): array {
    return [200, '', json_encode(['status' => 'ok', 'worker' => $args])];
}
register_shutdown_function(static function (): void { fwrite(STDERR, (string) (http_response_code() ?: 200)); });
require __DIR__ . '/api.php';
PHP);
    $request = static function (string $method, string $query, bool $session = true, bool $csrf = true, array $post = []) use ($fixture): array {
        $process = proc_open([PHP_BINARY, $fixture . '/request.php', $method, $query, (string) (int) $session,
            (string) (int) $csrf, json_encode($post)], [['pipe', 'r'], ['pipe', 'w'], ['pipe', 'w']], $pipes);
        check_native(is_resource($process), 'Start isolated native API fixture');
        fclose($pipes[0]);
        $body = stream_get_contents($pipes[1]);
        fclose($pipes[1]);
        $status = stream_get_contents($pipes[2]);
        fclose($pipes[2]);
        check_native(proc_close($process) === 0 && preg_match('/\A[1-5][0-9]{2}\z/', $status) === 1,
            'Native API fixture returns a valid status');
        return [(int) $status, json_decode($body, true)];
    };
    file_put_contents($fixture . '/version', "version=\"7.4.1\"\n");
    check_native($request('GET', 'route=activity', false)[0] === 401, 'Activity requires a WebGUI login');
    check_native($request('GET', 'route=activity&node=arbitrary')[0] === 400, 'Activity does not accept selectors');
    check_native($request('GET', 'route=activity')[1]['worker'] === ['host-activity'], 'Activity uses fixed worker arguments');
    check_native($request('POST', 'route=refresh-task', true, false)[0] === 403, 'Queuing requires native CSRF protection');
    check_native($request('POST', 'route=refresh-task', true, true, ['path' => '/mnt/private-fixture'])[0] === 400,
        'Queuing rejects arbitrary input');
    check_native($request('POST', 'route=refresh-task') === [202, ['status' => 'queued', 'task_id' => '123456789abcd']],
        'Supported Unraid queues only the ImpactGuard capture');
    check_native($request('GET', 'route=refresh-task&task=123456789abcd') === [200, ['status' => 'done', 'task_id' => '123456789abcd']],
        'Task status is available for the ImpactGuard capture');
    check_native($request('GET', 'route=refresh-task&task=123456789abce')[0] === 404, 'Other native jobs stay private');
    check_native($request('GET', 'route=refresh-task&task=../private-fixture')[0] === 400, 'Task IDs are validated before lookup');
    file_put_contents($fixture . '/version', "version=\"7.3.6\"\n");
    check_native($request('POST', 'route=refresh-task') === [200, ['status' => 'ok', 'worker' => ['capture-unraid']]],
        'Older Unraid uses the fixed foreground capture');
} finally {
    foreach (['api.php', 'bridge.php', 'i18n.php', 'native.php', 'queue.php', 'request.php', 'version', 'scripts/impactguard-capture'] as $file) {
        if (is_file($fixture . '/' . $file)) {
            unlink($fixture . '/' . $file);
        }
    }
    rmdir($fixture . '/scripts');
    rmdir($fixture);
}
echo "Authenticated native activity, task queue, and fallback request fixtures passed.\n";
