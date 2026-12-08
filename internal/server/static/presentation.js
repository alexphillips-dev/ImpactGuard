import {backendText} from './backend-text.js';
import {
  buildReportExport, captureStateLabel, coverageReasonLabel, coverageRows, coverageSourceLabel, coverageStateLabel, dateText,
  displayLabel, evidenceText, readinessLabel, reportMarkdown, scopeCoverageState,
} from './explorer.js';
import {locale, number, p, t} from './i18n.js';

export {dateText} from './explorer.js';

const listFormatter = new Intl.ListFormat(locale);

export function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

export function kindLabel(kind) {
  return displayLabel(kind);
}

export function renderCoverage(elements, facts) {
  const recordedAt = dateText(facts.capturedAt);
  elements.freshness.textContent = [captureStateLabel(facts.captureState), coverageStateLabel(facts.coverageState),
    recordedAt ? t('Captured {time}', {time: recordedAt}) : t('Capture time unavailable')].join(' · ');
  const notices = [];
  if (facts.isDemo) notices.push(t('Synthetic example. These results do not describe a live server.'));
  if (facts.captureState === 'stale') notices.push(t('This snapshot is stale. Current dependencies may differ.'));
  if (facts.coverageState === 'partial') notices.push(t('Inventory coverage is incomplete. Some dependencies may be missing.'));
  if (facts.coverageState === 'unknown') notices.push(t('Inventory coverage could not be determined.'));
  elements.coverageStatus.textContent = notices.join(' ');
  elements.coverageStatus.hidden = notices.length === 0;
  elements.coverageList.replaceChildren();
  for (const source of facts.coverage) {
    const state = coverageSourceState(source);
    const item = element('li', undefined, 'coverage-source');
    const heading = element('div', undefined, 'coverage-source-header');
    const label = element('span', displayLabel(state), 'coverage-source-status');
    label.dataset.state = state;
    heading.append(element('strong', coverageSourceLabel(source.source)), label);
    item.append(heading);
    const description = [source.stale === true ? t('retained stale data') : '', coverageReasonLabel(source.reason)].filter(Boolean);
    if (description.length) item.append(element('p', description.join(' · '), 'coverage-source-reason'));
    if (typeof source.detail === 'string' && source.detail) item.append(element('p', backendText(source.detail)));
    const observedAt = dateText(source.last_success_at ?? source.observed_at);
    if (observedAt) item.append(element('small', t('Last observed {time}', {time: observedAt})));
    elements.coverageList.append(item);
  }
  if (facts.limited) elements.coverageList.append(element('li', t('Additional coverage is available in the support file.')));
  if (!facts.coverage.length) elements.coverageList.append(element('li', t('Source coverage is unavailable.')));
}

function coverageSourceState(source) {
  return ['complete', 'partial', 'unavailable', 'demo'].includes(source.status) ? source.status : 'unknown';
}

function coverageItem(source) {
  const state = coverageSourceState(source);
  const reason = coverageReasonLabel(source.reason);
  const context = [displayLabel(state), source.stale === true ? t('retained stale data') : '', reason].filter(Boolean).join(' · ');
  const item = element('li');
  item.append(element('strong', coverageSourceLabel(source.source)), document.createTextNode(` · ${context}`));
  return item;
}

function summaryLine(label, value) {
  const line = element('div');
  line.append(document.createTextNode(`${label} · `), element('strong', Number.isFinite(value) ? number(value) : t('Unavailable')));
  return line;
}

