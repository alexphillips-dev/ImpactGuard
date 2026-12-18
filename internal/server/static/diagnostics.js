import {element, renderCoverage} from './presentation.js';
import {
  coverageReasonCodes, currentSnapshotFacts, isStorageEvidenceSource, safeCoverageReason, safeFindingRule, snapshotFacts,
} from './explorer.js';
import {msg, number, p, t} from './i18n.js';
import {createBrowserDiagnostics} from './diagnostics-browser.js';
import {projectInventoryDetail} from './diagnostics-inventory.js';
import {projectAttemptScope, projectRuntimeDetail, projectSourceMode} from './diagnostics-runtime.js';

const maxOperations = 32;
const supportFilename = 'impactguard-diagnostics.json';
const environmentModes = ['demo', 'standalone', 'unraid'];
const freshness = ['demo', 'fresh', 'stale', 'unknown'];
const ages = ['under_1m', '1m_to_15m', '15m_to_1h', '1h_to_1d', '1d_to_7d', 'over_7d', 'future', 'unknown'];
const ageBandEnds = new Map([
  ['under_1m', 60], ['1m_to_15m', 900], ['15m_to_1h', 3600], ['1h_to_1d', 86400], ['1d_to_7d', 604800],
]);
const durations = ['under_100ms', '100ms_to_1s', '1s_to_5s', '5s_to_15s', '15s_to_30s', 'over_30s', 'unknown'];
const sources = ['docker', 'docker-dependencies', 'docker-engine', 'docker-templates', 'operator-dependencies',
  'libvirt', 'libvirt-dependencies', 'unraid', 'unraid-storage', 'unraid-shares', 'storage-path-resolution', 'unraid-api', 'other', 'unknown'];
const discoverySources = ['docker', 'docker-engine', 'docker-templates', 'operator-dependencies', 'libvirt', 'unraid-storage', 'unraid-api'];
const coverageStates = ['complete', 'partial', 'unavailable', 'demo', 'unknown'];
const completeness = ['complete', 'partial', 'unknown'];
const operations = ['graph', 'status', 'impact', 'planner', 'planner-recheck', 'refresh', 'diagnostics', 'history', 'compare'];
const operationOutcomes = ['ok', 'warning', 'http_error', 'network_error', 'invalid_response', 'aborted', 'timed_out', 'snapshot_changed'];
const workerFailures = [
  'worker_permission_denied', 'worker_executable_missing', 'worker_privilege_failed', 'worker_timeout',
  'worker_terminated', 'worker_exit_failed', 'worker_start_failed', 'worker_io_failed',
];
const scenarios = ['failure', 'remove', 'update', 'migration', 'path_change', 'network_change'];

