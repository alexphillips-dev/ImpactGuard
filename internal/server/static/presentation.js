import {
  buildReportExport, captureStateLabel, coverageReasonLabel, coverageRows, coverageSourceLabel, coverageStateLabel,
  reportMarkdown, scopeCoverageState,
} from './explorer.js';

const svgNamespace = 'http://www.w3.org/2000/svg';
const kindColors = new Map([
  ['pool', '#6fd5c6'], ['container', '#7298ed'], ['network', '#d3a66d'], ['vm', '#bd8ee7'],
  ['service', '#e8af8c'], ['storage_path', '#66c2b9'], ['backup', '#9699b5'],
]);

export function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

export function kindLabel(kind) {
  return kind.replaceAll('_', ' ');
}

function svgNode(parent, tag, attributes) {
  const node = document.createElementNS(svgNamespace, tag);
  for (const [key, value] of Object.entries(attributes)) node.setAttribute(key, String(value));
  parent.append(node);
  return node;
}

function dateText(value) {
  const timestamp = Date.parse(value);
  return Number.isFinite(timestamp)
    ? new Intl.DateTimeFormat(undefined, {dateStyle: 'medium', timeStyle: 'short'}).format(timestamp)
    : '';
}

export function renderCoverage(elements, facts) {
  const recordedAt = dateText(facts.capturedAt);
  elements.freshness.textContent = [captureStateLabel(facts.captureState), coverageStateLabel(facts.coverageState),
    recordedAt ? `Captured ${recordedAt}` : 'Capture time unavailable'].join(' · ');
  const notices = [];
  if (facts.isDemo) notices.push('Synthetic example. These results do not describe a live server.');
  if (facts.captureState === 'stale') notices.push('This snapshot is stale. Current dependencies may differ.');
  if (facts.coverageState === 'partial') notices.push('Inventory coverage is incomplete. Some dependencies may be missing.');
  if (facts.coverageState === 'unknown') notices.push('Inventory coverage could not be determined.');
  elements.coverageStatus.textContent = notices.join(' ');
  elements.coverageStatus.hidden = notices.length === 0;
  elements.coverageList.replaceChildren();
  for (const source of facts.coverage) {
    const item = coverageItem(source);
    if (source.detail) item.append(element('p', source.detail));
    const observedAt = dateText(source.last_success_at ?? source.observed_at);
    if (observedAt) item.append(element('small', `Last observed ${observedAt}`));
    elements.coverageList.append(item);
  }
  if (!facts.coverage.length) elements.coverageList.append(element('li', 'Source coverage is unavailable.'));
}

function coverageItem(source) {
  const state = ['complete', 'partial', 'unavailable', 'demo'].includes(source.status) ? source.status : 'unknown';
  const reason = coverageReasonLabel(source.reason);
  const context = [state, source.stale === true ? 'retained stale data' : '', reason].filter(Boolean).join(' · ');
  const item = element('li');
  item.append(element('strong', coverageSourceLabel(source.source)), document.createTextNode(` · ${context}`));
  return item;
}

function createPositions(nodes) {
  const center = {x: 400, y: 197, radius: 25};
  const positions = new Map([[nodes[0].id, center]]);
  const count = nodes.length - 1;
  for (const [index, node] of nodes.slice(1).entries()) {
    const angle = -Math.PI / 2 + (2 * Math.PI * index / count);
    const ring = count > 10 && index % 2 !== 0 ? 0.68 : 1;
    positions.set(node.id, {x: center.x + Math.cos(angle) * 290 * ring, y: center.y + Math.sin(angle) * 140 * ring, radius: 17});
  }
  return positions;
}

function renderArrow(parent, from, to, confidence) {
  const distance = Math.hypot(to.x - from.x, to.y - from.y);
  if (!distance) return;
  const dx = (to.x - from.x) / distance;
  const dy = (to.y - from.y) / distance;
  const state = confidence === 'observed' ? 'observed' : 'inferred';
  svgNode(parent, 'line', {
    x1: from.x + from.radius * dx,
    y1: from.y + from.radius * dy,
    x2: to.x - (to.radius + 6) * dx,
    y2: to.y - (to.radius + 6) * dy,
    class: `link-${state}`,
    'marker-end': `url(#ig-${state}-arrow)`,
    'aria-hidden': 'true',
  });
}

