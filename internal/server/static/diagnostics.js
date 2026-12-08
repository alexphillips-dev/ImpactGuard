import {element, renderCoverage} from './presentation.js';
import {
  coverageReasonLabel, coverageSourceLabel, safeCoverageReason, safeFindingRule, snapshotFacts,
} from './explorer.js';
import {msg, number, p, t} from './i18n.js';

const maxOperations = 32;
const environmentModes = ['demo', 'standalone', 'unraid'];
const freshness = ['demo', 'fresh', 'stale', 'unknown'];
const ages = ['under_1m', '1m_to_15m', '15m_to_1h', '1h_to_1d', '1d_to_7d', 'over_7d', 'future', 'unknown'];
const durations = ['under_100ms', '100ms_to_1s', '1s_to_5s', '5s_to_15s', '15s_to_30s', 'over_30s', 'unknown'];
const sources = ['docker', 'docker-dependencies', 'libvirt', 'libvirt-dependencies', 'unraid', 'unraid-storage', 'unraid-shares', 'storage-path-resolution', 'other', 'unknown'];
const coverageStates = ['complete', 'partial', 'unavailable', 'demo', 'unknown'];
const completeness = ['complete', 'partial', 'unknown'];
const operations = ['graph', 'status', 'impact', 'refresh', 'diagnostics', 'history', 'compare'];
const operationOutcomes = ['ok', 'warning', 'http_error', 'network_error', 'invalid_response', 'aborted', 'timed_out', 'snapshot_changed'];
const scenarios = ['failure', 'remove', 'update', 'migration', 'path_change', 'network_change'];

