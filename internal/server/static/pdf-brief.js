import {coverageStateLabel} from './explorer.js';
import {locale, number, p, t} from './i18n.js';

const listFormatter = new Intl.ListFormat(locale);

function briefTable(rows) {
  return {type: 'table', columns: [{label: t('Summary'), weight: 1}, {label: t('Result'), weight: 2.6}], rows};
}

function preflightBlockers(report) {
  return (report.findings ?? []).filter(finding => finding.severity === 'blocker' && finding.check_status === 'observed').length;
}

function preflightResult(report) {
  return p('{count} observed preflight blocker', '{count} observed preflight blockers', preflightBlockers(report));
}

export function impactPDFBrief(report, isHidden) {
  if (!report) return;
  const impacts = report.impacts ?? [];
  const visible = isHidden ? impacts.filter(item => !isHidden(item.kind, item.classification)) : impacts;
  const filtered = visible.length < impacts.length || (Boolean(isHidden) && report.details_limited);
  const observed = visible.filter(item => item.classification === 'observed').length;
  const inferred = visible.filter(item => item.classification === 'inferred').length;
  const caveats = [t('Observed paths are backed by captured configuration. Inferred paths need verification before making a change.')];
  if (report.details_limited) caveats.push(t('Some detail is abbreviated. Review source coverage before making a change.'));
  const rows = [
    [filtered ? t('Affected components shown') : t('Potentially affected components'), number(filtered ? visible.length
      : (report.observed_count ?? observed) + (report.inferred_count ?? inferred))],
    [t('Observed paths'), number(filtered ? observed : report.observed_count ?? observed)],
    [t('Inferred paths'), number(filtered ? inferred : report.inferred_count ?? inferred)],
    [t('Preflight checks'), preflightResult(report)],
    [t('Coverage'), coverageStateLabel(report.coverage_state)],
  ];
  return {title: t('Impact brief'), blocks: [briefTable(rows), {type: 'paragraph', text: caveats.join(' ')}]};
}

function outcomeCounts(rows) {
  const counts = {unavailable: 0, affected: 0, partial: 0, uncertain: 0, keeps_access: 0};
  for (const state of rows.values()) {
    if (Object.hasOwn(counts, state)) counts[state]++;
  }
  return counts;
}

function effects(counts) {
  return p('{count} potentially affected component', '{count} potentially affected components', counts.unavailable + counts.affected + counts.partial);
}

function unavailable(counts) {
  return p('{count} simulated unavailable component', '{count} simulated unavailable components', counts.unavailable);
}

function uncertain(counts) {
  return p('{count} component with uncertain impact', '{count} components with uncertain impact', counts.uncertain);
}

function retained(counts) {
  return p('{count} component with verified access retained', '{count} components with verified access retained', counts.keeps_access);
}

function stepLabel({entry, position}, labelAction) {
  return t('Step {step} · {action}', {step: number(position + 1), action: labelAction(entry)});
}

