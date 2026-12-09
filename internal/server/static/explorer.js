import {backendText} from './backend-text.js';
import {date, locale, msg, number, t} from './i18n.js';

export const staleAfterMilliseconds = 15 * 60 * 1000;
const storageSources = new Set(['unraid-storage', 'storage-path-resolution']);

export function isStorageEvidenceSource(source) {
  return storageSources.has(source);
}

const scenarioRequirements = {
  migration: ['pool', 'storage_path', 'vm'],
  path_change: ['pool', 'storage_path'],
  network_change: ['network'],
};

export function scenarioAllowed(kind, scenario) {
  return kind !== 'docker_template' && (scenarioRequirements[scenario]?.includes(kind) ?? true);
}

export function componentName(node) {
  return node?.id === 'service:docker-engine' ? coverageSourceLabel('docker-engine') : node?.name;
}

export function filterNodes(nodes, search, kind, labels) {
  const text = search.trim();
  const query = text.toLowerCase();
  const localizedQuery = text.toLocaleLowerCase(locale);
  return nodes.filter(node => (!kind || node.kind === kind)
    && (`${node.name} ${node.kind.replaceAll('_', ' ')} ${node.id}`.toLowerCase().includes(query)
      || `${componentName(node)} ${displayLabel(node.kind)} ${node.id}`.toLocaleLowerCase(locale).includes(localizedQuery)
      || labels?.get(node.id)?.toLocaleLowerCase(locale).includes(localizedQuery)));
}

export function indexGraph({nodes, edges}) {
  const byID = new Map(nodes.map(node => [node.id, node]));
  const connected = new Map(nodes.map(node => [node.id, []]));
  for (const edge of edges) {
    if (!byID.has(edge.from) || !byID.has(edge.to)) continue;
    connected.get(edge.from).push(edge);
    connected.get(edge.to).push(edge);
  }
  return {nodes: byID, connected};
}

export function snapshotFacts(graph, status, now = Date.now()) {
  const reportedGraphID = graph.snapshot_id ?? graph.snapshot?.id;
  const statusID = status?.snapshot_id ?? status?.snapshot?.id;
  const sameCapture = !reportedGraphID || !statusID || reportedGraphID === statusID;
  const associated = sameCapture ? status : null;
  const snapshot = associated?.snapshot ?? graph.snapshot;
  const capturedAt = graph.collected_at ?? snapshot?.collected_at ?? associated?.collected_at;
  const coverage = coverageRows(Array.isArray(associated?.coverage) ? associated.coverage : graph.coverage);
  const age = now - Date.parse(capturedAt);
  const freshness = associated?.freshness ?? snapshot?.freshness;
  const captureFreshness = associated?.capture_freshness ?? snapshot?.capture_freshness;
  const isDemo = graph.origin === 'synthetic-demo' || associated?.mode === 'demo' || freshness === 'demo';
  // Prefer the server's policy for snapshots it identifies. The fallback applies to older local graphs.
  const fallbackFreshness = Number.isFinite(age) && age >= 0
    ? age >= staleAfterMilliseconds ? 'stale' : 'fresh' : 'unknown';
  const captureState = isDemo ? 'demo' : [captureFreshness, freshness].find(value => freshnessLevels.has(value)) ?? fallbackFreshness;
  // Use the server's relative age when available so browser clock skew
  // doesn't make a confirmed capture prematurely expire. Legacy replies that
  // explicitly report a fresh capture can still age from their receipt time.
  const reportedAge = associated?.age_seconds;
  const effectiveAge = Number.isFinite(reportedAge) && reportedAge >= 0 ? reportedAge * 1000
    : age >= 0 && age < staleAfterMilliseconds ? age : 0;
  const expiresAt = captureState === 'fresh' ? now + Math.max(0, staleAfterMilliseconds - effectiveAge) : Infinity;
  const serverNow = Date.parse(capturedAt) + effectiveAge;
  const sourceExpiries = coverage.map(source => {
    const observedAt = Date.parse(source.observed_at);
    return Number.isFinite(observedAt) && Number.isFinite(serverNow)
      ? now + Math.max(0, staleAfterMilliseconds - (serverNow - observedAt)) : Infinity;
  });
  return {capturedAt, coverage, captureState, coverageState: coverageCompleteness(coverage, isDemo), isDemo, expiresAt, sourceExpiries};
}

