<?php
declare(strict_types=1);

require_once __DIR__ . '/bridge.php';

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
$params = ig_query($_SERVER['QUERY_STRING'] ?? '', ['route', 'node', 'scenario', 'offset', 'limit', 'kind', 'base', 'target']);
if ($params === null || !isset($params['route'])) {
    ig_api_error(400, 'Invalid ImpactGuard request.');
}

$route = $params['route'];
unset($params['route']);
if ($route === 'refresh' && $method === 'POST') {
    if (!ig_host_checked_csrf()) {
        ig_api_error(403, 'Unraid request verification is required.');
    }
    if ($params !== [] || $_POST !== []) {
        ig_api_error(400, 'Invalid inventory refresh request.');
    }
    $response = ig_run(['capture-unraid'], 32);
} elseif ($method === 'GET' && in_array($route, ['health', 'status', 'graph', 'components', 'impact', 'diagnostics', 'history', 'compare'], true)) {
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