const inventoryFields = {
  resource_kinds: ['pool', 'disk', 'share', 'storage_path', 'container', 'docker_template', 'vm', 'network', 'service', 'backup', 'device', 'other', 'unknown'],
  relations: ['mounts', 'disk_on', 'hosted_on', 'within_share', 'attached_to', 'configured_for', 'shares_network_namespace',
    'requires', 'routes_to', 'protected_by', 'reads_from', 'pool_member', 'other', 'unknown'],
  confidence: ['observed', 'inferred', 'unknown'],
  evidence_sources: ['docker', 'docker_engine', 'docker_templates', 'operator_dependencies', 'libvirt', 'storage_inventory', 'storage_virtual_share', 'synthetic', 'other', 'unknown'],
  evidence_age: ages,
  docker_state: ['created', 'restarting', 'running', 'removing', 'paused', 'exited', 'dead', 'other', 'unknown'],
  docker_template_status: ['matches', 'different', 'installed', 'saved_only', 'unverified', 'ambiguous', 'other', 'unknown'],
  mount_type: ['bind', 'volume', 'block', 'file', 'other', 'unknown'],
  vm_state: ['running', 'idle', 'paused', 'in_shutdown', 'shut_off', 'crashed', 'pmsuspended', 'blocked', 'other', 'unknown'],
  storage_resolution: ['verified', 'virtual_share', 'missing', 'unresolved', 'other', 'unknown'],
  storage_mount_kind: ['smb', 'nfs', 'local', 'other', 'unknown'],
  filesystems: ['xfs', 'btrfs', 'zfs', 'ext4', 'reiserfs', 'other', 'unknown'],
  network_attachments: ['none', 'one', 'multiple'],
};
const qualityFields = ['isolated_nodes', 'duplicate_name_groups', 'edges_with_mixed_confidence', 'unknown_relations', 'missing_evidence_times'];
const warningTypes = ['virtual_share_backing', 'docker_inspection_omissions', 'other'];
const unavailableInventory = {
  available: false, graph: {}, storage_paths: {}, storage_devices: {}, workloads: {}, shares: {}, native_api: {},
};
const sourceFindings = [
  'docker_namespace_unresolved', 'docker_active_backing_saved_settings_unavailable', 'docker_storage_settings_unavailable',
  'docker_disabled', 'docker_active_backing_unverified', 'docker_templates_unreadable', 'docker_templates_incomplete',
  'docker_template_entry_type', 'docker_template_too_large', 'docker_template_read_failed', 'docker_template_changed',
  'docker_template_xml_invalid', 'docker_template_duplicate_name', 'docker_template_paths_invalid',
  'docker_template_ports_invalid', 'docker_template_network_invalid', 'docker_template_scan_limit',
  'vm_definitions_incomplete', 'vm_backing_or_network_unresolved', 'operator_catalog_unreadable', 'operator_catalog_invalid',
  'operator_workloads_unavailable', 'proxy_catalog_unreadable', 'proxy_routes_unmatched', 'operator_workloads_unmatched',
  'api_key_unavailable', 'api_version_unsupported', 'api_status_partial', 'api_status_unavailable',
  'retained_last_complete', 'collector_unavailable',
];
const storageReasonLabels = new Map([
  ['invalid_path', msg('Invalid path')],
  ['outside_managed_storage', msg('Outside managed storage')],
  ['external_mount', msg('External mount')],
  ['volume_unverified', msg('Disk or pool unverified')],
  ['mount_table_unavailable', msg('Mount table unavailable')],
  ['mount_not_found', msg('Mount not found')],
  ['mount_scope_uncertain', msg('Mount scope uncertain')],
  ['mount_backing_mismatch', msg('Mount backing mismatch')],
  ['symlink', msg('Symbolic link')],
  ['path_metadata_unavailable', msg('Path metadata unavailable')],
  ['unknown', msg('Unknown reason')],
]);

const versionPatterns = {
  plugin_version: /^\d{4}\.\d{2}\.\d{2}\.\d{2}$/,
  unraid_version: /^\d{1,2}\.\d{1,2}\.\d{1,2}(?:-(?:beta|rc)\.\d{1,2})?$/,
  go_version: /^go\d{1,2}\.\d{1,2}(?:\.\d{1,3})?$/,
};

function allowed(value, options) {
  return options.includes(value) ? value : 'unknown';
}