function coverageCompleteness(rows, isDemo) {
  if (!rows.length) return 'unknown';
  return rows.every(source => source.stale !== true && (source.status === 'complete' || (isDemo && source.status === 'demo')))
    ? 'complete' : 'partial';
}

export function currentSnapshotFacts(facts, storageChanging = false, now = Date.now()) {
  const captureExpired = now >= facts.expiresAt;
  const captureState = captureExpired ? 'stale' : facts.captureState;
  let nextExpiry = captureExpired ? Infinity : facts.expiresAt;
  const coverage = facts.isDemo ? facts.coverage : facts.coverage.map((source, index) => {
    if (source.stale || !['complete', 'partial'].includes(source.status)) return source;
    const expiry = facts.sourceExpiries[index];
    const stale = captureState === 'stale' || now >= expiry || storageChanging && isStorageEvidenceSource(source.source);
    if (now < expiry) nextExpiry = Math.min(nextExpiry, expiry);
    return stale ? {...source, stale: true} : source;
  });
  const storageEvidenceStale = !facts.isDemo && (storageChanging || captureState !== 'fresh'
    || coverage.some(source => isStorageEvidenceSource(source.source) && (source.stale === true || source.status === 'unavailable')));
  return {...facts, captureState, coverage, storageChanging, storageEvidenceStale, nextExpiry,
    coverageState: coverageCompleteness(coverage, facts.isDemo)};
}

export function snapshotEvidenceChanged(previous, current) {
  return !previous || previous.captureState !== current.captureState || previous.storageChanging !== current.storageChanging
    || previous.coverage.length !== current.coverage.length
    || current.coverage.some((source, index) => source.source !== previous.coverage[index].source
      || source.status !== previous.coverage[index].status || Boolean(source.stale) !== Boolean(previous.coverage[index].stale));
}

export function routeURL(pageURL, gateway, route, parameters = {}) {
  const page = new URL(pageURL);
  const url = new URL(gateway || `/api/v1/${route}`, page);
  if (url.origin !== page.origin || !['http:', 'https:'].includes(url.protocol)) throw new Error(t('Invalid API route'));
  if (gateway) url.searchParams.set('route', route);
  for (const [key, value] of Object.entries(parameters)) url.searchParams.set(key, value);
  return url;
}

