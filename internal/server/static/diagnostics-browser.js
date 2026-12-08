// This tracker retains only fixed categories, booleans, and bounded counts.
// It never stores request URLs, errors, graph objects, or selected identifiers.
const maxCount = 1_000_000;
const maxEvents = 32;
const maxFailures = 16;
const maxPreviewRows = 20_000;
const workspaces = ['dependency_map', 'planner', 'diagnostics'];
const kinds = ['backup', 'container', 'device', 'disk', 'docker_template', 'filesystem', 'host',
  'network', 'pool', 'service', 'share', 'storage_path', 'vm', 'other'];
const relations = ['attached_to', 'configured_for', 'disk_on', 'hosted_on', 'mounts', 'pool_member',
  'protected_by', 'reads_from', 'requires', 'routes_to', 'shares_network_namespace', 'within_share', 'other'];
const scenarios = ['failure', 'remove', 'update', 'migration', 'path_change', 'network_change'];
const actions = ['stop_container', 'remove_container', 'offline_pool', 'fail_disk', 'remove_disk'];
const captureOutcomes = ['started', 'ok', 'warning', 'busy', 'failed', 'timed_out', 'reload_failed'];
const taskStates = ['queued', 'running', 'done', 'warning', 'error', 'invalid'];
const transportStates = ['disabled', 'polling', 'connecting', 'connected', 'retrying', 'paused'];
const operations = ['graph', 'status', 'impact', 'planner', 'refresh', 'diagnostics', 'history', 'compare', 'activity', 'refresh_task'];
const operationOutcomes = ['ok', 'warning', 'http_error', 'network_error', 'invalid_response', 'aborted', 'timed_out', 'snapshot_changed'];
const eventNames = [
  'open_dependency_map', 'open_planner', 'open_diagnostics', 'map_view_changed', 'planner_view_changed',
  'map_filter_changed', 'planner_filter_changed', 'result_exclusions_changed', 'map_trace_focused', 'planner_trace_focused',
  'map_evidence_selected', 'planner_evidence_selected', 'planner_preview_started', 'planner_preview_applied',
  'planner_preview_storage_recheck', 'planner_snapshot_changed', 'planner_preview_auth', 'planner_preview_invalid',
  'planner_preview_timeout', 'planner_preview_failed', 'planner_undo', 'planner_reset', 'planner_rebase',
  'planner_rebase_failed', 'planner_retry', 'comparison_opened', 'comparison_closed', 'history_loaded', 'history_failed',
  'comparison_loaded', 'comparison_failed', 'automatic_capture_started', 'manual_capture_started', 'capture_ok',
  'capture_warning', 'capture_busy', 'capture_failed', 'capture_timed_out', 'capture_reload_failed', 'snapshot_activity_updated',
  'sse_connected', 'sse_retrying', 'sse_notification', 'native_task_queued', 'native_task_running',
  'native_task_done', 'native_task_warning', 'native_task_error', 'native_task_invalid',
  'map_pdf_download_started', 'map_pdf_failed', 'planner_pdf_download_started', 'planner_pdf_failed',
];
const changeClasses = ['mover', 'storage', 'hardware', 'docker', 'libvirt', 'network', 'configuration', 'array-log', 'storage-log'];

function member(value, options, fallback = 'unknown') {
  return options.includes(value) ? value : fallback;
}

function filterValue(value, options) {
  return !value ? 'all' : member(value, options, 'other');
}

function count(value) {
  return Number.isSafeInteger(value) && value >= 0 ? Math.min(maxCount, value) : 0;
}

function increment(values, key) {
  values[key] = Math.min(maxCount, (values[key] ?? 0) + 1);
}

function ageBand(value) {
  if (!Number.isFinite(value) || value < 0) return 'unknown';
  if (value < 60_000) return 'under_1m';
  if (value < 900_000) return '1m_to_15m';
  if (value < 3_600_000) return '15m_to_1h';
  if (value < 86_400_000) return '1h_to_1d';
  return 'over_1d';
}

function durationBand(value) {
  if (!Number.isFinite(value) || value < 0) return 'unknown';
  if (value < 100) return 'under_100ms';
  if (value < 1_000) return '100ms_to_1s';
  if (value < 5_000) return '1s_to_5s';
  if (value < 15_000) return '5s_to_15s';
  if (value < 30_000) return '15s_to_30s';
  return 'over_30s';
}

function statusBand(value) {
  if ([200, 202, 400, 401, 403, 404, 409, 413, 429, 500, 502, 503, 504].includes(value)) return String(value);
  return Number.isInteger(value) && value >= 100 && value <= 599 ? 'other' : 'none';
}

function zoomBand(value) {
  if (!Number.isFinite(value) || value <= 0) return 'unknown';
  if (value < 0.5) return 'under_50_percent';
  if (value < 1) return '50_to_99_percent';
  if (value < 1.5) return '100_to_149_percent';
  if (value < 2) return '150_to_199_percent';
  return '200_percent_or_higher';
}

