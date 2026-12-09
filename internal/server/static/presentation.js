import {backendText} from './backend-text.js';
import {
  buildReportExport, captureStateLabel, componentName, coverageReasonLabel, coverageRows, coverageSourceLabel, coverageStateLabel, dateText,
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
  const sources = facts.coverage.map(source => ({source, state: inventorySourceState(source)}));
  const enabled = sources.filter(({state}) => state !== 'disabled');
  const vmDisabled = enabled.length !== sources.length;
  const enabledComplete = vmDisabled && !facts.limited && facts.coverageState === 'partial' && enabled.length > 0
    && enabled.every(({source, state}) => source.stale !== true && (state === 'complete' || (facts.isDemo && state === 'demo')));
  const vmDetail = vmDisabled ? t('VM Manager is disabled. Stored VM definitions could not be checked.') : '';
  const recordedAt = dateText(facts.capturedAt);
  const coverageLabel = enabledComplete ? t('Complete coverage for enabled sources') : coverageStateLabel(facts.coverageState);
  elements.freshness.textContent = [captureStateLabel(facts.captureState), coverageLabel,
    recordedAt ? t('Captured {time}', {time: recordedAt}) : t('Capture time unavailable')].join(' · ');
  const notices = [];
  if (facts.isDemo) notices.push(t('Synthetic example. These results do not describe a live server.'));
  if (facts.captureState === 'stale') notices.push(t('This snapshot is stale. Current dependencies may differ.'));
  if (facts.coverageState === 'partial' && !enabledComplete) notices.push(t('Inventory coverage is incomplete. Some dependencies may be missing.'));
  if (facts.coverageState === 'unknown') notices.push(t('Inventory coverage could not be determined.'));
  if (vmDisabled) notices.push(vmDetail);
  elements.coverageStatus.textContent = notices.join(' ');
  elements.coverageStatus.hidden = notices.length === 0;
  elements.coverageList.replaceChildren();
  for (const {source, state} of sources) {
    const item = element('li', undefined, 'coverage-source');
    const heading = element('div', undefined, 'coverage-source-header');
    const label = element('span', state === 'disabled' ? t('Disabled') : displayLabel(state), 'coverage-source-status');
    label.dataset.state = state;
    heading.append(element('strong', coverageSourceLabel(source.source)), label);
    item.append(heading);
    const description = [source.stale === true ? t('retained stale data') : '', state !== 'disabled' && coverageReasonLabel(source.reason)].filter(Boolean);
    if (description.length) item.append(element('p', description.join(' · '), 'coverage-source-reason'));
    if (state === 'disabled') item.append(element('p', vmDetail));
    else if (typeof source.detail === 'string' && source.detail) item.append(element('p', backendText(source.detail)));
    const observedAt = dateText(source.last_success_at ?? source.observed_at);
    if (observedAt) item.append(element('small', t('Last observed {time}', {time: observedAt})));
    elements.coverageList.append(item);
  }
  if (facts.limited) elements.coverageList.append(element('li', t('Additional coverage is available in the support file.')));
  if (!facts.coverage.length) elements.coverageList.append(element('li', t('Source coverage is unavailable.')));
}

