import assert from 'node:assert/strict';
import {test} from 'node:test';
import {createBrowserDiagnostics} from '../../internal/server/static/diagnostics-browser.js';
import {finishNativeCapture} from '../../internal/server/static/native-activity.js';

const omitted = '/mnt/user/private-fixture containers.worker.test 192.0.2.18 unsafe-fixture-token';

test('browser diagnostics retain useful workflow details without retaining supplied host values', () => {
  const tracker = createBrowserDiagnostics({dir: 'rtl', dataset: {activityEnabled: 'true', apiGateway: omitted}});
  tracker.selection({resourceFilter: omitted, searchActive: true, choices: 1_000_001, scenario: 'failure', search: omitted});
  tracker.resultExclusions(['disk:inferred', 'disk:inferred', 'pool:observed', '__proto__:inferred', omitted]);
  tracker.map('dependency_map', {view: 'list', explicit: true, selectedKind: 'disk', relation: 'hosted_on', confidence: 'observed',
    overviewKind: omitted, overviewSearchActive: true, overviewMatches: 23, visibleComponents: 8, visibleRelationships: 13,
    hiddenComponents: 2, movedCards: Infinity, inspectType: 'edge', traceActive: true, zoom: 1.66, selected: omitted});
  tracker.map('planner', {view: 'diagram', selectedKind: 'disk', zoom: 1.13, traceActive: omitted});
  tracker.map(omitted, {});
  tracker.workspace('planner');
  tracker.planner({
    status: 'ready', pin: 'current', action: 'fail_disk', resourceKind: 'disk', resourceFilter: 'disk',
    choices: 3, undoDepth: 1000, storageChanging: false,
    preview: {
      action: 'fail_disk', capture_freshness: 'fresh', snapshot_id: omitted,
      report: {coverage_state: 'partial', selected: {kind: 'disk', id: omitted, name: omitted}, details_limited: true},
      components: [{state: 'affected', id: omitted}, {state: omitted, id: omitted}, {state: 'partial'}],
      relationships: [{state: 'broken', from: omitted, to: omitted}],
      storage_assessment: 'pool_expected_unavailable',
      storage_verification: [{path_id: omitted, observed_at: omitted, complete: true,
        files_on_pool: 2, files_elsewhere: 1, multiple_locations: 3, unverified: 4}],
    },
  });
  tracker.workspace('diagnostics');
  tracker.activity({mover: 'active', watcher: 'active', mover_phase: 'tracking', changes: ['storage', omitted, 'storage'],
    snapshot_id: omitted, generation: omitted, last_change_at: omitted}, true);
  tracker.transport('retrying');
  tracker.comparison({open: true, state: 'ready', snapshots: 2, unreadable: 1, resourceChanges: 12, relationshipChanges: 17,
    suppressedResourceRemovals: 4, suppressedRelationshipRemovals: 5, detailsLimited: true, ids: omitted});
  tracker.capture('manual', 'task_tray', 'started');
  tracker.task('queued');
  tracker.task(omitted);
  tracker.task('done');
  tracker.capture('manual', 'task_tray', 'ok');
  tracker.request('refresh-task', 'ok', 50, 202);
  tracker.request('refresh-task', 'http_error', 1_500, 429);
  tracker.request('compare', 'ok', 50, 200);
  tracker.validation('compare', 'invalid_response');
  tracker.request('graph', 'http_error', 5_150, 488);
  tracker.request('activity', 'timed_out', undefined, omitted);
  tracker.request('graph', omitted, 100, 200);
  tracker.request(omitted, 'ok', 100, 200);
  tracker.event('__proto__');
  tracker.event('map_pdf_failed');

  const bundle = tracker.snapshot();
  assert.equal(bundle.session.workspace, 'diagnostics');
  assert.equal(bundle.session.text_direction, 'rtl');
  assert.deepEqual(bundle.selection, {kind_filter: 'other', search_active: true, matches: 1_000_000, scenario: 'failure'});
  assert.deepEqual(bundle.result_exclusions,
    {rules_by_kind: {disk: {inferred: true}, pool: {observed: true}}, unknown_rule_count: 1});
  assert.deepEqual(Object.keys(bundle.maps), ['dependency_map', 'planner']);
  assert.equal(bundle.maps.dependency_map.inspected, 'edge');
  assert.equal(bundle.maps.dependency_map.zoom, '150_to_199_percent');
  assert.equal(bundle.maps.dependency_map.visible_relationships, 13);
  assert.equal(bundle.maps.planner.trace_active, false);
  assert.equal(bundle.planner.undo_depth, 32);
  assert.equal(bundle.planner.pin, 'current');
  assert.equal(bundle.planner.last_preview.storage_assessment, 'pool_expected_unavailable');
  assert.deepEqual(bundle.planner.last_preview.component_states, {affected: 1, unknown: 1, partial: 1});
  assert.deepEqual(bundle.planner.last_preview.relationship_states, {broken: 1});
  assert.deepEqual(bundle.planner.last_preview.file_verification, {paths: 1, complete_paths: 1,
    files_on_pool: 2, files_elsewhere: 1, multiple_locations: 3, unverified: 4});
  assert.deepEqual(bundle.native_activity, {transport: 'retrying',
    reported: {watcher: 'active', mover: 'active', mover_phase: 'tracking', pending_storage: true, refreshing: false,
      change_classes: ['storage']}});
  assert.equal(bundle.comparison.suppressed_resource_removals, 4);
  assert.equal(bundle.comparison.suppressed_relationship_removals, 5);
  assert.deepEqual(bundle.last_capture, {trigger: 'manual', method: 'task_tray', outcome: 'ok', last_task_state: 'done'});
  assert.deepEqual(bundle.requests.refresh_task, {outcomes: {ok: 1, http_error: 1}, durations: {under_100ms: 1, '1s_to_5s': 1},
    responses: {'202': 1, '429': 1}, last: {outcome: 'http_error', duration: '1s_to_5s', response: '429'}});
  assert.equal(bundle.requests.graph.last.response, 'other');
  assert.equal(bundle.requests.activity.last.response, 'none');
  assert.deepEqual(bundle.recent_request_issues.map(row => row.operation), ['refresh_task', 'graph', 'activity']);
  assert.deepEqual(bundle.requests.compare.validation, {invalid_response: 1});
  assert.equal(bundle.requests.compare.outcomes.ok, 1, 'semantic validation is independent of the HTTP request result');
  assert.ok(bundle.recent_events.some(row => row.name === 'map_pdf_failed'));
  assert.ok(bundle.recent_events.every(row => row.age === 'under_1m'));
  const json = JSON.stringify(bundle);
  for (const sentinel of omitted.split(' ')) assert.ok(!json.includes(sentinel));
  assert.doesNotMatch(json, /snapshot_id|observed_at|last_change_at|apiGateway|__proto__/);
});

