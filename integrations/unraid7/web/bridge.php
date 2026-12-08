<?php
declare(strict_types=1);

require_once __DIR__ . '/i18n.php';

const IG_BINARY = '/usr/local/libexec/impactguard/impactguard';
const IG_WEB_ROOT = '/plugins/impactguard';
const IG_INDEX = '/usr/local/libexec/impactguard/index.html';
const IG_PREPEND = '/usr/local/emhttp/webGui/include/local_prepend.php';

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

function ig_query(string $query, array $allowed): ?array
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
        if (!in_array($key, $allowed, true) || isset($params[$key]) || strlen($value) > 512) {
            return null;
        }
        $params[$key] = $value;
    }
    return $params;
}

function ig_cached_container_icon(string $name): ?array
{
    // Docker Manager checks its WebGUI cache first and persists the same bytes under Docker's data root.
    $caches = [
        '/usr/local/emhttp/state/plugins/dynamix.docker.manager/images',
        '/var/lib/docker/unraid/images',
    ];
    $maxBytes = 1024 * 1024;
    foreach ($caches as $cache) {
        $directory = realpath($cache);
        if (!is_string($directory)) {
            continue;
        }
        $path = $directory . '/' . $name . '-icon.png';
        if (realpath($path) !== $path || !is_file($path)) {
            continue;
        }
        $bytes = @file_get_contents($path, false, null, 0, $maxBytes + 1);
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

function ig_run(array $arguments, int $seconds): ?array
{
    $descriptors = [
        ['file', '/dev/null', 'r'],
        ['pipe', 'w'],
        ['file', '/dev/null', 'a'],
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
