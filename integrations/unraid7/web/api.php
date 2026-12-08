<?php
declare(strict_types=1);

require_once __DIR__ . '/native.php';

header('Content-Type: application/json; charset=utf-8');
header('Cache-Control: no-store');
header('X-Content-Type-Options: nosniff');
header('Referrer-Policy: no-referrer');

if (!ig_has_webgui_session()) {
    ig_api_error(401, 'Sign in to Unraid to access ImpactGuard.');
}
$method = $_SERVER['REQUEST_METHOD'] ?? '';
if ($method !== 'GET' && $method !== 'POST') {
    header('Allow: GET, POST');
    ig_api_error(405, 'Unsupported request method.');
}
$params = ig_query($_SERVER['QUERY_STRING'] ?? '', ['route', 'node', 'scenario', 'action', 'snapshot', 'offset', 'limit', 'kind', 'base', 'target', 'name', 'task']);
if ($params === null || !isset($params['route'])) {
    ig_api_error(400, 'Invalid ImpactGuard request.');
}

$route = $params['route'];
unset($params['route']);
if ($route === 'container-icon' && $method === 'GET') {
    if (array_keys($params) !== ['name'] || preg_match('/\A[A-Za-z0-9][A-Za-z0-9_.-]{0,245}\z/', $params['name']) !== 1) {
        ig_api_error(400, 'Invalid container icon request.');
    }
    $icon = ig_cached_container_icon($params['name']);
    if ($icon === null) {
        http_response_code(204);
        exit;
    }
    [$mime, $bytes] = $icon;
    header('Content-Type: ' . $mime);
    header("Content-Security-Policy: sandbox; default-src 'none'");
    header('Cross-Origin-Resource-Policy: same-origin');
    echo $bytes;
    exit;
}
if ($route !== 'container-icon' && isset($params['name'])) {
    ig_api_error(400, 'Invalid ImpactGuard request.');
}
if ($route === 'refresh-task' && $method === 'GET') {
    if (array_keys($params) !== ['task'] || !ig_native_task_id($params['task'])) {
        ig_api_error(400, 'Invalid ImpactGuard task.');
    }
    $nativeTask = ig_load_task_queue() ? task_read($params['task']) : null;
    $task = ig_native_task_result($nativeTask, $params['task']);
    if ($task === null) {
        ig_api_error(404, 'ImpactGuard task was not found.');
    }
    $outcome = ig_read_capture_task_outcome($nativeTask);
    if ($outcome === 'rate-limited') {
        ig_api_error(429, 'Inventory refresh is busy or rate-limited. Try again shortly.');
    }
    if ($outcome === 'history-warning') {
        $task['warning'] = IG_CAPTURE_HISTORY_WARNING;
    }
    echo json_encode($task);
    exit;
}
if (isset($params['task'])) {
    ig_api_error(400, 'Invalid ImpactGuard task.');
}

if (in_array($route, ['refresh', 'refresh-task'], true) && $method === 'POST') {
    if (!ig_host_checked_csrf()) {
        ig_api_error(403, 'Unraid request verification is required.');
    }
    if ($params !== [] || $_POST !== []) {
        ig_api_error(400, 'Invalid inventory refresh request.');
    }
    if ($route === 'refresh-task' && ig_load_task_queue()) {
        $task = ig_create_capture_task('task_create');
        if ($task === null) {
            ig_api_error(503, 'ImpactGuard could not queue the inventory refresh.');
        }
        http_response_code(202);
        echo json_encode(['status' => 'queued', 'task_id' => $task['task_id']]);
        exit;
    }
    $response = ig_run(['capture-unraid'], 32);
    if (($response[0] ?? 0) === 200) {
        ig_publish_capture_hint();
    }
} elseif ($route === 'activity' && $method === 'GET') {
    if ($params !== []) {
        ig_api_error(400, 'Invalid ImpactGuard request.');
    }
    $response = ig_run(['host-activity'], 5);
} elseif ($method === 'GET' && in_array($route, ['health', 'status', 'graph', 'components', 'impact', 'planner', 'diagnostics', 'history', 'compare'], true)) {
    $query = http_build_query($params, '', '&', PHP_QUERY_RFC3986);
    $response = ig_run(['web-api', $route, $query], 10);
} else {
    ig_api_error(404, 'Unknown ImpactGuard route.');
}
if ($response === null) {
    ig_api_error(503, 'ImpactGuard is temporarily unavailable.');
}
[$status, $snapshot, $body] = $response;
http_response_code($status);
if ($snapshot !== '' && $route !== 'diagnostics') {
    header('X-ImpactGuard-Snapshot-ID: ' . $snapshot);
}
echo $body;