export function renderReport(elements, report, names, legacyIncomplete, focusImpact) {
  const riskLevels = ['low', 'moderate', 'high', 'critical', 'unknown'];
  const impacts = Array.isArray(report.impacts) ? report.impacts : [];
  const scopeState = scopeCoverageState(report);
  const risk = riskLevels.includes(report.risk) && (scopeState || impacts.length || !legacyIncomplete) ? report.risk : 'unknown';
  elements.selectedBadge.hidden = false;
  elements.selectedBadge.textContent = report.selected.name;
  elements.risk.className = `risk risk-${risk}`;
  elements.risk.textContent = risk === 'unknown' || !Number.isFinite(report.risk_score)
    ? t('Risk undetermined')
    : t('{risk} · {score}/{maximum} heuristic', {risk: displayLabel(risk), score: number(report.risk_score), maximum: number(100)});

  const row = element('div', undefined, 'assessment');
  const summary = element('div');
  const total = Number.isInteger(report.observed_count) && Number.isInteger(report.inferred_count)
    ? report.observed_count + report.inferred_count
    : impacts.length;
  summary.append(element('div', number(total), 'impact-number'), element('div', t('Potentially affected components'), 'impact-caption'));
  const split = element('div', undefined, 'impact-split');
  split.append(summaryLine(t('Observed paths'), report.observed_count), summaryLine(t('Inferred paths'), report.inferred_count));
  summary.append(split);
  if (report.assessment?.assumption) summary.append(element('p', backendText(report.assessment.assumption), 'impact-note'));
  if (report.risk_explanation) summary.append(element('p', backendText(report.risk_explanation), 'impact-note'));
  row.append(summary);

  const list = element('ul', undefined, 'impact-list');
  if (!impacts.length) list.append(element('li', scopeState === 'complete'
    ? t('No dependent components were found for this scenario in this snapshot.')
    : t('No dependent components were found in this snapshot. Review source coverage before making a change.'), 'impact-note'));
  for (const impact of impacts) {
    const item = element('li', undefined, 'impact-row');
    const detail = element('div');
    const path = (impact.path ?? []).map(id => names.get(id)?.name ?? id);
    if (impact.path_truncated) path.splice(-1, 0, '…');
    const hops = p('{count} hop', '{count} hops', impact.depth);
    detail.append(element('strong', impact.name), element('p', [kindLabel(impact.kind), hops, path.join(' → ')].join(' · '), 'sub'));
    if (impact.mechanism) detail.append(element('p', kindLabel(impact.mechanism), 'sub'));
    if (impact.assumption) detail.append(element('p', backendText(impact.assumption), 'sub'));
    if (impact.evidence?.length) {
      const evidence = element('details');
      evidence.append(element('summary', t('View evidence')));
      for (const observed of impact.evidence) {
        evidence.append(element('p', evidenceText(observed), 'evidence'));
      }
      if (impact.evidence_truncated) evidence.append(element('p', t('Some evidence is abbreviated.'), 'evidence'));
      detail.append(evidence);
    }
    if (focusImpact) {
      const trace = element('button', t('Trace on map'), 'secondary');
      trace.type = 'button';
      trace.setAttribute('aria-label', t('Trace {name} on map', {name: impact.name}));
      trace.addEventListener('click', () => focusImpact(impact.id));
      detail.append(trace);
    }
    const confidence = impact.classification === 'observed' ? 'observed' : 'inferred';
    item.append(detail, element('span', displayLabel(confidence), `confidence confidence-${confidence}`));
    list.append(item);
  }
  row.append(list);
  elements.resultsContent.replaceChildren();
  if (scopeState) elements.resultsContent.append(scopedCoverage(scopeState, report.coverage_limits));
  elements.resultsContent.append(row);
  if (report.details_limited) elements.resultsContent.append(element('p', t('Some detail is abbreviated. The totals include all discovered impacts.'), 'state-notice'));
  if (report.disclaimer) elements.resultsContent.append(element('p', backendText(report.disclaimer), 'disclaimer'));
  if (report.assessment || report.findings?.length) elements.resultsContent.append(preflightDetails(report, names));
  if (report.recovery) elements.resultsContent.append(recoveryDetails(report.recovery, names));
  if (Array.isArray(report.warnings) && report.warnings.length) elements.resultsContent.append(reportWarnings(report.warnings));
  elements.resultsContent.append(exportDetails(report));
}

