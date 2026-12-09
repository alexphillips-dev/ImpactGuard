<?php
declare(strict_types=1);

require_once __DIR__ . '/i18n.php';

const IG_BINARY = '/usr/local/libexec/impactguard/impactguard';
const IG_WEB_ROOT = '/plugins/impactguard';
const IG_INDEX = '/usr/local/libexec/impactguard/index.html';
const IG_PREPEND = '/usr/local/emhttp/webGui/include/local_prepend.php';
const IG_RUNTIME_DIR = '/run/impactguard';
const IG_WEB_READ_SLOTS = 6;
const IG_ICON_CACHES = [
    '/usr/local/emhttp/state/plugins/dynamix.docker.manager/images',
    '/var/lib/docker/unraid/images',
];

function ig_has_webgui_session(): bool
{
    if (!is_string($_COOKIE[session_name()] ?? null)) {
        return false;
    }
    if (session_status() === PHP_SESSION_ACTIVE) {
        $accepted = isset($_SESSION['unraid_login']);
        session_write_close();
        return $accepted;
    }
    if (!@session_start(['read_and_close' => true, 'use_strict_mode' => 1, 'use_only_cookies' => 1])) {
        return false;
    }
    return isset($_SESSION['unraid_login']);
}

function ig_host_checked_csrf(): bool
{
    // The native prepend verifies the POST form token before execution and
    // removes it from $_POST. Require that control to have actually run.
    if (($_SERVER['SCRIPT_NAME'] ?? '') !== IG_WEB_ROOT . '/api.php') {
        return false;
    }
    $nativePrepend = realpath(IG_PREPEND);
    return is_string($nativePrepend) && in_array($nativePrepend, get_included_files(), true);
}

function ig_query(string $query, array $allowed, array $valueLimits = []): ?array
{
    if ($query === '' || strlen($query) > 4096) {
        return null;
    }
    $params = [];
    foreach (explode('&', $query) as $part) {
        $pieces = explode('=', $part, 2);
        if (count($pieces) !== 2 || preg_match('/%(?![0-9a-fA-F]{2})/', $part) === 1) {
            return null;
        }
        [$key, $value] = array_map('urldecode', $pieces);
        if (!in_array($key, $allowed, true) || isset($params[$key]) || strlen($value) > ($valueLimits[$key] ?? 512)) {
            return null;
        }
        $params[$key] = $value;
    }
    return $params;
}

function ig_cached_container_icon(string $name, array $caches = IG_ICON_CACHES): ?array
{
    // Docker Manager checks its WebGUI cache first and persists the same bytes under Docker's data root.
    if (!function_exists('posix_geteuid')) {
        return null;
    }
    $uid = posix_geteuid();
    $maxBytes = 1024 * 1024;
    foreach ($caches as $cache) {
        $directory = realpath($cache);
        $directoryStat = is_string($directory) ? @lstat($directory) : false;
        if ($directoryStat === false || ($directoryStat['mode'] & 0170022) !== 0040000 || $directoryStat['uid'] !== $uid) {
            continue;
        }
        $path = $directory . '/' . $name . '-icon.png';
        $entry = @lstat($path);
        if ($entry === false || ($entry['mode'] & 0170000) !== 0100000 || $entry['uid'] !== $uid || $entry['nlink'] !== 1 ||
            $entry['size'] <= 0 || $entry['size'] > $maxBytes) {
            continue;
        }
        // Open nonblocking so a cache entry replaced with a pipe cannot stall this route.
        $stream = @fopen($path, 'rben');
        if ($stream === false) {
            continue;
        }
        try {
            $opened = fstat($stream);
            if ($opened === false || ($opened['mode'] & 0170000) !== 0100000 || $opened['uid'] !== $uid || $opened['nlink'] !== 1 ||
                $opened['dev'] !== $entry['dev'] || $opened['ino'] !== $entry['ino'] || $opened['size'] <= 0 || $opened['size'] > $maxBytes) {
                continue;
            }
            $bytes = @stream_get_contents($stream, $maxBytes + 1);
        } finally {
            fclose($stream);
        }
        if (!is_string($bytes) || $bytes === '' || strlen($bytes) > $maxBytes) {
            continue;
        }

        // The .png suffix is shared by all formats in the native cache.
        $size = @getimagesizefromstring($bytes);
        if ($size !== false && $size[0] > 0 && $size[1] > 0 && $size[0] <= 4096 && $size[1] <= 4096 &&
            in_array($size['mime'], ['image/png', 'image/gif', 'image/jpeg', 'image/webp', 'image/avif', 'image/bmp', 'image/vnd.microsoft.icon'], true)) {
            return [$size['mime'], $bytes];
        }
        if ($size === false && class_exists(finfo::class) && (new finfo(FILEINFO_MIME_TYPE))->buffer($bytes) === 'image/svg+xml') {
            return ['image/svg+xml', $bytes];
        }
    }
    return null;
}