const resourceKinds = new Set(['container', 'docker_template', 'disk', 'filesystem', 'host', 'network', 'pool', 'share', 'storage_path', 'vm', 'service', 'backup']);
const classifications = new Set(['observed', 'inferred', 'unknown']);
const riskLevels = new Set(['low', 'moderate', 'high', 'critical', 'unknown']);
const freshnessLevels = new Set(['fresh', 'stale', 'unknown', 'demo']);
const sourceStates = new Set(['complete', 'partial', 'unavailable', 'demo']);
const coverageSourceLabels = new Map([
  ['docker', msg('Docker')], ['docker-dependencies', msg('Docker dependencies')],
  ['docker-engine', msg('Docker engine storage')], ['docker-templates', msg('Saved Docker templates')],
  ['operator-dependencies', msg('Operator dependencies')],
  ['libvirt', msg('VM definitions')], ['libvirt-dependencies', msg('VM dependencies')],
  ['unraid', msg('Unraid')], ['unraid-storage', msg('Pools and disks')], ['unraid-shares', msg('Shares')],
  ['unraid-api', msg('Native Unraid API')], ['storage-topology', msg('Pool and array health')],
  ['storage-path-resolution', msg('Storage paths')], ['other', msg('Other sources')], ['unknown', msg('Unknown source')],
]);
const evidenceSourceLabels = new Map([
  ['docker inspect', msg('docker inspect')], ['libvirt domain XML', msg('libvirt domain XML')],
  ['Unraid Docker template', msg('Unraid Docker template')],
  ['Docker unresolved network reference', msg('Docker unresolved network reference')],
  ['Unraid Docker configuration', msg('Unraid Docker configuration')],
  ['Docker engine mount', msg('Docker engine mount')],
  ['Operator declaration', msg('Operator declaration')],
  ['Caddy route configuration', msg('Caddy route configuration')],
  ['Unraid user share path', msg('Unraid user share path')],
  ['Unraid disks.ini and kernel mount table', msg('Unraid disks.ini and kernel mount table')],
  ['Unraid exclusive share and kernel mount table', msg('Unraid exclusive share and kernel mount table')],
  ['Unraid share entry location and kernel mount table', msg('Unraid share entry location and kernel mount table')],
  ['Native filesystem topology', msg('Native filesystem topology')],
]);
const displayLabels = new Map([
  ['backup', msg('backup')], ['container', msg('container')], ['disk', msg('disk')], ['filesystem', msg('filesystem')],
  ['docker_template', msg('saved Docker template')],
  ['device', msg('device')], ['host', msg('host')], ['network', msg('network')], ['pool', msg('pool')],
  ['service', msg('service')], ['share', msg('share')], ['storage_path', msg('storage path')], ['vm', msg('vm')],
  ['attached_to', msg('attached to')], ['configured_for', msg('configured for')], ['disk_on', msg('disk on')],
  ['hosted_on', msg('hosted on')], ['mounts', msg('mounts')], ['protected_by', msg('protected by')],
  ['pool_member', msg('pool member')],
  ['reads_from', msg('reads from')], ['requires', msg('requires')], ['routes_to', msg('routes to')],
  ['shares_network_namespace', msg('shares network namespace')], ['within_share', msg('within share')],
  ['complete', msg('complete')], ['partial', msg('partial')], ['unavailable', msg('unavailable')], ['demo', msg('demo')],
  ['fresh', msg('fresh')], ['stale', msg('stale')], ['unknown', msg('unknown')],
  ['observed', msg('observed')], ['inferred', msg('inferred')],
  ['low', msg('low')], ['moderate', msg('moderate')], ['high', msg('high')], ['critical', msg('critical')],
  ['info', msg('info')], ['warning', msg('warning')], ['blocker', msg('blocker')],
  ['failure', msg('failure')], ['remove', msg('remove')], ['update', msg('update')], ['migration', msg('migration')],
  ['path_change', msg('path change')], ['network_change', msg('network change')],
  ['availability_loss', msg('availability loss')], ['permanent_removal', msg('permanent removal')],
  ['restart_or_recreation', msg('restart or recreation')], ['migration_cutover', msg('migration cutover')],
  ['storage_path_change', msg('storage path change')], ['network_reachability_change', msg('network reachability change')],
  ['downstream_dependency', msg('downstream dependency')], ['storage_access', msg('storage access')],
  ['vm_disk_access', msg('vm disk access')], ['network_attachment', msg('network attachment')],
  ['shared_network_namespace', msg('shared network namespace')], ['service_endpoint', msg('service endpoint')],
  ['configured_network_assignment', msg('configured network assignment')], ['missing_configured_path', msg('missing configured path')],
  ['unverified_storage_path', msg('unverified storage path')], ['source_coverage', msg('source coverage')],
  ['restore_evidence_required', msg('restore evidence required')], ['findings_abbreviated', msg('findings abbreviated')],
  ['overlapping_host_port', msg('overlapping host port')],
]);
const ageLabels = new Map([
  ['future', msg('Future')], ['under_1m', msg('Under 1 minute')], ['1m_to_15m', msg('1 to 15 minutes')],
  ['15m_to_1h', msg('15 minutes to 1 hour')], ['1h_to_1d', msg('1 hour to 1 day')],
  ['1d_to_7d', msg('1 to 7 days')], ['over_7d', msg('Over 7 days')], ['unknown', msg('Unknown')],
]);
const readinessLabels = new Map([
  ['unknown', msg('Restore readiness unknown')],
  ['backup_present_unverified', msg('Backup present. Restoration is unverified.')],
  ['verified_restore', msg('A matching restore drill was verified')],
]);
const reasonLabels = new Map([
  ['mountinfo_open_failed', msg('Kernel mount table could not be opened')],
  ['mountinfo_access_denied', msg('Access to the kernel mount table was denied')],
  ['mountinfo_read_failed', msg('Kernel mount table could not be read')],
  ['mountinfo_too_large', msg('Kernel mount table exceeded the capture size limit')],
  ['mountinfo_empty', msg('Kernel mount table was empty')],
  ['mountinfo_line_too_long', msg('A kernel mount table entry exceeded the capture size limit')],
  ['mountinfo_parse_failed', msg('ImpactGuard could not interpret the kernel mount records')],
  ['mountinfo_partial', msg('Some kernel mount table entries could not be used')],
  ['storage_inventory_unavailable', msg('Storage inventory unavailable for path verification')],
  ['storage_path_limit', msg('Storage path count exceeded the capture limit')],
  ['storage_backing_unresolved', msg('Some physical backing could not be verified')],
  ['vm_manager_disabled', msg('VM Manager disabled')],
  ['vm_service_unreachable', msg('VM service could not be reached')],
  ['vm_discovery_timeout', msg('VM discovery timed out')],
  ['vm_discovery_failed', msg('VM discovery failed')],
  ['vm_inventory_too_large', msg('VM inventory exceeded the capture limit')],
  ['vm_no_domains', msg('No VM domains were configured')],
  ['vm_client_unavailable', msg('VM discovery client unavailable')],
  ['vm_access_denied', msg('Access to the VM service was denied')],
]);
const coverageStateLabels = new Map([
  ['complete', msg('Complete coverage')], ['partial', msg('Partial coverage')], ['unknown', msg('Coverage unknown')],
]);
const captureStateLabels = new Map([
  ['demo', msg('Synthetic capture')], ['fresh', msg('Fresh capture')], ['stale', msg('Stale capture')], ['unknown', msg('Capture freshness unknown')],
]);
const findingSeverities = new Set(['info', 'warning', 'blocker']);
const recoveryStates = new Set(['unknown', 'backup_present_unverified', 'verified_restore']);
const reportMechanisms = new Set([
  'availability_loss', 'permanent_removal', 'restart_or_recreation', 'migration_cutover', 'storage_path_change',
  'network_reachability_change', 'downstream_dependency', 'storage_access', 'vm_disk_access',
  'network_attachment', 'shared_network_namespace', 'service_endpoint',
]);
const exportScenarios = new Set(['failure', 'remove', 'update', 'migration', 'path_change', 'network_change']);
const ruleIDs = new Set([
  'IG-COVERAGE-001', 'IG-COVERAGE-002', 'IG-STORAGE-001', 'IG-STORAGE-002',
  'IG-NETWORK-001', 'IG-NETWORK-002', 'IG-RECOVERY-001',
]);