function states(value, options) {
  const histogram = {};
  if (Array.isArray(value)) {
    for (const row of value.slice(0, maxPreviewRows)) increment(histogram, member(row?.state, options));
  }
  return histogram;
}

function previewStats(value, storageRecheck) {
  if (!value || typeof value !== 'object') return undefined;
  const verification = {paths: 0, complete_paths: 0, files_on_pool: 0, files_elsewhere: 0, multiple_locations: 0, unverified: 0};
  const proofs = value.storage_verification;
  if (Array.isArray(proofs) && !storageRecheck) {
    for (const row of proofs.slice(0, maxPreviewRows)) {
      if (!row || typeof row !== 'object') continue;
      verification.paths++;
      if (row.complete === true) verification.complete_paths++;
      for (const key of ['files_on_pool', 'files_elsewhere', 'multiple_locations', 'unverified']) {
        verification[key] = Math.min(maxCount, verification[key] + count(row[key]));
      }
    }
  }
  return {
    action: member(value.action, actions),
    resource_kind: member(value.report?.selected?.kind, kinds),
    capture_freshness: member(value.capture_freshness, ['demo', 'fresh', 'stale']),
    coverage: member(value.report?.coverage_state, ['complete', 'partial']),
    details_limited: value.report?.details_limited === true,
    storage_changing: storageRecheck || value.storage_changing === true,
    storage_outcome_unknown: value.storage_outcome_unknown === true,
    storage_assessment: storageRecheck ? 'suppressed' : member(value.storage_assessment,
      ['pool_expected_available', 'pool_expected_unavailable', 'pool_outcome_unknown', 'array_slot_emulated'], 'none'),
    component_states: states(value.components, ['affected', 'uncertain', 'partial']),
    relationship_states: states(value.relationships, ['affected', 'uncertain', 'partial', 'broken']),
    aggregation_limited: [value.components, value.relationships, proofs].some(rows => Array.isArray(rows) && rows.length > maxPreviewRows),
    file_verification: verification,
  };
}