function ig_try_worker_slot(string $command, string $directory = IG_RUNTIME_DIR): array
{
    $kind = match ($command) {
        'web-api', 'host-activity' => 'read',
        'capture-unraid' => 'capture',
        default => null,
    };
    if ($kind === null || !function_exists('posix_geteuid')) {
        return [null, 503];
    }
    $uid = posix_geteuid();
    $mask = umask(0077);
    try {
        $directoryStat = @lstat($directory);
        if ($directoryStat === false) {
            @mkdir($directory, 0700);
            $directoryStat = @lstat($directory);
        }
        // Only the worker owner can replace the entries after we check them.
        if ($directoryStat === false || ($directoryStat['mode'] & 0177777) !== 0040700 || $directoryStat['uid'] !== $uid) {
            return [null, 503];
        }
        $limit = $kind === 'read' ? IG_WEB_READ_SLOTS : 1;
        for ($slotNumber = 1; $slotNumber <= $limit; ++$slotNumber) {
            $path = $directory . '/.web-' . $kind . '-' . $slotNumber . '.lock';
            $slot = @fopen($path, 'x+ben');
            if ($slot === false) {
                $entry = @lstat($path);
                if ($entry === false || ($entry['mode'] & 0177777) !== 0100600 || $entry['uid'] !== $uid || $entry['nlink'] !== 1) {
                    return [null, 503];
                }
                $slot = @fopen($path, 'rben');
            }
            if ($slot === false) {
                return [null, 503];
            }
            $stat = fstat($slot);
            if ($stat === false || ($stat['mode'] & 0177777) !== 0100600 || $stat['uid'] !== $uid || $stat['nlink'] !== 1 ||
                $stat['size'] !== 0) {
                fclose($slot);
                return [null, 503];
            }
            if (flock($slot, LOCK_EX | LOCK_NB, $wouldBlock)) {
                return [$slot, 200];
            }
            fclose($slot);
            if (!$wouldBlock) {
                return [null, 503];
            }
        }
        return [null, 429];
    } finally {
        umask($mask);
    }
}

function ig_run(array $arguments, int $seconds): ?array
{
    [$slot, $status] = ig_try_worker_slot($arguments[0] ?? '');
    if ($slot === null) {
        return $status === 429 ? [429, '', '{"error":"ImpactGuard is temporarily unavailable."}'] : null;
    }
    try {
        return ig_run_reserved($arguments, $seconds, $slot);
    } finally {
        fclose($slot);
    }
}

function ig_run_reserved(array $arguments, int $seconds, $slot): ?array
{
    $descriptors = [
        ['file', '/dev/null', 'r'],
        ['pipe', 'w'],
        ['file', '/dev/null', 'a'],
        // The child retains the lock if the PHP request terminates early.
        $slot,
    ];
    $process = @proc_open(
        array_merge([IG_BINARY], $arguments),
        $descriptors,
        $pipes,
        '/',
        ['PATH' => '/usr/bin:/bin', 'LANG' => 'C', 'TZ' => 'UTC', 'GOMEMLIMIT' => '192MiB']
    );
    if (!is_resource($process)) {
        return null;
    }

    $stream = $pipes[1];
    stream_set_blocking($stream, false);
    $deadline = hrtime(true) + $seconds * 1_000_000_000;
    $out = '';
    $success = false;
    while (hrtime(true) < $deadline) {
        $read = [$stream];
        $write = $except = null;
        $ready = @stream_select($read, $write, $except, 0, 200000);
        if ($ready === false) {
            break;
        }
        if ($ready === 0) {
            continue;
        }
        $chunk = fread($stream, 65536);
        if ($chunk === false) {
            break;
        }
        $out .= $chunk;
        if (strlen($out) > 16 * 1024 * 1024) {
            break;
        }
        if (feof($stream)) {
            $success = true;
            break;
        }
    }

    fclose($stream);
    if (!$success) {
        proc_terminate($process, 9);
    }
    if (proc_close($process) !== 0 || !$success) {
        return null;
    }
    $parts = explode("\n", $out, 3);
    if (count($parts) !== 3 || !in_array($parts[0], ['200', '400', '404', '409', '429', '503'], true)) {
        return null;
    }
    if ($parts[1] !== '' && preg_match('/^[a-f0-9]{64}$/D', $parts[1]) !== 1) {
        return null;
    }
    return [(int) $parts[0], $parts[1], $parts[2]];
}

function ig_api_error(int $status, string $message): never
{
    http_response_code($status);
    $body = ['error' => $message];
    $translation = ig_t($message);
    if ($translation !== $message) {
        header('Content-Language: ' . ig_locale()['tag']);
        $body['message'] = $translation;
    }
    echo json_encode($body, JSON_UNESCAPED_UNICODE);
    exit;
}
