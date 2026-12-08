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
        "'/run/impactguard'" => var_export($fixture, true),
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
    $state = json_decode(file_get_contents(__DIR__ . '/task-state'), true);
    return ['id' => $id, 'status' => $state['status'], 'started' => $state['started'], 'type' => 'plugins', 'plg' => 'impactguard',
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
    $started = time();
    $writeState = static function (string $status, int $start) use ($fixture): void {
        file_put_contents($fixture . '/task-state', json_encode(['status' => $status, 'started' => $start]));
    };
    $writeState('done', $started);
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
    if (function_exists('posix_geteuid')) {
        $worker = $fixture . '/scripts/impactguard-capture';
        file_put_contents($worker, strtr(file_get_contents($source . '/scripts/impactguard-capture'), [
            'ig_native_cli()' => 'fixture_task_cli()', 'ig_run(' => 'fixture_capture_run(',
        ]));
        file_put_contents($fixture . '/worker-bootstrap.php', <<<'PHP'
<?php
function fixture_task_cli(): bool { return true; }
function fixture_capture_run(array $args, int $timeout): array {
    if ($args !== ['capture-unraid'] || $timeout !== 32) {
        throw new RuntimeException('Unexpected task capture command');
    }
    return json_decode(file_get_contents(__DIR__ . '/worker-response'), true);
}
PHP);
        $runWorker = static function (array $response) use ($fixture, $worker, $payload, $writeState, $started): int {
            $writeState('running', $started);
            file_put_contents($fixture . '/worker-response', json_encode($response));
            $process = proc_open([PHP_BINARY, '-d', 'auto_prepend_file=' . $fixture . '/worker-bootstrap.php', $worker, 'nchan'],
                [STDIN, STDOUT, STDERR], $pipes, null, ['NCHAN_TASK' => $payload['id']] + getenv());
            check_native(is_resource($process), 'Start isolated native capture worker');
            return proc_close($process);
        };
        $taskQuery = 'route=refresh-task&task=123456789abcd';
        $resultPath = $fixture . '/.capture-task-123456789abcd';
        $running = array_replace($payload, ['status' => 'running', 'started' => $started]);
        $workerWarning = [200, '', json_encode(['status' => 'ok', 'warning' => IG_CAPTURE_HISTORY_WARNING])];
        check_native(ig_capture_task_outcome($workerWarning) === 'history-warning', 'Recognize the fixed capture warning');
        check_native(ig_capture_task_outcome([200, '', json_encode(['status' => 'ok', 'warning' => 'private fixture text'])]) === null,
            'Do not persist arbitrary capture output');
        check_native(ig_capture_task_outcome([503, '', '{}']) === null, 'Unexpected worker failures stay with the native task result');
        check_native($runWorker($workerWarning) === 0, 'Capture worker keeps successful exit for a history warning');
        $writeState('done', $started);
        check_native($request('GET', $taskQuery) === [200, ['status' => 'done', 'task_id' => $payload['id'], 'warning' => IG_CAPTURE_HISTORY_WARNING]],
            'Completed job keeps its sanitized capture warning across processes');
        check_native($request('GET', $taskQuery, false)[0] === 401, 'Capture outcomes require the WebGUI login');
        $writeState('done', $started - 1);
        check_native(!isset($request('GET', $taskQuery)[1]['warning']), 'Result from a different task start is ignored');
        $writeState('error', $started);
        check_native($request('GET', $taskQuery) === [200, ['status' => 'error', 'task_id' => $payload['id']]],
            'Unraid task failure supersedes a recorded success warning');
        $attempt = [429, '', '{"error":"private fixture text"}'];
        check_native($runWorker($attempt) === 1, 'Capture worker preserves the native task error on rate limit');
        $writeState('error', $started);
        check_native($request('GET', $taskQuery) === [429, ['error' => 'Inventory refresh is busy or rate-limited. Try again shortly.']],
            'A rate-limited task retains its HTTP status and fixed message');
        touch($resultPath, time() - IG_CAPTURE_RESULT_TTL - 1);
        check_native($request('GET', $taskQuery)[0] === 200, 'Expired results are ignored');
        $expiredPath = $fixture . '/.capture-task-123456789abcf';
        rename($resultPath, $expiredPath);
        ig_save_capture_task_outcome($running, 'rate-limited', $fixture);
        check_native(!is_file($expiredPath), 'Expired result files are pruned');
        chmod($resultPath, 0644);
        check_native($request('GET', $taskQuery)[0] === 200, 'A result outside the private file mode is rejected');
    }
    file_put_contents($fixture . '/version', "version=\"7.3.6\"\n");
    check_native($request('POST', 'route=refresh-task') === [200, ['status' => 'ok', 'worker' => ['capture-unraid']]],
        'Older Unraid uses the fixed foreground capture');
} finally {
    foreach (['api.php', 'bridge.php', 'i18n.php', 'native.php', 'queue.php', 'request.php', 'task-state', 'version',
        'worker-bootstrap.php', 'worker-response', 'scripts/impactguard-capture', '.capture-task-123456789abcd', '.capture-task-123456789abcf'] as $file) {
        if (is_file($fixture . '/' . $file)) {
            unlink($fixture . '/' . $file);
        }
    }
    rmdir($fixture . '/scripts');
    rmdir($fixture);
}
echo "Authenticated native activity, task queue, and fallback request fixtures passed.\n";