function safeValue(set, candidate) {
  return set.has(candidate) ? candidate : 'unknown';
}

export function safeFindingRule(value) {
  return safeValue(ruleIDs, value);
}

export function safeCoverageReason(value) {
  return reasonLabels.has(value) ? value : undefined;
}

export const coverageReasonCodes = Object.freeze([...reasonLabels.keys()]);

export function coverageReasonLabel(value) {
  if (value === 'multiple') return t('Multiple recorded reasons');
  return reasonLabels.has(value) ? t(reasonLabels.get(value)) : undefined;
}

export function coverageSourceLabel(value) {
  return coverageSourceLabels.has(value) ? t(coverageSourceLabels.get(value)) : value;
}

export function coverageStateLabel(value) {
  return t(coverageStateLabels.get(value) ?? coverageStateLabels.get('unknown'));
}

export function captureStateLabel(value) {
  return t(captureStateLabels.get(value) ?? captureStateLabels.get('unknown'));
}

export function displayLabel(value) {
  if (typeof value !== 'string') return value;
  return displayLabels.has(value) ? t(displayLabels.get(value)) : value.replaceAll('_', ' ');
}

export function evidenceSourceLabel(value) {
  return evidenceSourceLabels.has(value) ? t(evidenceSourceLabels.get(value)) : coverageSourceLabel(value);
}

export function readinessLabel(value) {
  return t(readinessLabels.get(value) ?? readinessLabels.get('unknown'));
}

export function dateText(value, timeStyle = 'short') {
  return date(value, {dateStyle: 'medium', timeStyle});
}

export function evidenceText(item) {
  const when = item.age ? ageLabel(item.age) : dateText(item.observed_at);
  return [evidenceSourceLabel(item.source), backendText(item.detail), when].filter(Boolean).join(' · ');
}

function ageLabel(value) {
  return ageLabels.has(value) ? t(ageLabels.get(value)) : value;
}

export function coverageRows(value) {
  return Array.isArray(value) ? value.filter(row => row && typeof row.source === 'string' && row.source.trim()) : [];
}

export function scopeCoverageState(report) {
  return coverageStateLabels.has(report.coverage_state) ? report.coverage_state : undefined;
}

