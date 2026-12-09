<?php
declare(strict_types=1);

require_once __DIR__ . '/bridge.php';

const IG_ACTIVITY_CHANNEL = 'impactguard-capture';
const IG_NGINX_SOCKET = '/var/run/nginx.socket';
const IG_NOTIFY_COMMAND = '/usr/local/emhttp/plugins/dynamix/scripts/notify';
const IG_NOTIFY_POLICY = '/boot/config/plugins/impactguard/notifications.cfg';

function ig_native_release(): string
{
    $metadata = @file_get_contents('/etc/unraid-version', false, null, 0, 256);
    return is_string($metadata) && preg_match('/^version="?([0-9]+\.[0-9]+\.[0-9]+)"?\r?$/m', $metadata, $match) === 1
        ? $match[1] : '';
}

function ig_publish_capture_hint(): void
{
    // Messages contain no host identities or capture
    // details. The WebGUI's native publisher can restart nginx on failure;
    // this optional hint uses the same socket with a bounded best effort.
    if (!function_exists('curl_init') || !file_exists(IG_NGINX_SOCKET) || is_file('/tmp/publishPaused')) {
        return;
    }
    $curl = curl_init('http://localhost/pub/' . IG_ACTIVITY_CHANNEL . '?buffer_length=1');
    if ($curl === false) {
        return;
    }
    curl_setopt_array($curl, [
        CURLOPT_UNIX_SOCKET_PATH => IG_NGINX_SOCKET,
        CURLOPT_POST => true,
        CURLOPT_POSTFIELDS => 'ready',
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
        'mount-missing' => ig_t('ImpactGuard could not verify a workload storage mount.'),
        'path-missing' => ig_t('ImpactGuard verified a missing workload path.'),
        default => '',
    };
    if ($label === '') {
        return null;
    }
    return [IG_NOTIFY_COMMAND, '-e', 'ImpactGuard', '-s', $label, '-d', $label,
        '-i', 'warning', '-l', '/ImpactGuard', '-x', 'add'];
}
