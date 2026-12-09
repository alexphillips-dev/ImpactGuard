<?php
declare(strict_types=1);
require_once __DIR__ . '/../integrations/unraid7/web/native.php';

function check_native(bool $condition, string $label): void
{
    if (!$condition) {
        throw new RuntimeException($label);
    }
}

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
foreach (['pool-degraded', 'array-emulated', 'mount-missing', 'path-missing'] as $reason) {
    $command = ig_native_notification($reason, true);
    check_native($command !== null && $command[0] === IG_NOTIFY_COMMAND &&
        array_slice($command, -4) === ['-l', '/ImpactGuard', '-x', 'add'], 'Eligible alert uses fixed native notifier fields');
}
check_native(ig_native_notification('mount-missing', true)[4] === 'ImpactGuard could not verify a workload storage mount.' &&
    ig_native_notification('path-missing', true)[4] === 'ImpactGuard verified a missing workload path.',
    'A missing mount and a verified missing entry must have distinct summaries');
echo "Native opt-in notification fixtures passed.\n";

$source = __DIR__ . '/../integrations/unraid7/web';
$fixture = sys_get_temp_dir() . '/impactguard-native-' . bin2hex(random_bytes(8));
mkdir($fixture, 0700);
try {
    copy($source . '/bridge.php', $fixture . '/bridge.php');
    copy($source . '/i18n.php', $fixture . '/i18n.php');
    file_put_contents($fixture . '/native.php', str_replace("'/var/run/nginx.socket'",
        var_export($fixture . '/missing-nginx.socket', true), file_get_contents($source . '/native.php')));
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
    global $argv;
    if ($args === ['capture-unraid'] && $timeout === 32) {
        return match ($argv[6]) {
            'warning' => [200, '', '{"status":"ok","warning":"Inventory refreshed. The history copy could not be saved."}'],
            'busy' => [429, '', '{"error":"Inventory collection is already running."}'],
            default => [200, '', '{"status":"ok","worker":["capture-unraid"]}'],
        };
    }
    return [200, '', json_encode(['status' => 'ok', 'worker' => $args])];
}
register_shutdown_function(static function (): void { fwrite(STDERR, (string) (http_response_code() ?: 200)); });
require __DIR__ . '/api.php';
PHP);
    $request = static function (string $method, string $query, bool $session = true, bool $csrf = true, array $post = [],
        string $result = '') use ($fixture): array {
        $process = proc_open([PHP_BINARY, $fixture . '/request.php', $method, $query, (string) (int) $session,
            (string) (int) $csrf, json_encode($post), $result], [['pipe', 'r'], ['pipe', 'w'], ['pipe', 'w']], $pipes);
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
    check_native($request('GET', 'route=activity', false)[0] === 401, 'Activity requires a WebGUI login');
    check_native($request('GET', 'route=activity&node=arbitrary')[0] === 400, 'Activity rejects selectors');
    check_native($request('GET', 'route=activity')[1]['worker'] === ['host-activity'], 'Activity uses fixed worker arguments');
    check_native($request('GET', 'route=status')[1]['worker'] === ['web-api', 'status', ''], 'Status uses the read worker');
    check_native($request('GET', 'route=diagnostics')[1]['worker'] === ['web-api', 'diagnostics', ''],
        'Anonymous diagnostics keeps its original worker route');
    check_native($request('GET', 'route=diagnostics&workspace=1')[1]['worker'] === ['web-api', 'diagnostics', 'workspace=1'],
        'Paired diagnostics forwards only the fixed workspace selector');
    check_native($request('GET', 'route=diagnostics&workspace=1', false)[0] === 401,
        'Paired diagnostics requires a WebGUI login');
    foreach (['route=diagnostics&workspace=0', 'route=diagnostics&workspace=1&workspace=1', 'route=status&workspace=1'] as $query) {
        check_native($request('GET', $query)[0] === 400, 'The workspace selector is fixed and is exclusive to diagnostics');
    }
    check_native($request('POST', 'route=diagnostics&workspace=1')[0] === 400, 'The workspace selector is read-only');
    check_native($request('GET', 'route=refresh')[0] === 404, 'GET cannot trigger refresh');
    check_native($request('GET', 'route=refresh-task')[0] === 404, 'Legacy task polling is retired');
    check_native($request('GET', 'route=refresh-task&task=123456789abcd')[0] === 400, 'Legacy task IDs are never looked up');
    foreach (['refresh', 'refresh-task'] as $route) {
        $query = 'route=' . $route;
        check_native($request('POST', $query, false)[0] === 401, 'Refresh requires a WebGUI login');
        check_native($request('POST', $query, true, false)[0] === 403, 'Refresh requires native CSRF protection');
        check_native($request('POST', $query . '&node=anything')[0] === 400, 'Refresh rejects unknown query arguments');
        check_native($request('POST', $query, true, true, ['path' => '/mnt/private-fixture'])[0] === 400,
            'Refresh rejects arbitrary input');
        check_native($request('POST', $query) === [200, ['status' => 'ok', 'worker' => ['capture-unraid']]],
            'Both authorized refresh entry points run the fixed foreground capture');
        check_native($request('POST', $query, true, true, [], 'warning') === [200, [
            'status' => 'ok', 'warning' => 'Inventory refreshed. The history copy could not be saved.',
        ]], 'Refresh preserves the sanitized history-write warning');
        check_native($request('POST', $query, true, true, [], 'busy') === [429, [
            'error' => 'Inventory collection is already running.',
        ]], 'Refresh preserves active capture rate limiting');
    }
    $snapshot = str_repeat('a', 64);
    $pathId = 'mount:' . str_repeat('b', 64);
    $recheck = 'route=planner-recheck&snapshot=' . $snapshot . '&node=' . urlencode($pathId);
    check_native($request('GET', $recheck)[0] === 404, 'GET cannot start a Planner recheck');
    check_native($request('POST', $recheck, false)[0] === 401, 'Planner recheck requires a WebGUI login');
    check_native($request('POST', $recheck, true, false)[0] === 403, 'Planner recheck requires native CSRF protection');
    check_native($request('POST', $recheck, true, true, ['node' => '/mnt/private-fixture'])[0] === 400,
        'Planner recheck rejects additional form fields');
    check_native($request('POST', $recheck . '&node=%2Fmnt%2Fprivate-fixture')[0] === 400,
        'Planner recheck rejects duplicate node parameters');
    check_native($request('POST', str_replace(urlencode($pathId), '%2Fmnt%2Fprivate-fixture', $recheck))[0] === 400,
        'Planner recheck only accepts an opaque captured path ID');
    check_native($request('POST', $recheck)[1]['worker'] === ['capture-unraid', $snapshot, $pathId],
        'Planner recheck passes only the digest and captured ID to the existing capture worker');
    $steps = json_encode(array_fill(0, 8, ['node' => $pathId, 'action' => 'fail_disk']));
    $planner = 'route=planner&snapshot=' . $snapshot . '&steps=' . urlencode($steps) . '&step=0';
    check_native(strlen($steps) > 512 && $request('GET', $planner)[1]['worker'] ===
        ['web-api', 'planner', substr($planner, strlen('route=planner&'))], 'Planner forwards longer bounded timeline parameters');
    check_native($request('GET', str_replace('route=planner&', 'route=graph&', $planner))[0] === 400,
        'Non-Planner routes reject timeline parameters');
} finally {
    foreach (['api.php', 'bridge.php', 'i18n.php', 'native.php', 'request.php'] as $file) {
        if (is_file($fixture . '/' . $file)) {
            unlink($fixture . '/' . $file);
        }
    }
    rmdir($fixture);
}
echo "Authenticated native activity and direct refresh request fixtures passed.\n";