export function createBrowserDiagnostics(root) {
  const started = performance.now();
  let activeWorkspace = 'dependency_map';
  let selection;
  let exclusions;
  const maps = {};
  let planner;
  let comparison;
  let lastCapture;
  let task = 'none';
  let transport = root.dataset.activityEnabled === 'true' ? 'polling' : 'disabled';
  let activity;
  const requests = {};
  const events = [];
  const failures = [];
  const eventCounts = {};

  function event(name) {
    if (!eventNames.includes(name)) return;
    increment(eventCounts, name);
    if (events.length === maxEvents) events.shift();
    events.push({name, at: performance.now()});
  }

  function requestEntry(route) {
    return requests[route] ??= {outcomes: {}, durations: {}, responses: {}};
  }

  return {
    event,
    workspace(name) {
      if (!workspaces.includes(name) || activeWorkspace === name) return;
      activeWorkspace = name;
      event(`open_${name}`);
    },
    selection({resourceFilter, searchActive, choices, scenario}) {
      selection = {kind_filter: filterValue(resourceFilter, kinds), search_active: searchActive === true,
        matches: count(choices), scenario: member(scenario, scenarios)};
    },
    resultExclusions(rules) {
      const settings = {};
      let unknownRules = 0;
      const unique = new Set(Array.isArray(rules) ? rules.slice(0, 300) : []);
      for (const rule of unique) {
        if (typeof rule !== 'string' || rule.length > 44) continue;
        const [kind, confidence, extra] = rule.split(':');
        if (extra !== undefined || !['observed', 'inferred'].includes(confidence)) continue;
        if (!kinds.includes(kind)) {
          unknownRules++;
          continue;
        }
        (settings[kind] ??= {})[confidence] = true;
      }
      exclusions = {rules_by_kind: settings, unknown_rule_count: unknownRules};
    },
    map(scope, value) {
      if (!['dependency_map', 'planner'].includes(scope)) return;
      maps[scope] = {
        view: member(value.view, ['diagram', 'list', 'overview']),
        view_selection: value.explicit === true ? 'explicit' : 'automatic',
        selected_kind: member(value.selectedKind, kinds, 'none'),
        confidence_filter: filterValue(value.confidence, ['observed', 'inferred']),
        relation_filter: filterValue(value.relation, relations),
        overview_kind_filter: filterValue(value.overviewKind, kinds),
        overview_search_active: value.overviewSearchActive === true,
        overview_matches: count(value.overviewMatches),
        result_exclusions_active: value.exclusionsActive === true,
        visible_components: count(value.visibleComponents),
        visible_relationships: count(value.visibleRelationships),
        excluded_components: count(value.hiddenComponents),
        moved_cards: count(value.movedCards),
        inspected: member(value.inspectType, ['node', 'edge', 'impact'], 'none'),
        trace_active: value.traceActive === true,
        zoom: zoomBand(value.zoom),
      };
    },
    planner(value) {
      const stats = previewStats(value.preview, value.status === 'storage_recheck');
      planner = {
        status: member(value.status, ['awaiting_capture', 'no_target', 'awaiting_action', 'pending', 'ready', 'storage_recheck',
          'snapshot_changed', 'unauthorized', 'invalid_response', 'timed_out', 'failed']),
        resource_kind: member(value.resourceKind, kinds, 'none'),
        filter: filterValue(value.resourceFilter, kinds),
        choices: count(value.choices),
        action: !value.action ? 'none' : member(value.action, actions),
        pin: member(value.pin, ['none', 'current', 'update_available', 'conflict', 'rebasing']),
        undo_depth: Math.min(32, count(value.undoDepth)),
        storage_rechecking: value.storageChanging === true,
        ...(stats ? {last_preview: stats} : planner?.last_preview ? {last_preview: planner.last_preview} : {}),
      };
    },
    comparison(value) {
      comparison = {
        open: value.open === true,
        state: member(value.state, ['standalone', 'idle', 'loading_history', 'history_ready', 'history_failed',
          'pair_ready', 'pair_invalid', 'comparing', 'ready', 'failed']),
        snapshots: count(value.snapshots),
        unreadable: count(value.unreadable),
        resource_changes: count(value.resourceChanges),
        relationship_changes: count(value.relationshipChanges),
        suppressed_resource_removals: count(value.suppressedResourceRemovals),
        suppressed_relationship_removals: count(value.suppressedRelationshipRemovals),
        details_limited: value.detailsLimited === true,
      };
    },
    capture(trigger, method, outcome) {
      if (!['automatic', 'manual'].includes(trigger) || !['direct', 'task_tray'].includes(method) ||
          !captureOutcomes.includes(outcome)) return;
      if (outcome === 'started') {
        task = 'none';
        event(`${trigger}_capture_started`);
      } else event(`capture_${outcome}`);
      lastCapture = {trigger, method, outcome};
    },
    task(value) {
      if (!taskStates.includes(value) || value === task) return;
      task = value;
      event(`native_task_${value}`);
    },
    transport(value) {
      if (!transportStates.includes(value) || transport === value) return;
      transport = value;
      if (['connected', 'retrying'].includes(value)) event(`sse_${value}`);
    },
    activity(value, pendingStorage) {
      const changes = Array.isArray(value?.changes) ? value.changes.slice(0, 32) : [];
      activity = {
        watcher: member(value?.watcher, ['active', 'stale', 'unavailable']),
        mover: member(value?.mover, ['idle', 'active']),
        mover_phase: member(value?.mover_phase, ['idle', 'running', 'tracking']),
        pending_storage: pendingStorage === true,
        refreshing: value?.refreshing === true,
        change_classes: changeClasses.filter(category => changes.includes(category)),
      };
    },
    request(operation, outcome, milliseconds, status) {
      const route = operation === 'refresh-task' ? 'refresh_task' : operation;
      if (!operations.includes(route) || !operationOutcomes.includes(outcome)) return;
      const entry = requestEntry(route);
      const duration = durationBand(milliseconds);
      const response = statusBand(status);
      increment(entry.outcomes, outcome);
      increment(entry.durations, duration);
      increment(entry.responses, response);
      entry.last = {outcome, duration, response};
      if (outcome !== 'ok') {
        if (failures.length === maxFailures) failures.shift();
        failures.push({operation: route, outcome, duration, response, at: performance.now()});
      }
    },
    validation(operation, outcome) {
      if (!operations.includes(operation) || !['invalid_response', 'snapshot_changed'].includes(outcome)) return;
      const entry = requestEntry(operation);
      increment(entry.validation ??= {}, outcome);
    },
    snapshot() {
      const now = performance.now();
      const bundle = {
        session: {
          workspace: activeWorkspace,
          age: ageBand(now - started),
          text_direction: root.dir === 'rtl' ? 'rtl' : 'ltr',
          browser_features: {
            event_source: typeof globalThis.EventSource === 'function',
            resize_observer: typeof globalThis.ResizeObserver === 'function',
            canvas_blob: typeof globalThis.HTMLCanvasElement?.prototype?.toBlob === 'function',
            blob_url: typeof URL.createObjectURL === 'function',
            intl_segmenter: typeof Intl.Segmenter === 'function',
          },
          event_limit: maxEvents,
        },
        ...(selection ? {selection} : {}),
        ...(exclusions ? {result_exclusions: exclusions} : {}),
        maps,
        ...(planner ? {planner} : {}),
        ...(comparison ? {comparison} : {}),
        ...(lastCapture ? {last_capture: {...lastCapture, last_task_state: task}} : {}),
        native_activity: {transport, ...(activity ? {reported: activity} : {})},
        requests,
        recent_request_issues: failures.map(({at, ...row}) => ({...row, age: ageBand(now - at)})),
        recent_events: events.map(({name, at}) => ({name, age: ageBand(now - at)})),
        event_counts: eventCounts,
      };
      return structuredClone(bundle);
    },
  };
}