export function renderNeighborhood(elements, nearby, selected, choose, restoreFocus) {
  elements.plot.replaceChildren();
  elements.graphComponents.replaceChildren();
  elements.graphRelations.replaceChildren();
  const hasNodes = nearby.nodes.length > 0;
  elements.graphEmpty.hidden = hasNodes;
  elements.network.toggleAttribute('hidden', !hasNodes);
  elements.graphAlternative.hidden = !hasNodes;
  elements.graphScope.textContent = nearby.sampled
    ? `Showing a sample of ${nearby.nodes.length} connected components`
    : 'Selected component and dependencies up to two links away';
  if (!hasNodes) return;
  const positions = createPositions(nearby.nodes);
  const names = new Map(nearby.nodes.map(node => [node.id, node.name]));
  for (const edge of nearby.edges) {
    renderArrow(elements.plot, positions.get(edge.from), positions.get(edge.to), edge.confidence);
    elements.graphRelations.append(element('li', `${names.get(edge.from)} → ${names.get(edge.to)} · ${kindLabel(edge.relation)} · ${edge.confidence}`));
  }
  if (!nearby.edges.length) elements.graphRelations.append(element('li', 'No links in this neighborhood.'));
  for (const node of nearby.nodes) {
    const position = positions.get(node.id);
    const isSelected = node.id === selected;
    const color = kindColors.get(node.kind) ?? '#8194ad';
    const name = `${node.name} · ${kindLabel(node.kind)}`;
    const control = svgNode(elements.plot, 'g', {class: 'node-group', tabindex: 0, role: 'button', 'aria-label': name, 'aria-pressed': isSelected});
    svgNode(control, 'circle', {cx: position.x, cy: position.y, r: position.radius, fill: '#101d2c', stroke: color, class: 'node-dot'});
    svgNode(control, 'circle', {cx: position.x, cy: position.y, r: isSelected ? 10 : 6, fill: color});
    const label = node.name.length > 18 ? `${node.name.slice(0, 17)}…` : node.name;
    svgNode(control, 'text', {x: position.x, y: position.y + position.radius + 15, 'text-anchor': 'middle', class: 'node-label', 'aria-hidden': 'true'}).textContent = label;
    control.addEventListener('click', () => choose(node.id, 'diagram'));
    control.addEventListener('keydown', event => {
      if (event.key !== 'Enter' && event.key !== ' ') return;
      event.preventDefault();
      choose(node.id, 'diagram');
    });

    const item = element('li');
    const button = element('button', name, 'component-button');
    button.type = 'button';
    button.setAttribute('aria-pressed', String(isSelected));
    button.addEventListener('click', () => choose(node.id, 'list'));
    item.append(button);
    elements.graphComponents.append(item);
    if (isSelected && restoreFocus === 'diagram') control.focus();
    if (isSelected && restoreFocus === 'list') button.focus();
  }
}

function summaryLine(label, value) {
  const line = element('div');
  line.append(document.createTextNode(`${label} · `), element('strong', String(value)));
  return line;
}

