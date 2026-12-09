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
$params = ig_query($_SERVER['QUERY_STRING'] ?? '', [
    'route', 'node', 'scenario', 'action', 'snapshot', 'offset', 'limit', 'kind', 'base', 'target', 'name', 'steps', 'step', 'workspace',
], ['steps' => 3900]);
if ($params === null || !isset($params['route'])) {
    ig_api_error(400, 'Invalid ImpactGuard request.');
}

$route = $params['route'];
unset($params['route']);
if ((isset($params['steps']) || isset($params['step'])) && ($route !== 'planner' || $method !== 'GET')) {
    ig_api_error(400, 'Invalid ImpactGuard request.');
}
if (isset($params['workspace']) && ($route !== 'diagnostics' || $method !== 'GET' || $params['workspace'] !== '1')) {
    ig_api_error(400, 'Invalid ImpactGuard request.');
}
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
// An already-open page from the prior version can still submit the old POST.
// It accepts the same direct response; the shared task queue stays untouched.
if (in_array($route, ['refresh', 'refresh-task'], true) && $method === 'POST') {
    if (!ig_host_checked_csrf()) {
        ig_api_error(403, 'Unraid request verification is required.');
    }
    if ($params !== [] || $_POST !== []) {
        ig_api_error(400, 'Invalid inventory refresh request.');
    }
    $response = ig_run(['capture-unraid'], 32);
    if (($response[0] ?? 0) === 200) {
        ig_publish_capture_hint();
    }
} elseif ($route === 'planner-recheck' && $method === 'POST') {
    if (!ig_host_checked_csrf()) {
        ig_api_error(403, 'Unraid request verification is required.');
    }
    if ($_POST !== [] || count($params) !== 2 || preg_match('/\A[a-f0-9]{64}\z/', $params['snapshot'] ?? '') !== 1 ||
        preg_match('/\Amount:[a-f0-9]{64}\z/', $params['node'] ?? '') !== 1) {
        ig_api_error(400, 'Invalid ImpactGuard request.');
    }
    $response = ig_run(['capture-unraid', $params['snapshot'], $params['node']], 32);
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
if ($status === 429) {
    header('Retry-After: ' . ($method === 'POST' ? '15' : '2'));
}
if ($snapshot !== '' && $route !== 'diagnostics') {
    header('X-ImpactGuard-Snapshot-ID: ' . $snapshot);
}
echo $body;