function exportAge(value, now) {
  if (typeof value !== 'string') return 'unknown';
  const elapsed = now - Date.parse(value);
  if (!Number.isFinite(elapsed)) return 'unknown';
  if (elapsed < 0) return 'future';
  if (elapsed < 60_000) return 'under_1m';
  if (elapsed < 900_000) return '1m_to_15m';
  if (elapsed < 3_600_000) return '15m_to_1h';
  if (elapsed < 86_400_000) return '1h_to_1d';
  if (elapsed < 604_800_000) return '1d_to_7d';
  return 'over_7d';
}

function normalizedCount(value) {
  return Number.isSafeInteger(value) && value >= 0 ? value : 0;
}

// Only the fields approved here enter the anonymized export. This excludes raw
// names, IDs, attributes, evidence text, paths, addresses, and source labels.
export function buildReportExport(report, includeDetails = false) {
  if (includeDetails) return {...report, redacted: false};

  const now = Date.now();
  const identities = new Map();
  const anonymousComponent = id => {
    if (!identities.has(id)) identities.set(id, `Resource ${identities.size + 1}`);
    return identities.get(id);
  };
  const evidenceAges = evidence => (evidence ?? []).map(item => ({age: exportAge(item.observed_at, now)}));
  const scopeState = scopeCoverageState(report);
  const exportReport = {
    redacted: true,
    capture_age: exportAge(report.collected_at, now),
    freshness: safeValue(freshnessLevels, report.freshness),
    ...(freshnessLevels.has(report.capture_freshness) ? {capture_freshness: report.capture_freshness} : {}),
    selected: {name: anonymousComponent(report.selected.id), kind: safeValue(resourceKinds, report.selected.kind)},
    scenario: safeValue(exportScenarios, report.scenario),
    assessment: {mechanism: safeValue(reportMechanisms, report.assessment?.mechanism)},
    risk: safeValue(riskLevels, report.risk),
    risk_score: Math.min(100, normalizedCount(report.risk_score)),
    observed_count: normalizedCount(report.observed_count),
    inferred_count: normalizedCount(report.inferred_count),
    details_limited: Boolean(report.details_limited),
    ...(scopeState ? {coverage_state: scopeState} : {}),
    coverage: coverageRows(report.coverage).map((source, index) => ({
      source: `Source ${index + 1}`, status: safeValue(sourceStates, source.status),
      stale: Boolean(source.stale), age: exportAge(source.observed_at, now),
      ...(safeCoverageReason(source.reason) ? {reason: source.reason} : {}),
    })),
    impacts: (report.impacts ?? []).map(item => ({
      name: anonymousComponent(item.id), kind: safeValue(resourceKinds, item.kind),
      classification: safeValue(classifications, item.classification),
      mechanism: safeValue(reportMechanisms, item.mechanism),
      path: (item.path ?? []).map(anonymousComponent), depth: normalizedCount(item.depth),
      path_truncated: Boolean(item.path_truncated), evidence_truncated: Boolean(item.evidence_truncated),
      evidence: evidenceAges(item.evidence),
    })),
    findings: (report.findings ?? []).map(finding => ({
      rule_id: safeFindingRule(finding.rule_id), severity: safeValue(findingSeverities, finding.severity),
      check_status: safeValue(classifications, finding.check_status),
      component_ids: (finding.component_ids ?? []).map(anonymousComponent), evidence: evidenceAges(finding.evidence),
      auto_fix_available: false,
    })),
  };
  if (report.recovery) {
    exportReport.recovery = {
      readiness: safeValue(recoveryStates, report.recovery.readiness),
      restore_order: (report.recovery.restore_order ?? []).map(anonymousComponent),
      unresolved_order: (report.recovery.unresolved_order ?? []).map(anonymousComponent),
      external_prerequisites: (report.recovery.external_prerequisites ?? []).map(anonymousComponent),
    };
  }
  return exportReport;
}