test('browser diagnostics bound recent events and preserve an anonymous summary after a failed preview', () => {
  const tracker = createBrowserDiagnostics({dataset: {}});
  tracker.planner({status: 'storage_recheck', preview: {action: 'fail_disk',
    storage_verification: [{files_on_pool: 12}], storage_assessment: omitted}});
  tracker.planner({status: 'snapshot_changed', pin: 'conflict'});
  tracker.event('planner_preview_storage_recheck');
  for (let i = 0; i < 37; i++) {
    tracker.event('planner_snapshot_changed');
    tracker.request('planner', 'aborted');
  }
  const bundle = tracker.snapshot();
  assert.equal(bundle.recent_events.length, bundle.session.event_limit);
  assert.ok(bundle.recent_events.every(row => row.name === 'planner_snapshot_changed'));
  assert.equal(bundle.event_counts.planner_snapshot_changed, 37);
  assert.equal(bundle.event_counts.planner_preview_storage_recheck, 1);
  assert.equal(bundle.recent_request_issues.length, 16);
  assert.equal(bundle.requests.planner.outcomes.aborted, 37);
  assert.equal(bundle.planner.status, 'snapshot_changed');
  assert.equal(bundle.planner.last_preview.storage_assessment, 'suppressed');
  assert.equal(bundle.planner.last_preview.file_verification.paths, 0);
  bundle.event_counts.planner_snapshot_changed = 0;
  assert.equal(tracker.snapshot().event_counts.planner_snapshot_changed, 37);
});

test('native capture task instrumentation preserves response checks and records only recognized states', async () => {
  const tracker = createBrowserDiagnostics({dataset: {}});
  const start = {task_id: 'abcd012345678', status: 'queued', secret: omitted};
  const signal = AbortSignal.timeout(1000);
  tracker.capture('manual', 'task_tray', 'started');
  const {warning} = await finishNativeCapture(start, async () => ({...start, status: 'done', warning: omitted}), signal, tracker.task);
  assert.equal(warning, omitted, 'instrumentation does not alter the existing task response');
  const captured = tracker.snapshot();
  assert.equal(captured.last_capture.last_task_state, 'warning');
  assert.equal(captured.event_counts.native_task_queued, 1);
  assert.equal(captured.event_counts.native_task_warning, 1);
  for (const sentinel of [omitted, start.task_id]) assert.ok(!JSON.stringify(captured).includes(sentinel));
  await assert.rejects(finishNativeCapture(start, async () => ({task_id: omitted, status: 'done'}), signal, tracker.task),
    /Unexpected native capture task/);
  assert.equal(tracker.snapshot().last_capture.last_task_state, 'invalid');
});