function scopedCoverage(state, limits) {
  const section = element('div', undefined, 'state-notice scope-coverage');
  section.append(element('strong', t('Scenario · {coverage}', {coverage: coverageStateLabel(state)})));
  const sources = coverageRows(limits);
  if (sources.length) {
    const list = element('ul');
    for (const source of sources) list.append(coverageItem(source));
    section.append(list);
  } else if (state !== 'complete') {
    section.append(element('p', t('Review the preflight checks and evidence for this scenario.')));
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
  warnings.append(element('summary', t('Limitations and warnings ({count})', {count: number(grouped.size)})));
  for (const [warning, count] of grouped) {
    const localizedWarning = backendText(warning);
    const paragraph = element('p', count > 1
      ? p('{warning} ({count} occurrence)', '{warning} ({count} occurrences)', count, {warning: localizedWarning})
      : localizedWarning);
    if (warning.startsWith('Coverage incomplete: ')) coverage.push(paragraph);
    else warnings.append(paragraph);
  }
  if (coverage.length) {
    const sourceWarnings = element('details');
    sourceWarnings.append(element('summary', t('Source coverage warnings ({count})', {count: number(coverage.length)})), ...coverage);
    warnings.append(sourceWarnings);
  }
  return warnings;
}

function preflightDetails(report, names) {
  const details = element('details');
  const findings = report.findings ?? [];
  details.open = findings.some(finding => finding.severity === 'blocker');
  details.append(element('summary', p('Preflight checks ({count} finding)', 'Preflight checks ({count} findings)', findings.length)));
  if (report.assessment?.manual_checks?.length) {
    const checks = element('ul');
    for (const item of report.assessment.manual_checks) checks.append(element('li', backendText(item)));
    details.append(checks);
  }
  const groups = new Map([
    ['IG-COVERAGE-001', {label: t('Scenario source coverage warnings'), entries: []}],
    ['IG-STORAGE-002', {label: t('Storage path verification warnings'), entries: []}],
  ]);
  for (const finding of findings) {
    const section = element('div', undefined, 'state-notice');
    section.append(element('strong', [kindLabel(finding.kind), displayLabel(finding.severity), displayLabel(finding.check_status)].join(' · ')));
    if (finding.component_ids?.length) {
      section.append(element('p', componentList(finding.component_ids, names)));
    }
    section.append(element('p', backendText(finding.manual_action)));
    if (finding.evidence?.length) {
      const evidence = element('details');
      evidence.append(element('summary', t('View evidence · {rule}', {rule: finding.rule_id})));
      for (const item of finding.evidence) {
        evidence.append(element('p', evidenceText(item), 'evidence'));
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
      group.append(element('summary', t('{label} ({count})', {label, count: number(entries.length)})), ...entries);
      details.append(group);
    }
  }
  return details;
}

function componentList(ids, names) {
  return listFormatter.format(ids.map(id => names.get(id)?.name ?? id));
}

function recoveryDetails(plan, names) {
  const details = element('details');
  details.append(element('summary', t('Recovery checklist')));
  details.append(element('strong', readinessLabel(plan.readiness)));
  if (plan.basis) details.append(element('p', backendText(plan.basis)));
  if (plan.unresolved_order?.length) {
    details.append(element('p', t('Resolve the dependency order manually for {components}.', {
      components: componentList(plan.unresolved_order, names),
    }), 'state-notice'));
  }
  if (plan.external_prerequisites?.length) {
    details.append(element('p', t('Verify these external prerequisites before restoration. {components}.', {
      components: componentList(plan.external_prerequisites, names),
    })));
  }
  if (plan.restore_order?.length) {
    details.append(element('p', t('Suggested order for the resolved prerequisites')));
    const order = element('ol');
    for (const id of plan.restore_order) order.append(element('li', names.get(id)?.name ?? id));
    details.append(order);
  }
  if (plan.checks?.length) {
    const checks = element('ul');
    for (const check of plan.checks) checks.append(element('li', backendText(check)));
    details.append(checks);
  }
  return details;
}

function exportDetails(report) {
  const details = element('details');
  details.append(element('summary', t('Download impact report')));
  const full = element('input');
  full.type = 'checkbox';
  const label = element('label');
  label.append(full, document.createTextNode(` ${t('Include component names, paths, and raw evidence')}`));
  details.append(label, element('p', t('Downloads are anonymized by default.')));
  for (const format of ['json', 'md']) {
    const label = format === 'json' ? t('Download JSON') : t('Download Markdown');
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