if (function_exists('posix_geteuid')) {
    $icons = sys_get_temp_dir() . '/impactguard-icons-' . bin2hex(random_bytes(8));
    mkdir($icons, 0700);
    $icon = $icons . '/fixture-icon.png';
    $sourceIcon = $icons . '/source.png';
    try {
        $png = base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMBAp9lWQAAAABJRU5ErkJggg==', true);
        file_put_contents($icon, $png);
        check_native(ig_cached_container_icon('fixture', [$icons . '/missing', $icons]) === ['image/png', $png],
            'The same validated descriptor supplies a bounded native cache image');
        rename($icon, $sourceIcon);
        symlink($sourceIcon, $icon);
        check_native(ig_cached_container_icon('fixture', [$icons]) === null, 'Symlinked icon entries are ignored');
        unlink($icon);
        link($sourceIcon, $icon);
        check_native(ig_cached_container_icon('fixture', [$icons]) === null, 'Hard-linked icon entries are ignored');
        unlink($icon);
        if (function_exists('posix_mkfifo')) {
            posix_mkfifo($icon, 0600);
            check_native(ig_cached_container_icon('fixture', [$icons]) === null, 'A FIFO is rejected before reading');
            unlink($icon);
        }
        file_put_contents($icon, $png . str_repeat(' ', 1024 * 1024));
        check_native(ig_cached_container_icon('fixture', [$icons]) === null, 'Oversized icons are ignored');
        file_put_contents($icon, $png);
        chmod($icons, 0777);
        check_native(ig_cached_container_icon('fixture', [$icons]) === null, 'Shared cache directories are ignored');
    } finally {
        foreach ([$icon, $sourceIcon] as $path) {
            if (file_exists($path) || is_link($path)) {
                unlink($path);
            }
        }
        rmdir($icons);
    }
    echo "Native cached icon descriptor and permissions fixtures passed.\n";

    $runtime = sys_get_temp_dir() . '/impactguard-worker-slots-' . bin2hex(random_bytes(8));
    $reservations = [];
    try {
        check_native(ig_try_worker_slot('unregistered-worker', $runtime) === [null, 503] && !file_exists($runtime),
            'Unknown worker classes cannot create state');
        for ($index = 0; $index < IG_WEB_READ_SLOTS; ++$index) {
            [$reservation, $status] = ig_try_worker_slot('web-api', $runtime);
            check_native(is_resource($reservation) && $status === 200, 'All read worker reservations can be acquired');
            $reservations[] = $reservation;
        }
        check_native(ig_try_worker_slot('host-activity', $runtime) === [null, 429], 'Activity shares the bounded read pool');
        [$reservation, $status] = ig_try_worker_slot('capture-unraid', $runtime);
        check_native(is_resource($reservation) && $status === 200, 'A saturated read pool cannot starve foreground refresh');
        $reservations[] = $reservation;
        check_native(ig_try_worker_slot('capture-unraid', $runtime) === [null, 429], 'Only one foreground capture can start');

        $reservation = array_pop($reservations);
        $errorOutput = fopen('/dev/null', 'a');
        // Match the WebGUI bridge's descriptor 3 hand-off.
        $process = proc_open([PHP_BINARY, '-r', 'fwrite(STDOUT, "running\n"); fgets(STDIN);'],
            [['pipe', 'r'], ['pipe', 'w'], $errorOutput, $reservation], $pipes);
        fclose($errorOutput);
        check_native(is_resource($process), 'Start the reservation inheritance fixture');
        try {
            stream_set_timeout($pipes[1], 5);
            check_native(fgets($pipes[1]) === "running\n", 'Child holds the inherited worker descriptor');
            fclose($reservation);
            check_native(ig_try_worker_slot('capture-unraid', $runtime) === [null, 429],
                'The child retains admission after the parent drops its descriptor');
        } finally {
            fclose($pipes[0]);
            fclose($pipes[1]);
            check_native(proc_close($process) === 0, 'Child exits after releasing the descriptor');
        }
        [$reservation, $status] = ig_try_worker_slot('capture-unraid', $runtime);
        check_native(is_resource($reservation) && $status === 200, 'Worker exit frees the foreground slot');
        fclose($reservation);
        fclose(array_pop($reservations));
        [$reservation, $status] = ig_try_worker_slot('host-activity', $runtime);
        check_native(is_resource($reservation) && $status === 200, 'Worker exit frees a shared read slot');
        fclose($reservation);

        $captureLock = $runtime . '/.web-capture-1.lock';
        chmod($captureLock, 0666);
        check_native(ig_try_worker_slot('capture-unraid', $runtime) === [null, 503], 'Unsafe lock permissions fail closed');
        unlink($captureLock);
        symlink($runtime . '/.web-read-1.lock', $captureLock);
        check_native(ig_try_worker_slot('capture-unraid', $runtime) === [null, 503], 'Symlinked locks fail closed');
        unlink($captureLock);
        link($runtime . '/.web-read-1.lock', $captureLock);
        check_native(ig_try_worker_slot('capture-unraid', $runtime) === [null, 503], 'Hard-linked locks fail closed');
        unlink($captureLock);
        chmod($runtime, 0755);
        check_native(ig_try_worker_slot('capture-unraid', $runtime) === [null, 503], 'Shared runtime directories fail closed');
    } finally {
        foreach ($reservations as $reservation) {
            fclose($reservation);
        }
        if (isset($captureLock) && (is_link($captureLock) || is_file($captureLock))) {
            unlink($captureLock);
        }
        if (is_dir($runtime)) {
            for ($index = 1; $index <= IG_WEB_READ_SLOTS; ++$index) {
                $path = $runtime . '/.web-read-' . $index . '.lock';
                if (is_file($path)) {
                    unlink($path);
                }
            }
            rmdir($runtime);
        }
    }
    echo "Native worker saturation, inherited reservation, and storage permission fixtures passed.\n";
}