export function renderReport(elements, report, names, legacyIncomplete) {
  const riskLevels = ['low', 'moderate', 'high', 'critical', 'unknown'];
  const impacts = Array.isArray(report.impacts) ? report.impacts : [];
  const scopeState = scopeCoverageState(report);
  const risk = riskLevels.includes(report.risk) && (scopeState || impacts.length || !legacyIncomplete) ? report.risk : 'unknown';
  elements.selectedBadge.hidden = false;
  elements.selectedBadge.textContent = report.selected.name;
  elements.risk.className = `risk risk-${risk}`;
  elements.risk.textContent = risk === 'unknown' || !Number.isFinite(report.risk_score)
    ? 'Risk undetermined'
    : `${risk} · ${report.risk_score}/100 heuristic`;

  const row = element('div', undefined, 'assessment');
  const summary = element('div');
  const total = Number.isInteger(report.observed_count) && Number.isInteger(report.inferred_count)
    ? report.observed_count + report.inferred_count
    : impacts.length;
  summary.append(element('div', String(total), 'impact-number'), element('div', 'Potentially affected components', 'impact-caption'));
  const split = element('div', undefined, 'impact-split');
  split.append(summaryLine('Observed paths', report.observed_count), summaryLine('Inferred paths', report.inferred_count));
  summary.append(split);
  if (report.assessment?.assumption) summary.append(element('p', report.assessment.assumption, 'impact-note'));
  if (report.risk_explanation) summary.append(element('p', report.risk_explanation, 'impact-note'));
  row.append(summary);

  const list = element('ul', undefined, 'impact-list');
  if (!impacts.length) list.append(element('li', scopeState === 'complete'
    ? 'No dependent components were found for this scenario in this snapshot.'
    : 'No dependent components were found in this snapshot. Review source coverage before making a change.', 'impact-note'));
  for (const impact of impacts) {
    const item = element('li', undefined, 'impact-row');
    const detail = element('div');
    const path = (impact.path ?? []).map(id => names.get(id)?.name ?? id);
    if (impact.path_truncated) path.splice(-1, 0, '…');
    detail.append(element('strong', impact.name), element('p', `${kindLabel(impact.kind)} · ${impact.depth} hop(s) · ${path.join(' → ')}`, 'sub'));
    if (impact.mechanism) detail.append(element('p', kindLabel(impact.mechanism), 'sub'));
    if (impact.assumption) detail.append(element('p', impact.assumption, 'sub'));
    if (impact.evidence?.length) {
      const evidence = element('details');
      evidence.append(element('summary', 'View evidence'));
      for (const observed of impact.evidence) {
        const at = dateText(observed.observed_at);
        evidence.append(element('p', [observed.source, observed.detail, at].filter(Boolean).join(' · '), 'evidence'));
      }
      if (impact.evidence_truncated) evidence.append(element('p', 'Some evidence is abbreviated.', 'evidence'));
      detail.append(evidence);
    }
    const confidence = impact.classification === 'observed' ? 'observed' : 'inferred';
    item.append(detail, element('span', confidence, `confidence confidence-${confidence}`));
    list.append(item);
  }
  row.append(list);
  elements.resultsContent.replaceChildren();
  if (scopeState) elements.resultsContent.append(scopedCoverage(scopeState, report.coverage_limits));
  elements.resultsContent.append(row);
  if (report.details_limited) elements.resultsContent.append(element('p', 'Some detail is abbreviated. The totals include all discovered impacts.', 'state-notice'));
  if (report.disclaimer) elements.resultsContent.append(element('p', report.disclaimer, 'disclaimer'));
  if (report.assessment || report.findings?.length) elements.resultsContent.append(preflightDetails(report, names));
  if (report.recovery) elements.resultsContent.append(recoveryDetails(report.recovery, names));
  if (Array.isArray(report.warnings) && report.warnings.length) elements.resultsContent.append(reportWarnings(report.warnings));
  elements.resultsContent.append(exportDetails(report));
}

function scopedCoverage(state, limits) {
  const section = element('div', undefined, 'state-notice scope-coverage');
  section.append(element('strong', `Scenario · ${coverageStateLabel(state)}`));
  const sources = coverageRows(limits);
  if (sources.length) {
    const list = element('ul');
    for (const source of sources) list.append(coverageItem(source));
    section.append(list);
  } else if (state !== 'complete') {
    section.append(element('p', 'Review the preflight checks and evidence for this scenario.'));
  }
  return section;
}

function reportWarnings(entries) {
  const grouped = new Map();
  const coverage = [];
  for (const warning of entries) {
    if (typeof warning !== 'string') continue;
    grouped.set(warning, (grouped.get(warning) ?? 0) + 1);
  }
  const warnings = element('details');
  warnings.append(element('summary', `Limitations and warnings (${grouped.size})`));
  for (const [warning, count] of grouped) {
    const paragraph = element('p', count > 1 ? `${warning} (${count} occurrences)` : warning);
    if (warning.startsWith('Coverage incomplete: ')) coverage.push(paragraph);
    else warnings.append(paragraph);
  }
  if (coverage.length) {
    const sourceWarnings = element('details');
    sourceWarnings.append(element('summary', `Source coverage warnings (${coverage.length})`), ...coverage);
    warnings.append(sourceWarnings);
  }
  return warnings;
}