function asRecord(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function asList(value, limit) {
  return Array.isArray(value) ? value.slice(0, limit).filter(asRecord) : [];
}

function count(value) {
  return Number.isSafeInteger(value) && value >= 0 ? Math.min(value, 1_000_000) : 0;
}

function version(value, field) {
  return typeof value === 'string' && versionPatterns[field].exec(value)?.[0] === value ? value : 'unknown';
}

function histogram(value, keys) {
  if (!asRecord(value)) return {};
  return Object.fromEntries(keys.filter(key => Object.hasOwn(value, key)).map(key => [key, count(value[key])]));
}

function staleObservations(observations, currentKeys) {
  if (!observations) return observations;
  const counts = {...observations};
  for (const key of currentKeys) {
    if (!Object.hasOwn(counts, key)) continue;
    counts.stale = count((counts.stale ?? 0) + counts[key]);
    delete counts[key];
  }
  return counts;
}

function reasonField(row, aggregated = false) {
  const reason = aggregated && row.reason === 'multiple' ? row.reason : safeCoverageReason(row.reason);
  return reason ? {reason} : {};
}

function reasonCounts(value) {
  return histogram(value, ['not_reported', ...coverageReasonCodes]);
}

// No source object is serialized directly. Unknown fields are ignored even if
// the gateway supplies them, and dynamic values must belong to known categories.
export function projectDiagnosticSummary(value) {
  if (!asRecord(value) || !['1.0', '2.0'].includes(value.schema_version) ||
      value.kind !== 'impactguard-diagnostics' || value.sanitized !== true) return null;
  const {environment, snapshot, inventory, discovery, history} = value;
  if (![environment, snapshot, inventory, discovery, history].every(asRecord) || !Array.isArray(value.coverage)) return null;
  if (!environmentModes.includes(environment.mode)) return null;
  const possibleBacking = inventory.storage_possible_backing;
  const multipleBacking = inventory.storage_multiple_backing;
  const storageReasons = Object.entries(histogram(inventory.storage_unresolved_reasons, [...storageReasonLabels.keys()]))
    .filter(([, total]) => total > 0);
  const extended = value.schema_version === '2.0';
  const inventoryDetail = extended ? projectInventoryDetail(value.inventory_detail) : undefined;
  const runtimeDetail = extended ? projectRuntimeDetail(value.runtime_detail) : undefined;
  return {
    schema_version: value.schema_version,
    kind: 'impactguard-diagnostics',
    sanitized: true,
    environment: {
      mode: environment.mode,
      plugin_version: version(environment.plugin_version, 'plugin_version'),
      unraid_version: version(environment.unraid_version, 'unraid_version'),
      go_version: version(environment.go_version, 'go_version'),
      os: allowed(environment.os, ['linux', 'windows', 'darwin', 'freebsd', 'other']),
      architecture: allowed(environment.architecture, ['amd64', 'arm64', '386', 'arm', 'other']),
    },
    snapshot: {
      state: allowed(snapshot.state, ['available', 'absent', 'rejected', 'invalid', 'unknown']),
      freshness: allowed(snapshot.freshness, freshness),
      ...(freshness.includes(snapshot.capture_freshness) ? {capture_freshness: snapshot.capture_freshness} : {}),
      coverage_state: allowed(snapshot.coverage_state, completeness),
      age: allowed(snapshot.age, ages),
      size: allowed(snapshot.size, ['empty', 'under_64kib', '64kib_to_1mib', '1mib_to_5mib', '5mib_and_over', 'unknown']),
      warning_count: count(snapshot.warning_count),
      ...(extended ? {warning_types: histogram(snapshot.warning_types, warningTypes)} : {}),
    },
    coverage: asList(value.coverage, sources.length * coverageStates.length * ages.length * 2).map(row => ({
      source: allowed(row.source, sources),
      status: allowed(row.status, coverageStates),
      stale: row.stale === true,
      age: allowed(row.age, ages),
      count: count(row.count),
      ...reasonField(row, true),
      ...(extended ? {reason_counts: reasonCounts(row.reason_counts)} : {}),
      ...(extended && asRecord(row.source_findings) ? {source_findings: histogram(row.source_findings, sourceFindings)} : {}),
    })),
    inventory: {
      node_count: count(inventory.node_count),
      edge_count: count(inventory.edge_count),
      ...Object.fromEntries(Object.entries(inventoryFields).map(([field, keys]) => [field, histogram(inventory[field], keys)])),
      ...(Number.isSafeInteger(possibleBacking) && possibleBacking > 0 && possibleBacking <= 1_000_000
        ? {storage_possible_backing: possibleBacking} : {}),
      ...(count(multipleBacking) ? {storage_multiple_backing: count(multipleBacking)} : {}),
      ...(storageReasons.length ? {storage_unresolved_reasons: Object.fromEntries(storageReasons)} : {}),
      quality: Object.fromEntries(qualityFields.map(field => [field, count(inventory.quality?.[field])])),
    },
    ...(extended ? {inventory_detail: inventoryDetail ?? unavailableInventory} : {}),
    discovery: {
      runtime_state: allowed(discovery.runtime_state, ['ready', 'absent', 'rejected', 'unknown']),
      journal_state: allowed(discovery.journal_state, ['available', 'absent', 'rejected', 'invalid', 'unknown']),
      attempts: asList(discovery.attempts, 24).map(attempt => ({
        age: allowed(attempt.age, ages),
        duration: allowed(attempt.duration, durations),
        outcome: allowed(attempt.outcome, ['succeeded', 'partial', 'unavailable', 'failed', 'timed_out', 'in_progress', 'unknown']),
        history_outcome: allowed(attempt.history_outcome, ['saved', 'failed', 'skipped', 'unknown']),
        ...(extended ? projectAttemptScope(attempt.scope) : {}),
        sources: asList(attempt.sources, discoverySources.length).map(row => ({
          source: allowed(row.source, discoverySources),
          duration: allowed(row.duration, durations),
          outcome: allowed(row.outcome, ['complete', 'partial', 'unavailable', 'failed', 'timed_out', 'unknown']),
          ...reasonField(row),
          ...(extended ? projectSourceMode(row) : {}),
        })),
      })),
    },
    history: {
      state: allowed(history.state, ['available', 'absent', 'busy', 'rejected', 'unavailable', 'unknown']),
      snapshots: count(history.snapshots),
      unavailable: count(history.unavailable),
    },
    ...(runtimeDetail ? {runtime_detail: runtimeDetail} : {}),
  };
}

function supportChecks(server) {
  if (!server) return ['server_diagnostics_unavailable'];
  const checks = [];
  const snapshot = server.snapshot;
  if (snapshot.state !== 'available') checks.push('snapshot_unavailable');
  else if (snapshot.freshness === 'stale') checks.push('capture_or_source_stale');
  if (snapshot.coverage_state === 'partial') checks.push('coverage_incomplete');
  if (server.coverage.some(row => row.stale)) checks.push('retained_observations_present');
  if (server.coverage.some(row => row.source === 'storage-path-resolution' &&
      ['partial', 'unavailable'].includes(row.status))) checks.push('storage_path_coverage_incomplete');
  if ((server.inventory.storage_resolution.unresolved ?? 0) > 0) checks.push('unresolved_storage_paths_present');
  if (server.discovery.attempts.some(attempt => ['failed', 'timed_out'].includes(attempt.outcome))) checks.push('recent_capture_failures');
  if (server.history.unavailable > 0) checks.push('history_entries_unavailable');
  const watcher = server.runtime_detail?.watcher;
  if (watcher?.state === 'stale') checks.push('watcher_stale');
  if (watcher?.storage_pending || watcher?.mover_state === 'active') checks.push('storage_revalidation_pending');
  return checks;
}

function durationBand(milliseconds) {
  if (!Number.isFinite(milliseconds) || milliseconds < 0) return 'unknown';
  return durations[[100, 1_000, 5_000, 15_000, 30_000, Infinity].findIndex(bound => milliseconds < bound)];
}

function scenarioSummary(report) {
  if (!asRecord(report)) return null;
  const findingsByRule = {};
  const findingsBySeverity = {};
  const findingsByStatus = {};
  for (const row of asList(report.findings, 1_000)) {
    const rule = safeFindingRule(row.rule_id);
    const severity = allowed(row.severity, ['info', 'warning', 'blocker']);
    const status = allowed(row.check_status, ['observed', 'inferred', 'unknown']);
    findingsByRule[rule] = (findingsByRule[rule] ?? 0) + 1;
    findingsBySeverity[severity] = (findingsBySeverity[severity] ?? 0) + 1;
    findingsByStatus[status] = (findingsByStatus[status] ?? 0) + 1;
  }
  const coverageLimitSources = {};
  const coverageLimitReasons = {};
  for (const row of asList(report.coverage_limits, 1_000)) {
    const source = allowed(row.source, sources);
    const reason = safeCoverageReason(row.reason) ?? 'not_reported';
    coverageLimitSources[source] = (coverageLimitSources[source] ?? 0) + 1;
    coverageLimitReasons[reason] = (coverageLimitReasons[reason] ?? 0) + 1;
  }
  const recovery = report.recovery;
  const size = value => Array.isArray(value) ? count(value.length) : 0;
  return {
    scenario: allowed(report.scenario, scenarios),
    resource_kind: allowed(report.selected?.kind, inventoryFields.resource_kinds),
    freshness: allowed(report.freshness, freshness),
    ...(freshness.includes(report.capture_freshness) ? {capture_freshness: report.capture_freshness} : {}),
    ...(completeness.includes(report.coverage_state) ? {coverage_state: report.coverage_state} : {}),
    risk: allowed(report.risk, ['low', 'moderate', 'high', 'critical', 'unknown']),
    ...(Number.isInteger(report.risk_score) && report.risk_score >= 0 && report.risk_score <= 100 ? {risk_score: report.risk_score} : {}),
    observed_count: count(report.observed_count),
    inferred_count: count(report.inferred_count),
    finding_count: size(report.findings),
    affected_by_kind: histogram(report.by_kind, inventoryFields.resource_kinds),
    warning_count: size(report.warnings),
    coverage_limit_sources: coverageLimitSources,
    coverage_limit_reasons: coverageLimitReasons,
    findings_by_rule: findingsByRule,
    findings_by_severity: findingsBySeverity,
    findings_by_check_status: findingsByStatus,
    details_limited: report.details_limited === true,
    ...(asRecord(recovery) ? {recovery: {
      readiness: allowed(recovery.readiness, ['unknown', 'backup_present_unverified', 'verified_restore']),
      ordered_components: size(recovery.restore_order),
      unresolved_components: size(recovery.unresolved_order),
      external_prerequisites: size(recovery.external_prerequisites),
      checks: size(recovery.checks),
    }} : {}),
  };
}

function browserFamily() {
  const agent = navigator.userAgent;
  if (/\b(?:Edg|EdgA|EdgiOS)\//.test(agent)) return 'edge';
  if (/\b(?:Firefox|FxiOS)\//.test(agent)) return 'firefox';
  if (/\b(?:Chrome|HeadlessChrome|Chromium|CriOS)\//.test(agent)) return 'chromium';
  if (/\bVersion\/[^\s]+.*\bSafari\//.test(agent)) return 'safari';
  return 'other';
}

function browserEnvironment(root) {
  const native = Boolean(root.dataset.apiGateway);
  const matches = query => window.matchMedia(query).matches;
  const colors = getComputedStyle(root);
  const scheme = colors.colorScheme;
  const stockTheme = colors.getPropertyValue('--ig-unraid-theme').trim();
  return {
    mode: native ? 'unraid' : 'standalone',
    browser_family: browserFamily(),
    viewport: matches('(max-width: 480px)') ? 'compact' : matches('(max-width: 1100px)') ? 'medium' : 'wide',
    theme: scheme === 'dark' || scheme === 'light' ? scheme : matches('(prefers-color-scheme: dark)') ? 'dark' : 'light',
    ...(native && ['black', 'white', 'azure', 'gray'].includes(stockTheme) ? {unraid_theme: stockTheme} : {}),
    pointer: matches('(pointer: coarse)') ? 'coarse' : matches('(pointer: fine)') ? 'fine' : 'none',
    reduced_motion: matches('(prefers-reduced-motion: reduce)'),
  };
}

const modeLabels = new Map([['demo', msg('Synthetic demo')], ['standalone', msg('Standalone')], ['unraid', msg('Unraid WebGUI')]]);
const statusLabels = new Map([
  ['available', msg('available')], ['absent', msg('absent')], ['rejected', msg('rejected')], ['invalid', msg('invalid')],
  ['busy', msg('busy')], ['unavailable', msg('unavailable')],
]);
const readable = value => t(statusLabels.get(value) ?? msg('unknown'));

function downloadBundle(root, file) {
  const url = URL.createObjectURL(file);
  const link = element('a');
  link.href = url;
  link.download = supportFilename;
  root.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function bindWorkspaceTabs(root, opened, closed = {}) {
  const tabs = [...root.querySelectorAll('.workspace-tabs [role=tab]')];
  const breadcrumb = root.querySelector('#workspace-view');
  const activate = tab => {
    const previous = tabs.find(button => button.getAttribute('aria-selected') === 'true');
    for (const button of tabs) {
      const active = button === tab;
      button.setAttribute('aria-selected', String(active));
      button.tabIndex = active ? 0 : -1;
      root.querySelector('#' + button.getAttribute('aria-controls')).hidden = !active;
    }
    breadcrumb.textContent = tab.textContent;
    if (previous !== tab) {
      closed[previous?.id]?.();
      opened[tab.id]?.();
    }
  };
  for (const [index, tab] of tabs.entries()) {
    tab.disabled = false;
    tab.addEventListener('click', () => activate(tab));
    tab.addEventListener('keydown', event => {
      const horizontalStep = getComputedStyle(root).direction === 'rtl' ? -1 : 1;
      const targets = {
        ArrowRight: (index + horizontalStep + tabs.length) % tabs.length,
        ArrowDown: (index + 1) % tabs.length,
        ArrowLeft: (index - horizontalStep + tabs.length) % tabs.length,
        ArrowUp: (index + tabs.length - 1) % tabs.length,
        Home: 0,
        End: tabs.length - 1,
      };
      if (!Object.hasOwn(targets, event.key)) return;
      event.preventDefault();
      const next = tabs[targets[event.key]];
      activate(next);
      next.focus();
    });
  }
}

export function createDiagnostics(root, request, refreshEvidence, storageEvidencePending) {
  const lookup = id => root.querySelector('#' + id);
  const status = lookup('diagnostic-status');
  const reload = lookup('diagnostic-reload');
  const download = lookup('diagnostic-download');
  const preview = lookup('diagnostic-preview');
  const disclosure = lookup('diagnostic-file');
  const fileSize = lookup('diagnostic-size');
  lookup('diagnostic-filename').textContent = supportFilename;
  const panel = lookup('diagnostics-panel');
  const summary = lookup('diagnostic-summary');
  const coverage = {freshness: lookup('snapshot-freshness'), coverageStatus: lookup('coverage-status'), coverageList: lookup('coverage-list')};
  const mode = lookup('diagnostic-mode');
  const versions = lookup('diagnostic-environment');
  const counts = lookup('diagnostic-inventory');
  const historyFacts = lookup('diagnostic-history');
  const storage = lookup('diagnostic-storage');
  const storageCounts = lookup('diagnostic-storage-counts');
  const storageUnresolved = lookup('diagnostic-storage-unresolved');
  const storageReasons = lookup('diagnostic-storage-reasons');
  const recentOperations = [];
  const detail = createBrowserDiagnostics(root);
  let server = null;
  let workerFailure;
  let localCoverage = null;
  let activeScenario = null;
  let lastScenario = null;
  let loaded = false;
  let loading = false;
  let needsReload = true;
  let downloadPending = false;
  let refreshAt = 0;
  let sourceRefreshAt = Infinity;
  let previewTimer;

  function serverForExport() {
    if (!server || !storageEvidencePending() || server.snapshot.state !== 'available') return server;
    // A diagnostics request can finish before the activity transition is
    // validated. Treat file placements and topology as observations of the capture.
    const inventory = server.inventory_detail;
    const {file_placements, entries_per_file_check, ...storagePaths} = inventory?.storage_paths ?? {};
    storagePaths.file_checks = staleObservations(storagePaths.file_checks, ['complete', 'incomplete']);
    const devices = inventory?.storage_devices;
    return {...server,
      snapshot: {...server.snapshot, coverage_state: 'partial',
        freshness: server.snapshot.freshness === 'fresh' ? 'stale' : server.snapshot.freshness},
      coverage: server.coverage.map(row => isStorageEvidenceSource(row.source)
        && ['complete', 'partial'].includes(row.status) ? {...row, stale: true} : row),
      ...(inventory ? {inventory_detail: {
        ...inventory, storage_paths: storagePaths,
        storage_devices: {...devices,
          pool_census: staleObservations(devices?.pool_census, ['current']),
          outcome_observation: staleObservations(devices?.outcome_observation, ['current']),
        },
      }} : {}),
    };
  }

  function serializedBundle() {
    const compatibleServer = serverForExport();
    const checks = supportChecks(compatibleServer);
    if (workerFailure) checks.push(workerFailure);
    if (storageEvidencePending() && !checks.includes('storage_revalidation_pending')) checks.push('storage_revalidation_pending');
    return JSON.stringify({
      schema_version: '2.0',
      kind: 'impactguard-support-bundle',
      sanitized: true,
      privacy: {profile: 'anonymous_aggregate', identifier_policy: 'omitted', timestamps: 'relative_bands', browser_scope: 'current_page'},
      server_status: server ? 'available' : 'unavailable',
      checks,
      server: compatibleServer,
      browser: {
        environment: browserEnvironment(root),
        operations: recentOperations,
        detail: detail.snapshot(),
        ...(activeScenario ? {scenario: activeScenario} : {}),
        ...(!activeScenario && lastScenario ? {last_scenario: lastScenario} : {}),
      },
    }, null, 2) + '\n';
  }

  function updatePreview() {
    if (!loaded || loading || needsReload || panel.hidden) return;
    const content = serializedBundle();
    const file = new Blob([content], {type: 'application/json'});
    if (preview.textContent !== content) {
      preview.textContent = content;
      const kilobytes = file.size >= 1000;
      fileSize.textContent = number(kilobytes ? file.size / 1000 : file.size, {
        style: 'unit', unit: kilobytes ? 'kilobyte' : 'byte', maximumFractionDigits: 1,
      });
    }
    disclosure.hidden = false;
    return file;
  }

  function renderFacts(list, entries) {
    list.replaceChildren(...entries.map(([label, value]) => {
      const fact = element('div');
      fact.append(element('dt', label), element('dd', value));
      return fact;
    }));
  }

  function renderSummary() {
    summary.hidden = !server;
    if (!server) return;
    const {environment, snapshot, inventory, history, discovery} = server;
    mode.textContent = t(modeLabels.get(environment.mode));
    renderFacts(versions, [
      [t('ImpactGuard version'), environment.plugin_version === 'unknown' ? t('unknown') : environment.plugin_version],
      [t('Unraid version'), environment.unraid_version === 'unknown' ? t('unknown') : environment.unraid_version],
    ]);
    renderFacts(counts, [
      [t('Components'), snapshot.state === 'available' ? number(inventory.node_count) : t('Unavailable')],
      [t('Dependencies'), snapshot.state === 'available' ? number(inventory.edge_count) : t('Unavailable')],
    ]);
    const historyRows = [
      [t('History'), history.state === 'available' ? p('{count} snapshot', '{count} snapshots', history.snapshots) : readable(history.state)],
      [t('Refresh history'), discovery.attempts.length
        ? p('{count} recorded attempt', '{count} recorded attempts', discovery.attempts.length) : readable(discovery.journal_state)],
    ];
    if (snapshot.state !== 'available') historyRows.unshift([t('Snapshot'), readable(snapshot.state)]);
    renderFacts(historyFacts, historyRows);

    const {verified = 0, virtual_share: shareLevel = 0, missing = 0, unresolved = 0} = inventory.storage_resolution;
    const reasons = Object.entries(inventory.storage_unresolved_reasons ?? {});
    storage.hidden = !(verified || shareLevel || missing || unresolved || reasons.length);
    storageUnresolved.hidden = !reasons.length;
    const verifiedText = t('{count} physically verified', {count: number(verified)});
    const staleStorage = storageEvidencePending() || snapshot.capture_freshness === 'stale'
      || server.coverage.some(row => row.source === 'storage-path-resolution' && row.stale);
    storageCounts.replaceChildren(...[
      staleStorage && verified ? [verifiedText, t('Stale evidence')].join(' · ') : verifiedText,
      inventory.storage_possible_backing
        ? t('{count} share-level ({possible} with possible backing)', {count: number(shareLevel), possible: number(inventory.storage_possible_backing)})
        : t('{count} share-level', {count: number(shareLevel)}),
      t('{count} missing', {count: number(missing)}),
      t('{count} unresolved', {count: number(unresolved)}),
    ].map(text => element('li', text)));
    renderFacts(storageReasons, reasons.map(([reason, total]) => [t(storageReasonLabels.get(reason)), number(total)]));
  }

  function renderDataCoverage() {
    if (localCoverage) {
      renderCoverage(coverage, currentSnapshotFacts(localCoverage, storageEvidencePending()));
      return;
    }
    const support = serverForExport();
    renderCoverage(coverage, {
      captureState: support?.snapshot.capture_freshness ?? support?.snapshot.freshness,
      coverageState: support?.snapshot.coverage_state ?? 'unknown',
      isDemo: support?.environment.mode === 'demo',
      coverage: support?.coverage.slice(0, 16) ?? [],
      limited: support?.coverage.length > 16,
    });
  }

  function render() {
    renderSummary();
    renderDataCoverage();
    updatePreview();
    schedulePreviewRefresh();
  }

  function schedulePreviewRefresh() {
    clearTimeout(previewTimer);
    if (panel.hidden || !disclosure.open || loading || !Number.isFinite(sourceRefreshAt)) return;
    previewTimer = setTimeout(() => {
      if (panel.hidden || !disclosure.open || loading) return;
      if (Date.now() >= sourceRefreshAt) void load();
      else schedulePreviewRefresh();
    }, Math.max(250, sourceRefreshAt - Date.now()));
  }

  function record(operation, outcome, milliseconds, httpStatus) {
    if (!operations.includes(operation) || !operationOutcomes.includes(outcome)) return;
    const event = {operation, outcome, duration: durationBand(milliseconds)};
    if (Number.isSafeInteger(httpStatus) && httpStatus >= 100 && httpStatus <= 599) event.http_status = httpStatus;
    if (recentOperations.length >= maxOperations) recentOperations.shift();
    recentOperations.push(event);
    updatePreview();
  }

  async function load() {
    if (loading) return;
    clearTimeout(previewTimer);
    loading = true;
    needsReload = false;
    reload.disabled = true;
    reload.textContent = t('Loading diagnostics…');
    download.disabled = true;
    disclosure.hidden = true;
    status.classList.remove('sr-only');
    delete status.dataset.state;
    status.textContent = t('Loading diagnostics…');
    const started = performance.now();
    const requestedAt = Date.now();
    const signal = AbortSignal.timeout(10_000);
    try {
      let failure;
      const value = await request(signal).catch(error => {
        if (error?.status === 503 && workerFailures.includes(error.code)) failure = error.code;
      });
      if (needsReload) return;
      workerFailure = failure;
      const workspace = asRecord(value?.support) ? value : null;
      server = projectDiagnosticSummary(workspace?.support ?? value);
      if (value !== undefined && !server) {
        const elapsed = performance.now() - started;
        record('diagnostics', 'invalid_response', elapsed);
        detail.validation('diagnostics', 'invalid_response');
      }
      const age = workspace?.age_seconds;
      const end = ageBandEnds.get(server?.snapshot.age);
      localCoverage = server?.snapshot.state === 'available' && Array.isArray(workspace?.coverage)
        ? snapshotFacts({coverage: workspace.coverage, collected_at: workspace.collected_at}, {
          mode: server.environment.mode, age_seconds: age,
          capture_freshness: server.snapshot.capture_freshness, freshness: server.snapshot.freshness,
        }, requestedAt)
        : null;
      // Age seconds are rounded down by the server. Reserve that second and
      // include the request time when deciding how long to reuse this band.
      const captureAgeDeadline = end === undefined ? requestedAt + 60_000
        : requestedAt + (Number.isFinite(age) && age >= 0 ? Math.max(0, end - age - 1) * 1000 : 0);
      sourceRefreshAt = localCoverage ? currentSnapshotFacts(localCoverage, false, requestedAt).nextExpiry : Infinity;
      refreshAt = Math.min(captureAgeDeadline, sourceRefreshAt - 1000);
    } finally {
      loading = false;
      if (needsReload) {
        if (!panel.hidden) void load();
      } else {
        loaded = true;
        reload.disabled = false;
        reload.textContent = t('Reload diagnostics');
        download.disabled = false;
        status.dataset.state = server ? 'ready' : 'unavailable';
        status.classList.toggle('sr-only', Boolean(server));
        status.textContent = server
          ? t('The support file is ready to preview or download.')
          : t('Server diagnostics are unavailable. You can still download the browser diagnostics.');
        if (workerFailure) status.textContent += ` (${workerFailure})`;
        render();
        if (downloadPending) {
          downloadPending = false;
          const file = updatePreview();
          if (file) downloadBundle(root, file);
        }
      }
    }
  }

  reload.addEventListener('click', load);
  disclosure.addEventListener('toggle', () => {
    if (disclosure.open && !loading && Date.now() >= refreshAt) void load();
    else schedulePreviewRefresh();
  });
  download.addEventListener('click', () => {
    refreshEvidence();
    if (loading || needsReload || Date.now() >= refreshAt) {
      downloadPending = true;
      void load();
      return;
    }
    const file = updatePreview();
    if (file) downloadBundle(root, file);
  });
  return {
    detail,
    open() {
      if (needsReload || Date.now() >= refreshAt) void load();
      else render();
    },
    inventoryChanged() {
      needsReload = true;
      if (!panel.hidden) void load();
    },
    record,
    setScenario(report) {
      activeScenario = scenarioSummary(report);
      if (activeScenario) lastScenario = activeScenario;
      updatePreview();
    },
  };
}