function markdownValue(value) {
  const text = String(value ?? t('Unavailable')).replace(/[\r\n\u2028\u2029]+/g, ' ');
  const markers = text.match(/`+/g) ?? [];
  const delimiter = '`'.repeat(1 + markers.reduce((longest, marker) => Math.max(longest, marker.length), 0));
  return `${delimiter} ${text} ${delimiter}`;
}

export function reportMarkdown(report) {
  const row = (label, value) => `- ${label} · ${markdownValue(value)}`;
  const resourceName = value => {
    const match = report.redacted && /^Resource (\d+)$/.exec(value);
    return match ? t('Resource {id}', {id: number(Number(match[1]))}) : value;
  };
  const sourceName = value => {
    const match = report.redacted && /^Source (\d+)$/.exec(value);
    return match ? t('Source {id}', {id: number(Number(match[1]))}) : coverageSourceLabel(value);
  };
  const formattedCount = value => Number.isFinite(value) ? number(value) : t('Unavailable');
  const scopeState = scopeCoverageState(report);
  const sections = [
    `# ${t('ImpactGuard change impact')}`,
    '',
    report.redacted ? t('Anonymized export') : t('Detailed export containing local topology'),
    '',
    ...(report.redacted ? [row(t('Capture age'), ageLabel(report.capture_age))] : [
      row(t('Snapshot ID'), report.snapshot_id), row(t('Collected'), dateText(report.collected_at, 'medium') || report.collected_at),
    ]),
    row(t('Capture freshness'), displayLabel(report.capture_freshness ?? report.freshness)),
    row(t('Component'), resourceName(report.selected?.name)),
    row(t('Scenario'), displayLabel(report.scenario)),
    row(t('Mechanism'), displayLabel(report.assessment?.mechanism)),
    row(t('Risk assessment'), displayLabel(report.risk)),
    row(t('Observed / inferred'), `${formattedCount(report.observed_count)} / ${formattedCount(report.inferred_count)}`),
    ...(scopeState ? [row(t('Scenario coverage'), coverageStateLabel(scopeState))] : []),
    '',
    `## ${t('Source coverage')}`,
    ...coverageRows(report.coverage).map(source => row(source.stale ? t('Stale source') : t('Source'),
      [sourceName(source.source), displayLabel(source.status), source.age ? ageLabel(source.age) : dateText(source.observed_at),
        coverageReasonLabel(source.reason)].filter(Boolean).join(' · '))),
    '',
    `## ${t('Potential impact')}`,
  ];
  for (const item of report.impacts ?? []) {
    sections.push(row(t('Component'), [resourceName(item.name), displayLabel(item.classification), displayLabel(item.mechanism)].filter(Boolean).join(' · ')));
    const path = (item.path ?? []).map(resourceName);
    if (item.path_truncated) path.splice(-1, 0, '…');
    if (path.length) sections.push(`  ${row(t('Path'), path.join(' → '))}`);
    for (const evidence of item.evidence ?? []) {
      const detail = evidenceText(evidence);
      if (detail) sections.push(`  ${row(t('Evidence'), detail)}`);
    }
  }
  if (report.details_limited) sections.push('', t('Some impact detail is abbreviated. Counts include all discovered impacts.'));
  if (report.assessment?.manual_checks?.length || report.findings?.length) sections.push('', `## ${t('Preflight')}`);
  for (const check of report.assessment?.manual_checks ?? []) sections.push(row(t('Manual check'), backendText(check)));
  for (const finding of report.findings ?? []) {
    sections.push(row(t('Finding'), [finding.rule_id, displayLabel(finding.severity), displayLabel(finding.check_status),
      backendText(finding.manual_action)].filter(Boolean).join(' · ')));
    for (const item of finding.evidence ?? []) {
      const detail = evidenceText(item);
      if (detail) sections.push(`  ${row(t('Evidence'), detail)}`);
    }
  }
  if (report.recovery) {
    sections.push('', `## ${t('Recovery checklist')}`, row(t('Readiness'), readinessLabel(report.recovery.readiness)));
    if (report.recovery.basis) sections.push(row(t('Basis'), backendText(report.recovery.basis)));
    for (const check of report.recovery.checks ?? []) sections.push(row(t('Manual check'), backendText(check)));
    for (const [field, label] of [
      ['restore_order', t('Prerequisite order')], ['unresolved_order', t('Order requires review')], ['external_prerequisites', t('External prerequisites')],
    ]) {
      if (report.recovery[field]?.length) sections.push(row(label, report.recovery[field].map(resourceName).join(' → ')));
    }
  }
  for (const warning of report.warnings ?? []) sections.push(row(t('Warning'), backendText(warning)));
  return `${sections.join('\n')}\n`;
}