function preflightDetails(report, names) {
  const details = element('details');
  const findings = report.findings ?? [];
  details.open = findings.some(finding => finding.severity === 'blocker');
  details.append(element('summary', `Preflight checks (${findings.length} findings)`));
  if (report.assessment?.manual_checks?.length) {
    const checks = element('ul');
    for (const item of report.assessment.manual_checks) checks.append(element('li', item));
    details.append(checks);
  }
  const groups = new Map([
    ['IG-COVERAGE-001', {label: 'Scenario source coverage warnings', entries: []}],
    ['IG-STORAGE-002', {label: 'Storage path verification warnings', entries: []}],
  ]);
  for (const finding of findings) {
    const section = element('div', undefined, 'state-notice');
    section.append(element('strong', `${kindLabel(finding.kind)} · ${finding.severity} · ${finding.check_status}`));
    if (finding.component_ids?.length) {
      section.append(element('p', finding.component_ids.map(id => names.get(id)?.name ?? id).join(', ')));
    }
    section.append(element('p', finding.manual_action));
    if (finding.evidence?.length) {
      const evidence = element('details');
      evidence.append(element('summary', `View evidence · ${finding.rule_id}`));
      for (const item of finding.evidence) {
        evidence.append(element('p', [item.source, item.detail, dateText(item.observed_at)].filter(Boolean).join(' · '), 'evidence'));
      }
      section.append(evidence);
    }
    const group = groups.get(finding.rule_id);
    if (group) group.entries.push(section);
    else details.append(section);
  }
  for (const {label, entries} of groups.values()) {
    if (entries.length === 1) details.append(entries[0]);
    if (entries.length > 1) {
      const group = element('details');
      group.append(element('summary', `${label} (${entries.length})`), ...entries);
      details.append(group);
    }
  }
  return details;
}

function recoveryDetails(plan, names) {
  const labels = new Map([
    ['unknown', 'Restore readiness unknown'],
    ['backup_present_unverified', 'Backup present. Restoration is unverified.'],
    ['verified_restore', 'A matching restore drill was verified'],
  ]);
  const details = element('details');
  details.append(element('summary', 'Recovery checklist'));
  details.append(element('strong', labels.get(plan.readiness) ?? labels.get('unknown')));
  if (plan.basis) details.append(element('p', plan.basis));
  if (plan.unresolved_order?.length) {
    const unresolved = plan.unresolved_order.map(id => names.get(id)?.name ?? id);
    details.append(element('p', `Resolve the dependency order manually for ${unresolved.join(', ')}.`, 'state-notice'));
  }
  if (plan.external_prerequisites?.length) {
    const prerequisites = plan.external_prerequisites.map(id => names.get(id)?.name ?? id);
    details.append(element('p', `Verify these external prerequisites before restoration. ${prerequisites.join(', ')}.`));
  }
  if (plan.restore_order?.length) {
    details.append(element('p', 'Suggested order for the resolved prerequisites'));
    const order = element('ol');
    for (const id of plan.restore_order) order.append(element('li', names.get(id)?.name ?? id));
    details.append(order);
  }
  if (plan.checks?.length) {
    const checks = element('ul');
    for (const check of plan.checks) checks.append(element('li', check));
    details.append(checks);
  }
  return details;
}

function exportDetails(report) {
  const details = element('details');
  details.append(element('summary', 'Download impact report'));
  const full = element('input');
  full.type = 'checkbox';
  const label = element('label');
  label.append(full, document.createTextNode(' Include component names, paths, and raw evidence'));
  details.append(label, element('p', 'Downloads are anonymized by default.'));
  for (const format of ['json', 'md']) {
    const label = format === 'json' ? 'Download JSON' : 'Download Markdown';
    const button = element('button', label, 'secondary');
    button.type = 'button';
    button.addEventListener('click', () => downloadReport(report, full.checked, format));
    details.append(button, document.createTextNode(' '));
  }
  return details;
}

function downloadReport(report, includeDetails, format) {
  const data = buildReportExport(report, includeDetails);
  const content = format === 'json' ? JSON.stringify(data, null, 2) + '\n' : reportMarkdown(data);
  const url = URL.createObjectURL(new Blob([content], {type: format === 'json' ? 'application/json' : 'text/markdown'}));
  const link = element('a');
  link.href = url;
  link.download = `impactguard-report.${format}`;
  // Keep the URL valid until the browser has accepted the download.
  document.getElementById('impactguard-app').append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