export function plannerPDFBrief({preview, reviewed, timeline, comparison, evidencePending, storageForecast, alias, labelAction, labelStatus,
  labelOutcome, labelBlocker}) {
  if (!preview) return;
  const counts = outcomeCounts(reviewed.rows);
  const first = timeline.find(({entry, rows}) => entry.status !== 'blocked'
    && [...rows.values()].some(state => state === 'unavailable' || state === 'partial' || (entry.status === 'applied' && state === 'affected')));
  const blockers = reviewed.entry.blockers ?? [];
  const fileImpactPaths = evidencePending ? 0 : (preview.storage_verification ?? []).filter(path => path.files_on_pool > 0).length;
  const rows = [
    [t('First disruption'), first ? stepLabel(first, labelAction) : t('No disruption identified in this simulation.')],
    [t('Simulation results'), t('{label} · {state}', {
      label: preview.timeline ? stepLabel(reviewed, labelAction) : labelAction(reviewed.entry),
      state: labelStatus(reviewed.entry.status),
    })],
    [t('Potentially affected components'), listFormatter.format([effects(counts), unavailable(counts), uncertain(counts)])],
    [t('Verified storage access'), evidencePending ? t('Storage evidence needs rechecking.') : listFormatter.format([
      p('{count} path with verified file impact', '{count} paths with verified file impact', fileImpactPaths),
      retained(counts),
    ])],
    [t('Blockers to review'), listFormatter.format([
      p('{count} blocker at this step', '{count} blockers at this step', blockers.length), preflightResult(preview.report),
    ])],
  ];
  if (storageForecast) rows.splice(2, 0, [t('Storage forecast'), storageForecast]);
  if (comparison) rows.push([t('Compare plans'), listFormatter.format(comparison.views.map(({rows}, i) =>
    t('{label} · {state}', {label: i === 0 ? t('Plan A') : t('Plan B'), state: effects(outcomeCounts(rows))})))]);
  const blocks = [briefTable(rows)];
  if (blockers.length) blocks.push({type: 'paragraph', text: labelBlocker(blockers[0])});
  const caveats = [evidencePending ? t('Capture current storage evidence before relying on file placement or retained access.')
    : t('Verified storage results apply to the checked paths in the captured snapshot.')];
  if (preview.storage_outcome_unknown) caveats.push(t('Disk redundancy, emulation and pool health are unverified. Review the affected storage paths before acting.'));
  if (counts.uncertain || reviewed.entry.status === 'conditional' || preview.report.coverage_state !== 'complete') {
    caveats.push(t('Review the uncertain outcomes and check source coverage before proceeding.'));
  }
  blocks.push({type: 'paragraph', text: caveats.join(' ')});
  return {title: t('Maintenance brief'), blocks,
    sections: comparison ? comparisonSections(comparison, {alias, labelAction, labelStatus, labelOutcome, labelBlocker}) : []};
}

function comparisonSections({timelines, views}, {alias, labelAction, labelStatus, labelOutcome, labelBlocker}) {
  const [left, right] = timelines;
  function planCell(view) {
    if (!view) return t('No additional step');
    const counts = outcomeCounts(view.rows);
    return [
      t('{label} · {state}', {label: labelAction(view.entry), state: labelStatus(view.entry.status)}),
      listFormatter.format([effects(counts), unavailable(counts), uncertain(counts),
        view.evidencePending ? t('Storage evidence needs rechecking.') : retained(counts)]),
      ...(view.entry.blockers ?? []).slice(0, 2).map(labelBlocker),
      ...(view.entry.blockers?.length > 2
        ? [p('{count} additional blocker', '{count} additional blockers', view.entry.blockers.length - 2)] : []),
    ].join(' · ');
  }

  const columns = [t('Plan A'), t('Plan B')].map(label => ({label, weight: 2}));
  const steps = {
    type: 'table', columns: [{label: t('Step'), weight: 0.65}, ...columns],
    rows: Array.from({length: Math.max(left.length, right.length)}, (_, index) => [
      number(index + 1), planCell(left[index]), planCell(right[index]),
    ]),
  };
  const [leftView, rightView] = views;
  const delta = [...new Set([...leftView.rows.keys(), ...rightView.rows.keys()])]
    .filter(id => leftView.rows.get(id) !== rightView.rows.get(id))
    .map(id => [alias(id), labelOutcome(leftView.rows.get(id)), labelOutcome(rightView.rows.get(id))])
    .filter(([name]) => name)
    .sort(([a], [b]) => a.localeCompare(b, locale, {numeric: true}));
  return [
    {title: t('Compare plans'), blocks: [{type: 'paragraph', text: t('Both plans use the same inventory snapshot.')}, steps]},
    {title: t('Different component outcomes'), blocks: [
      {type: 'paragraph', text: t('Plan A · Step {left} / Plan B · Step {right}', {
        left: number(leftView.position + 1), right: number(rightView.position + 1),
      })},
      delta.length ? {type: 'table', columns: [{label: t('Component'), weight: 2.3}, ...columns], rows: delta}
        : {type: 'paragraph', text: t('Both plans show the same component outcomes at this point.')},
    ]},
  ];
}