const inventoryFields = {
  resource_kinds: ['pool', 'disk', 'share', 'storage_path', 'container', 'vm', 'network', 'service', 'backup', 'device', 'other', 'unknown'],
  relations: ['mounts', 'disk_on', 'hosted_on', 'within_share', 'attached_to', 'configured_for', 'shares_network_namespace',
    'requires', 'routes_to', 'protected_by', 'reads_from', 'other', 'unknown'],
  confidence: ['observed', 'inferred', 'unknown'],
  evidence_sources: ['docker', 'libvirt', 'storage_inventory', 'storage_virtual_share', 'synthetic', 'other', 'unknown'],
  evidence_age: ages,
  docker_state: ['created', 'restarting', 'running', 'removing', 'paused', 'exited', 'dead', 'other', 'unknown'],
  mount_type: ['bind', 'volume', 'block', 'file', 'other', 'unknown'],
  vm_state: ['running', 'idle', 'paused', 'in_shutdown', 'shut_off', 'crashed', 'pmsuspended', 'blocked', 'other', 'unknown'],
  storage_resolution: ['verified', 'virtual_share', 'missing', 'unresolved', 'other', 'unknown'],
  filesystems: ['xfs', 'btrfs', 'zfs', 'ext4', 'reiserfs', 'other', 'unknown'],
  network_attachments: ['none', 'one', 'multiple'],
};
const qualityFields = ['isolated_nodes', 'duplicate_name_groups', 'edges_with_mixed_confidence', 'unknown_relations', 'missing_evidence_times'];
const storageReasonLabels = new Map([
  ['invalid_path', msg('Invalid path')],
  ['outside_managed_storage', msg('Outside managed storage')],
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

function reasonField(row, aggregated = false) {
  const reason = aggregated && row.reason === 'multiple' ? row.reason : safeCoverageReason(row.reason);
  return reason ? {reason} : {};
}

// No source object is serialized directly. Unknown fields are ignored even if
// the gateway supplies them, and dynamic values must belong to known categories.
export function projectDiagnosticSummary(value) {
  if (!asRecord(value) || value.schema_version !== '1.0' || value.kind !== 'impactguard-diagnostics' || value.sanitized !== true) return null;
  const {environment, snapshot, inventory, discovery, history} = value;
  if (![environment, snapshot, inventory, discovery, history].every(asRecord) || !Array.isArray(value.coverage)) return null;
  if (!environmentModes.includes(environment.mode)) return null;
  const possibleBacking = inventory.storage_possible_backing;
  const storageReasons = Object.entries(histogram(inventory.storage_unresolved_reasons, [...storageReasonLabels.keys()]))
    .filter(([, total]) => total > 0);
  return {
    schema_version: '1.0',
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
    },
    coverage: asList(value.coverage, sources.length * coverageStates.length * ages.length * 2).map(row => ({
      source: allowed(row.source, sources),
      status: allowed(row.status, coverageStates),
      stale: row.stale === true,
      age: allowed(row.age, ages),
      count: count(row.count),
      ...reasonField(row, true),
    })),
    inventory: {
      node_count: count(inventory.node_count),
      edge_count: count(inventory.edge_count),
      ...Object.fromEntries(Object.entries(inventoryFields).map(([field, keys]) => [field, histogram(inventory[field], keys)])),
      ...(Number.isSafeInteger(possibleBacking) && possibleBacking > 0 && possibleBacking <= 1_000_000
        ? {storage_possible_backing: possibleBacking} : {}),
      ...(storageReasons.length ? {storage_unresolved_reasons: Object.fromEntries(storageReasons)} : {}),
      quality: Object.fromEntries(qualityFields.map(field => [field, count(inventory.quality?.[field])])),
    },
    discovery: {
      runtime_state: allowed(discovery.runtime_state, ['ready', 'absent', 'rejected', 'unknown']),
      journal_state: allowed(discovery.journal_state, ['available', 'absent', 'rejected', 'invalid', 'unknown']),
      attempts: asList(discovery.attempts, 24).map(attempt => ({
        age: allowed(attempt.age, ages),
        duration: allowed(attempt.duration, durations),
        outcome: allowed(attempt.outcome, ['succeeded', 'partial', 'unavailable', 'failed', 'timed_out', 'in_progress', 'unknown']),
        history_outcome: allowed(attempt.history_outcome, ['saved', 'failed', 'skipped', 'unknown']),
        sources: asList(attempt.sources, 3).map(row => ({
          source: allowed(row.source, ['docker', 'libvirt', 'unraid-storage']),
          duration: allowed(row.duration, durations),
          outcome: allowed(row.outcome, ['complete', 'partial', 'unavailable', 'failed', 'timed_out', 'unknown']),
          ...reasonField(row),
        })),
      })),
    },
    history: {
      state: allowed(history.state, ['available', 'absent', 'busy', 'rejected', 'unavailable', 'unknown']),
      snapshots: count(history.snapshots),
      unavailable: count(history.unavailable),
    },
  };
}

function durationBand(milliseconds) {
  if (!Number.isFinite(milliseconds) || milliseconds < 0) return 'unknown';
  return durations[[100, 1_000, 5_000, 15_000, 30_000, Infinity].findIndex(bound => milliseconds < bound)];
}

function scenarioSummary(report) {
  if (!asRecord(report)) return null;
  const findingsByRule = {};
  const findingsBySeverity = {};
  for (const row of asList(report.findings, 1_000)) {
    const rule = safeFindingRule(row.rule_id);
    const severity = allowed(row.severity, ['info', 'warning', 'blocker']);
    findingsByRule[rule] = (findingsByRule[rule] ?? 0) + 1;
    findingsBySeverity[severity] = (findingsBySeverity[severity] ?? 0) + 1;
  }
  return {
    scenario: allowed(report.scenario, scenarios),
    freshness: allowed(report.freshness, freshness),
    ...(freshness.includes(report.capture_freshness) ? {capture_freshness: report.capture_freshness} : {}),
    ...(completeness.includes(report.coverage_state) ? {coverage_state: report.coverage_state} : {}),
    risk: allowed(report.risk, ['low', 'moderate', 'high', 'critical', 'unknown']),
    observed_count: count(report.observed_count),
    inferred_count: count(report.inferred_count),
    finding_count: Array.isArray(report.findings) ? count(report.findings.length) : 0,
    findings_by_rule: findingsByRule,
    findings_by_severity: findingsBySeverity,
    details_limited: report.details_limited === true,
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
const operationLabels = new Map([
  ['graph', msg('Dependency snapshot')], ['status', msg('Snapshot status')], ['impact', msg('Impact analysis')],
  ['refresh', msg('Inventory refresh')], ['diagnostics', msg('Server diagnostics')],
  ['history', msg('Saved snapshots')], ['compare', msg('Snapshot comparison')],
]);
const statusLabels = new Map([
  ['available', msg('available')], ['absent', msg('absent')], ['rejected', msg('rejected')], ['invalid', msg('invalid')],
  ['busy', msg('busy')], ['complete', msg('complete')], ['partial', msg('partial')], ['unavailable', msg('unavailable')], ['demo', msg('demo')],
  ['succeeded', msg('succeeded')], ['failed', msg('failed')], ['in_progress', msg('in progress')],
  ['ok', msg('ok')], ['warning', msg('warning')], ['http_error', msg('HTTP error')], ['network_error', msg('network error')],
  ['invalid_response', msg('invalid response')], ['aborted', msg('aborted')], ['timed_out', msg('timed out')], ['snapshot_changed', msg('snapshot changed')],
  ['under_1m', msg('under 1 minute')], ['1m_to_15m', msg('1 minute to 15 minutes')], ['15m_to_1h', msg('15 minutes to 1 hour')],
  ['1h_to_1d', msg('1 hour to 1 day')], ['1d_to_7d', msg('1 day to 7 days')], ['over_7d', msg('over 7 days')], ['future', msg('future')],
  ['under_100ms', msg('under 100 milliseconds')], ['100ms_to_1s', msg('100 milliseconds to 1 second')], ['1s_to_5s', msg('1 second to 5 seconds')],
  ['5s_to_15s', msg('5 seconds to 15 seconds')], ['15s_to_30s', msg('15 seconds to 30 seconds')], ['over_30s', msg('over 30 seconds')],
]);
const readable = value => t(statusLabels.get(value) ?? msg('unknown'));

function downloadBundle(root, content) {
  const url = URL.createObjectURL(new Blob([content], {type: 'application/json'}));
  const link = element('a');
  link.href = url;
  link.download = 'impactguard-diagnostics.json';
  root.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function bindWorkspaceTabs(root, opened) {
  const tabs = [...root.querySelectorAll('.workspace-tabs [role=tab]')];
  const breadcrumb = root.querySelector('#workspace-view');
  const activate = tab => {
    const changed = tab.getAttribute('aria-selected') !== 'true';
    for (const button of tabs) {
      const active = button === tab;
      button.setAttribute('aria-selected', String(active));
      button.tabIndex = active ? 0 : -1;
      root.querySelector('#' + button.getAttribute('aria-controls')).hidden = !active;
    }
    breadcrumb.textContent = tab.textContent;
    if (changed && tab.id === 'diagnostics-tab') opened();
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

export function createDiagnostics(root, request) {
  const lookup = id => root.querySelector('#' + id);
  const status = lookup('diagnostic-status');
  const reload = lookup('diagnostic-reload');
  const download = lookup('diagnostic-download');
  const preview = lookup('diagnostic-preview');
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
  const captures = lookup('diagnostic-captures');
  const requestList = lookup('diagnostic-operations');
  const recentOperations = [];
  let server = null;
  let snapshotStatus = null;
  let activeScenario = null;
  let loaded = false;
  let loading = false;
  let needsReload = true;

  function serializedBundle() {
    return JSON.stringify({
      schema_version: '1.0',
      kind: 'impactguard-support-bundle',
      sanitized: true,
      server_status: server ? 'available' : 'unavailable',
      server,
      browser: {
        environment: browserEnvironment(root),
        operations: recentOperations,
        ...(activeScenario ? {scenario: activeScenario} : {}),
      },
    }, null, 2) + '\n';
  }

  function updatePreview() {
    if (loaded && !panel.hidden) preview.textContent = serializedBundle();
  }

  function renderOperations() {
    requestList.replaceChildren();
    for (const event of recentOperations.slice(-5).reverse()) {
      const details = [t(operationLabels.get(event.operation)), readable(event.outcome), readable(event.duration)];
      if (event.http_status) details.push(t('HTTP {status}', {status: number(event.http_status, {useGrouping: false})}));
      requestList.append(element('li', details.join(' · ')));
    }
    if (!requestList.children.length) requestList.append(element('li', t('No requests recorded yet.')));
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
    storageCounts.replaceChildren(...[
      t('{count} physically verified', {count: number(verified)}),
      inventory.storage_possible_backing
        ? t('{count} share-level ({possible} with possible backing)', {count: number(shareLevel), possible: number(inventory.storage_possible_backing)})
        : t('{count} share-level', {count: number(shareLevel)}),
      t('{count} missing', {count: number(missing)}),
      t('{count} unresolved', {count: number(unresolved)}),
    ].map(text => element('li', text)));
    renderFacts(storageReasons, reasons.map(([reason, total]) => [t(storageReasonLabels.get(reason)), number(total)]));
  }

  function renderDataCoverage() {
    // Treat local status and sanitized diagnostics as independent captures.
    if (Array.isArray(snapshotStatus?.coverage) && (snapshotStatus.coverage.length || !server?.coverage.length)) {
      const facts = snapshotFacts({origin: snapshotStatus.origin}, snapshotStatus);
      if (snapshotStatus.origin === 'unavailable') facts.capturedAt = undefined;
      renderCoverage(coverage, facts);
      return;
    }
    renderCoverage(coverage, {
      captureState: server?.snapshot.capture_freshness ?? server?.snapshot.freshness,
      coverageState: server?.snapshot.coverage_state ?? 'unknown',
      isDemo: server?.environment.mode === 'demo',
      coverage: server?.coverage.slice(0, 16) ?? [],
      limited: server?.coverage.length > 16,
    });
  }

  function render() {
    renderSummary();
    renderDataCoverage();
    captures.replaceChildren();
    if (server) {
      for (const attempt of server.discovery.attempts.slice(0, 5)) {
        const item = element('li', [attempt.outcome, attempt.age, attempt.duration].map(readable).join(' · '));
        const reasons = attempt.sources.filter(row => row.reason);
        if (reasons.length) {
          const list = element('ul');
          for (const row of reasons) {
            list.append(element('li', [coverageSourceLabel(row.source), coverageReasonLabel(row.reason)].join(' · ')));
          }
          item.append(list);
        }
        captures.append(item);
      }
    }
    if (!captures.children.length) captures.append(element('li', t('No refresh attempts are available.')));
    renderOperations();
    updatePreview();
  }

  function record(operation, outcome, milliseconds, httpStatus) {
    if (!operations.includes(operation) || !operationOutcomes.includes(outcome)) return;
    const event = {operation, outcome, duration: durationBand(milliseconds)};
    if (Number.isSafeInteger(httpStatus) && httpStatus >= 100 && httpStatus <= 599) event.http_status = httpStatus;
    if (recentOperations.length >= maxOperations) recentOperations.shift();
    recentOperations.push(event);
    if (!panel.hidden) renderOperations();
    updatePreview();
  }

  async function load() {
    if (loading) return;
    loading = true;
    needsReload = false;
    reload.disabled = true;
    download.disabled = true;
    delete status.dataset.state;
    status.textContent = t('Loading diagnostics…');
    const started = performance.now();
    const signal = AbortSignal.timeout(10_000);
    try {
      const [support, details] = await Promise.allSettled([request('diagnostics', signal), request('status', signal)]);
      server = support.status === 'fulfilled' ? projectDiagnosticSummary(support.value) : null;
      if (support.status === 'fulfilled' && !server) record('diagnostics', 'invalid_response', performance.now() - started);
      snapshotStatus = details.status === 'fulfilled' && asRecord(details.value) ? details.value : null;
    } finally {
      loading = false;
      loaded = true;
      reload.disabled = false;
      download.disabled = false;
      status.dataset.state = server ? 'ready' : 'unavailable';
      status.textContent = server
        ? t('The support file is ready to preview or download.')
        : t('Server diagnostics are unavailable. You can still download the browser diagnostics.');
      render();
      if (needsReload && !panel.hidden) void load();
    }
  }

  reload.addEventListener('click', load);
  download.addEventListener('click', () => {
    const content = serializedBundle();
    preview.textContent = content;
    downloadBundle(root, content);
  });
  return {
    open() {
      if (needsReload) void load();
      else render();
    },
    inventoryChanged() {
      needsReload = true;
      if (!panel.hidden) void load();
    },
    record,
    setScenario(report) {
      activeScenario = scenarioSummary(report);
      updatePreview();
    },
  };
}