function inventorySourceState(source) {
  return source.source === 'libvirt' && source.reason === 'vm_manager_disabled' && !source.reason_counts?.not_reported
    && (source.status === 'unavailable' || (source.status === 'partial' && source.stale === true)) ? 'disabled' : coverageSourceState(source);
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

function impactMetric(label, value) {
  const metric = element('div', undefined, 'metric');
  metric.append(element('dt', label), element('dd', Number.isFinite(value) ? number(value) : t('Unavailable')));
  return metric;
}

function impactSection(id, title) {
  const section = element('section', undefined, 'impact-section');
  const heading = element('h3', title);
  heading.id = id;
  section.setAttribute('aria-labelledby', id);
  section.append(heading);
  return section;
}

function reportEvidence(entries, abbreviated = false) {
  const evidence = element('div', undefined, 'impact-evidence');
  const list = element('ul');
  for (const item of entries) list.append(element('li', evidenceText(item)));
  evidence.append(element('strong', t('Evidence')), list);
  if (abbreviated) evidence.append(element('p', t('Some evidence is abbreviated.')));
  return evidence;
}

export function renderReport(elements, report, names, legacyIncomplete, focusImpact, isHidden) {
  const riskLevels = ['low', 'moderate', 'high', 'critical', 'unknown'];
  const impacts = Array.isArray(report.impacts) ? report.impacts : [];
  const scopeState = scopeCoverageState(report);
  const risk = riskLevels.includes(report.risk) && (scopeState || impacts.length || !legacyIncomplete) ? report.risk : 'unknown';
  elements.selectedBadge.hidden = false;
  elements.selectedBadge.textContent = componentName(report.selected);
  elements.risk.className = `risk risk-${risk}`;
  elements.risk.textContent = risk === 'unknown' || !Number.isFinite(report.risk_score)
    ? t('Risk undetermined')
    : t('{risk} · {score}/{maximum} heuristic', {risk: displayLabel(risk), score: number(report.risk_score), maximum: number(100)});

  const content = document.createDocumentFragment();
  if (scopeState) content.append(scopedCoverage(scopeState, report.coverage_limits));

  const metrics = element('dl', undefined, 'impact-metrics');
  const total = Number.isInteger(report.observed_count) && Number.isInteger(report.inferred_count)
    ? report.observed_count + report.inferred_count
    : impacts.length;
  metrics.append(
    impactMetric(t('Potentially affected components'), total),
    impactMetric(t('Observed paths'), report.observed_count),
    impactMetric(t('Inferred paths'), report.inferred_count),
  );
  content.append(metrics);
  if (report.assessment?.assumption || report.risk_explanation) {
    const context = element('div', undefined, 'impact-context');
    if (report.assessment?.assumption) context.append(element('p', backendText(report.assessment.assumption)));
    if (report.risk_explanation) context.append(element('p', backendText(report.risk_explanation)));
    content.append(context);
  }
  content.append(exportSection(report));
  if (report.details_limited) content.append(element('p', t('Some detail is abbreviated. The totals include all discovered impacts.'), 'state-notice'));

  const affected = impactSection('impact-affected-heading', t('Affected components'));
  const filterStatus = element('p', undefined, 'results-status');
  filterStatus.setAttribute('role', 'status');
  const list = element('ul', undefined, 'impact-list');
  list.setAttribute('role', 'list');
  const rows = impacts.map(impact => {
    const item = element('li', undefined, 'impact-row');
    const header = element('div', undefined, 'impact-row-header');
    const title = element('div');
    const name = element('strong', componentName(impact));
    name.dir = 'auto';
    const hops = p('{count} hop', '{count} hops', impact.depth);
    title.append(name, element('p', [kindLabel(impact.kind), hops].join(' · '), 'sub'));
    const actions = element('div', undefined, 'impact-actions');
    const confidence = impact.classification === 'observed' ? 'observed' : 'inferred';
    actions.append(element('span', displayLabel(confidence), `confidence confidence-${confidence}`));
    header.append(title, actions);
    item.append(header);
    const path = (impact.path ?? []).map(id => componentName(names.get(id)) ?? id);
    if (impact.path_truncated) path.splice(-1, 0, '…');
    if (path.length) {
      const pathText = element('p', path.join(' → '), 'sub');
      pathText.dir = 'auto';
      item.append(pathText);
    }
    if (impact.mechanism) item.append(element('p', kindLabel(impact.mechanism), 'sub'));
    if (impact.assumption) item.append(element('p', backendText(impact.assumption), 'sub'));
    if (impact.evidence?.length) {
      item.append(reportEvidence(impact.evidence, impact.evidence_truncated));
    }
    if (focusImpact) {
      const trace = element('button', t('Trace on map'), 'secondary');
      trace.type = 'button';
      trace.setAttribute('aria-label', t('Trace {name} on map', {name: componentName(impact)}));
      trace.addEventListener('click', () => focusImpact(impact.id));
      actions.append(trace);
    }
    return item;
  });
  function updateAffected(hide) {
    const visible = rows.filter((_, index) => !hide?.(impacts[index].kind, impacts[index].classification));
    const filtered = rows.length - visible.length;
    filterStatus.textContent = filtered
      ? p('{count} component hidden by filters', '{count} components hidden by filters', filtered) : '';
    filterStatus.hidden = filtered === 0;
    list.replaceChildren(...visible);
    if (!impacts.length) list.append(element('li', scopeState === 'complete'
      ? t('No dependent components were found for this scenario in this snapshot.')
      : t('No dependent components were found in this snapshot. Review source coverage before making a change.'), 'impact-note'));
    else if (!visible.length) list.append(element('li', t('No affected components match the current filters.'), 'impact-note'));
  }
  updateAffected(isHidden);
  affected.append(filterStatus, list);
  content.append(affected);

  if (report.assessment || report.findings?.length || report.recovery) {
    const guidance = element('div', undefined, 'impact-guidance');
    if (report.assessment || report.findings?.length) guidance.append(preflightSection(report, names));
    if (report.recovery) guidance.append(recoverySection(report.recovery, names));
    content.append(guidance);
  }
  if (Array.isArray(report.warnings) && report.warnings.length) content.append(reportWarnings(report.warnings));
  if (report.disclaimer) content.append(element('p', backendText(report.disclaimer), 'disclaimer'));
  elements.resultsContent.replaceChildren(content);
  return updateAffected;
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
  for (const warning of entries) {
    if (typeof warning !== 'string') continue;
    grouped.set(warning, (grouped.get(warning) ?? 0) + 1);
  }
  const warnings = impactSection('impact-warnings-heading', t('Limitations and warnings ({count})', {count: number(grouped.size)}));
  const general = element('ul');
  const coverage = element('ul');
  for (const [warning, count] of grouped) {
    const localizedWarning = backendText(warning);
    const item = element('li', count > 1
      ? p('{warning} ({count} occurrence)', '{warning} ({count} occurrences)', count, {warning: localizedWarning})
      : localizedWarning);
    (warning.startsWith('Coverage incomplete: ') ? coverage : general).append(item);
  }
  if (general.childElementCount) warnings.append(general);
  if (coverage.childElementCount) {
    warnings.append(element('h4', t('Source coverage warnings ({count})', {count: number(coverage.childElementCount)})), coverage);
  }
  return warnings;
}

export function preflightSection(report, names, headingID = 'impact-preflight-heading') {
  const findings = report.findings ?? [];
  const preflight = impactSection(headingID, p('Preflight checks ({count} finding)', 'Preflight checks ({count} findings)', findings.length));
  if (report.assessment?.manual_checks?.length) {
    const checks = element('ul');
    for (const item of report.assessment.manual_checks) checks.append(element('li', backendText(item)));
    preflight.append(checks);
  }
  const groups = new Map([
    ['IG-COVERAGE-001', {label: t('Scenario source coverage warnings'), entries: []}],
    ['IG-STORAGE-002', {label: t('Storage path verification warnings'), entries: []}],
  ]);
  for (const finding of findings) {
    const section = element('div', undefined, 'impact-finding');
    section.dataset.severity = finding.severity;
    const heading = element('div', undefined, 'impact-row-header');
    heading.append(element('strong', [kindLabel(finding.kind), displayLabel(finding.severity), displayLabel(finding.check_status)].join(' · ')));
    if (finding.rule_id) heading.append(element('span', finding.rule_id, 'impact-rule'));
    section.append(heading);
    if (finding.component_ids?.length) {
      section.append(element('p', componentList(finding.component_ids, names)));
    }
    section.append(element('p', backendText(finding.manual_action)));
    if (finding.evidence?.length) section.append(reportEvidence(finding.evidence));
    const group = groups.get(finding.rule_id);
    if (group) group.entries.push(section);
    else preflight.append(section);
  }
  for (const {label, entries} of groups.values()) {
    if (entries.length > 1) {
      preflight.append(element('h4', t('{label} ({count})', {label, count: number(entries.length)})));
    }
    preflight.append(...entries);
  }
  return preflight;
}

function componentList(ids, names) {
  return listFormatter.format(ids.map(id => componentName(names.get(id)) ?? id));
}

function recoverySection(plan, names) {
  const recovery = impactSection('impact-recovery-heading', t('Recovery checklist'));
  recovery.append(element('strong', readinessLabel(plan.readiness), 'impact-readiness'));
  if (plan.basis) recovery.append(element('p', backendText(plan.basis)));
  if (plan.unresolved_order?.length) {
    recovery.append(element('p', t('Resolve the dependency order manually for {components}.', {
      components: componentList(plan.unresolved_order, names),
    }), 'state-notice'));
  }
  if (plan.external_prerequisites?.length) {
    recovery.append(element('p', t('Verify these external prerequisites before restoration. {components}.', {
      components: componentList(plan.external_prerequisites, names),
    })));
  }
  if (plan.restore_order?.length) {
    recovery.append(element('h4', t('Suggested order for the resolved prerequisites')));
    const order = element('ol');
    for (const id of plan.restore_order) order.append(element('li', componentName(names.get(id)) ?? id));
    recovery.append(order);
  }
  if (plan.checks?.length) {
    const checks = element('ul');
    for (const check of plan.checks) checks.append(element('li', backendText(check)));
    recovery.append(checks);
  }
  return recovery;
}

function exportSection(report) {
  const section = impactSection('impact-export-heading', t('Download impact report'));
  const layout = element('div', undefined, 'impact-export');
  const privacy = element('div');
  const full = element('input');
  full.type = 'checkbox';
  const label = element('label');
  label.append(full, element('span', t('Include component names, paths, and raw evidence')));
  privacy.append(label, element('p', t('Downloads are anonymized by default.'), 'impact-note'));
  const actions = element('div', undefined, 'impact-actions');
  for (const format of ['json', 'md']) {
    const label = format === 'json' ? t('Download JSON') : t('Download Markdown');
    const button = element('button', label, 'secondary');
    button.type = 'button';
    button.addEventListener('click', () => downloadReport(report, full.checked, format));
    actions.append(button);
  }
  layout.append(privacy, actions);
  section.append(layout);
  return section;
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
