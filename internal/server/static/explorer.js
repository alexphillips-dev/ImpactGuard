export const staleAfterMilliseconds = 15 * 60 * 1000;

const scenarioRequirements = {
  migration: ['pool', 'storage_path', 'vm'],
  path_change: ['pool', 'storage_path'],
  network_change: ['network'],
};

export function scenarioAllowed(kind, scenario) {
  return scenarioRequirements[scenario]?.includes(kind) ?? true;
}

export function filterNodes(nodes, search, kind) {
  const query = search.trim().toLowerCase();
  return nodes.filter(node => (!kind || node.kind === kind)
    && `${node.name} ${node.kind.replaceAll('_', ' ')} ${node.id}`.toLowerCase().includes(query));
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

export function neighborhood(index, selected, limit = 16) {
  if (!index.nodes.has(selected)) return {nodes: [], edges: [], sampled: false};
  const nearby = new Set([selected]);
  let sampled = false;
  let frontier = [selected];
  for (let distance = 0; distance < 2 && frontier.length > 0; distance += 1) {
    const next = [];
    for (const id of frontier) {
      for (const edge of index.connected.get(id)) {
        const other = edge.from === id ? edge.to : edge.from;
        if (nearby.has(other)) continue;
        if (nearby.size >= limit) {
          sampled = true;
          continue;
        }
        nearby.add(other);
        next.push(other);
      }
    }
    frontier = next;
  }
  const edges = [];
  for (const id of nearby) {
    for (const edge of index.connected.get(id)) {
      if (edge.from === id && nearby.has(edge.to)) edges.push(edge);
    }
  }
  return {nodes: [...nearby].map(id => index.nodes.get(id)), edges, sampled};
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
  const fallbackFreshness = Number.isFinite(age) ? age > staleAfterMilliseconds ? 'stale' : 'fresh' : 'unknown';
  const captureState = isDemo ? 'demo' : [captureFreshness, freshness].find(value => freshnessLevels.has(value)) ?? fallbackFreshness;
  const allComplete = coverage.every(source => source.stale !== true && (source.status === 'complete' || (isDemo && source.status === 'demo')));
  const coverageState = coverage.length ? allComplete ? 'complete' : 'partial' : 'unknown';
  return {capturedAt, coverage, captureState, coverageState, isDemo};
}

export function routeURL(pageURL, gateway, route, parameters = {}) {
  const page = new URL(pageURL);
  const url = new URL(gateway || `/api/v1/${route}`, page);
  if (url.origin !== page.origin || !['http:', 'https:'].includes(url.protocol)) throw new Error('Invalid API route');
  if (gateway) url.searchParams.set('route', route);
  for (const [key, value] of Object.entries(parameters)) url.searchParams.set(key, value);
  return url;
}

const resourceKinds = new Set(['container', 'disk', 'filesystem', 'host', 'network', 'pool', 'share', 'storage_path', 'vm', 'service', 'backup']);
const classifications = new Set(['observed', 'inferred', 'unknown']);
const riskLevels = new Set(['low', 'moderate', 'high', 'critical', 'unknown']);
const freshnessLevels = new Set(['fresh', 'stale', 'unknown', 'demo']);
const sourceStates = new Set(['complete', 'partial', 'unavailable', 'demo']);
const coverageSourceLabels = new Map([
  ['docker', 'Docker'], ['libvirt', 'VM definitions'], ['libvirt-dependencies', 'VM dependencies'],
  ['unraid', 'Unraid'], ['unraid-storage', 'Pools and disks'], ['unraid-shares', 'Shares'],
  ['storage-path-resolution', 'Storage paths'], ['other', 'Other sources'], ['unknown', 'Unknown source'],
]);
const reasonLabels = new Map([
  ['mountinfo_open_failed', 'Kernel mount table could not be opened'],
  ['mountinfo_access_denied', 'Access to the kernel mount table was denied'],
  ['mountinfo_read_failed', 'Kernel mount table could not be read'],
  ['mountinfo_too_large', 'Kernel mount table exceeded the capture size limit'],
  ['mountinfo_empty', 'Kernel mount table was empty'],
  ['mountinfo_line_too_long', 'A kernel mount table entry exceeded the capture size limit'],
  ['mountinfo_parse_failed', 'Kernel mount table entries could not be read as mount records'],
  ['mountinfo_partial', 'Some kernel mount table entries could not be used'],
  ['storage_inventory_unavailable', 'Storage inventory unavailable for path verification'],
  ['storage_path_limit', 'Storage path count exceeded the capture limit'],
  ['storage_backing_unresolved', 'Some physical backing could not be verified'],
  ['vm_manager_disabled', 'VM Manager disabled'],
  ['vm_service_unreachable', 'VM service could not be reached'],
  ['vm_discovery_timeout', 'VM discovery timed out'],
  ['vm_discovery_failed', 'VM discovery failed'],
  ['vm_inventory_too_large', 'VM inventory exceeded the capture limit'],
  ['vm_no_domains', 'No VM domains were configured'],
  ['vm_client_unavailable', 'VM discovery client unavailable'],
  ['vm_access_denied', 'Access to the VM service was denied'],
]);
const coverageStateLabels = new Map([
  ['complete', 'Complete coverage'], ['partial', 'Partial coverage'], ['unknown', 'Coverage unknown'],
]);
const captureStateLabels = new Map([
  ['demo', 'Synthetic capture'], ['fresh', 'Fresh capture'], ['stale', 'Stale capture'], ['unknown', 'Capture freshness unknown'],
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

export function coverageReasonLabel(value) {
  return value === 'multiple' ? 'Multiple recorded reasons' : reasonLabels.get(value);
}

export function coverageSourceLabel(value) {
  return coverageSourceLabels.get(value) ?? value;
}

export function coverageStateLabel(value) {
  return coverageStateLabels.get(value) ?? coverageStateLabels.get('unknown');
}

export function captureStateLabel(value) {
  return captureStateLabels.get(value) ?? captureStateLabels.get('unknown');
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
  const text = String(value ?? 'Unavailable').replace(/[\r\n\u2028\u2029]+/g, ' ');
  const markers = text.match(/`+/g) ?? [];
  const delimiter = '`'.repeat(1 + markers.reduce((longest, marker) => Math.max(longest, marker.length), 0));
  return `${delimiter} ${text} ${delimiter}`;
}

export function reportMarkdown(report) {
  const row = (label, value) => `- ${label} · ${markdownValue(value)}`;
  const scopeState = scopeCoverageState(report);
  const sections = [
    '# ImpactGuard change impact',
    '',
    report.redacted ? 'Anonymized export' : 'Detailed export containing local topology',
    '',
    ...(report.redacted ? [row('Capture age', report.capture_age)] : [row('Snapshot ID', report.snapshot_id), row('Collected', report.collected_at)]),
    row('Capture freshness', report.capture_freshness ?? report.freshness),
    row('Component', report.selected?.name),
    row('Scenario', report.scenario),
    row('Mechanism', report.assessment?.mechanism),
    row('Risk assessment', report.risk),
    row('Observed / inferred', `${report.observed_count} / ${report.inferred_count}`),
    ...(scopeState ? [row('Scenario coverage', coverageStateLabel(scopeState))] : []),
    '',
    '## Source coverage',
    ...coverageRows(report.coverage).map(source => row(source.stale ? 'Stale source' : 'Source',
      [source.source, source.status, source.age ?? source.observed_at, coverageReasonLabel(source.reason)].filter(Boolean).join(' · '))),
    '',
    '## Potential impact',
  ];
  for (const item of report.impacts ?? []) {
    sections.push(row('Component', [item.name, item.classification, item.mechanism].filter(Boolean).join(' · ')));
    const path = [...(item.path ?? [])];
    if (item.path_truncated) path.splice(-1, 0, '…');
    if (path.length) sections.push(`  ${row('Path', path.join(' → '))}`);
    for (const evidence of item.evidence ?? []) {
      const detail = [evidence.source, evidence.detail, evidence.age ?? evidence.observed_at].filter(Boolean).join(' · ');
      if (detail) sections.push(`  ${row('Evidence', detail)}`);
    }
  }
  if (report.details_limited) sections.push('', 'Some impact detail is abbreviated. Counts include all discovered impacts.');
  if (report.assessment?.manual_checks?.length || report.findings?.length) sections.push('', '## Preflight');
  for (const check of report.assessment?.manual_checks ?? []) sections.push(row('Manual check', check));
  for (const finding of report.findings ?? []) {
    sections.push(row('Finding', [finding.rule_id, finding.severity, finding.check_status, finding.manual_action].filter(Boolean).join(' · ')));
    for (const item of finding.evidence ?? []) {
      const detail = [item.source, item.detail, item.age ?? item.observed_at].filter(Boolean).join(' · ');
      if (detail) sections.push(`  ${row('Evidence', detail)}`);
    }
  }
  if (report.recovery) {
    sections.push('', '## Recovery checklist', row('Readiness', report.recovery.readiness));
    if (report.recovery.basis) sections.push(row('Basis', report.recovery.basis));
    for (const check of report.recovery.checks ?? []) sections.push(row('Manual check', check));
    for (const [field, label] of [['restore_order', 'Prerequisite order'], ['unresolved_order', 'Order requires review'], ['external_prerequisites', 'External prerequisites']]) {
      if (report.recovery[field]?.length) sections.push(row(label, report.recovery[field].join(' → ')));
    }
  }
  for (const warning of report.warnings ?? []) sections.push(row('Warning', warning));
  return `${sections.join('\n')}\n`;
}
