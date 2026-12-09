import {captureStateLabel, componentName, coverageStateLabel, currentSnapshotFacts, dateText, snapshotEvidenceChanged} from './explorer.js';
import {locale, msg, number, p, t} from './i18n.js';
import {createDependencyMap} from './map.js';
import {compareNodes} from './map-model.js';
import {plannerPDFBrief} from './pdf-brief.js';
import {element, kindLabel, preflightSection} from './presentation.js';
import {componentOptionLabels} from './resource-identity.js';

const operations = {
  stop_container: {kind: 'container', label: msg('Simulate container stop'), title: msg('Stop container'), quick: true},
  remove_container: {kind: 'container', label: msg('Simulate container removal'), title: msg('Remove container'), quick: true},
  start_container: {kind: 'container', label: msg('Simulate container start'), title: msg('Start container'), after: 'stop_container'},
  offline_pool: {kind: 'pool', label: msg('Simulate pool offline'), title: msg('Take pool offline'), quick: true},
  restore_pool: {kind: 'pool', label: msg('Simulate pool return'), title: msg('Bring pool online'), after: 'offline_pool'},
  fail_disk: {kind: 'disk', label: msg('Simulate disk failure'), title: msg('Fail disk'), quick: true},
  remove_disk: {kind: 'disk', label: msg('Simulate disk removal'), title: msg('Remove disk'), quick: true},
  replace_disk: {kind: 'disk', label: msg('Simulate disk replacement'), title: msg('Replace disk')},
  finish_rebuild: {kind: 'disk', label: msg('Simulate completed rebuild'), title: msg('Finish rebuild'), after: 'replace_disk'},
};
const supportedKinds = new Set(Object.values(operations).map(operation => operation.kind));
const storageActions = new Set(['start_container', 'offline_pool', 'restore_pool', 'fail_disk', 'remove_disk', 'replace_disk', 'finish_rebuild']);
const planOrderBlockers = new Set(['already_unavailable', 'nothing_to_restore', 'target_removed', 'rebuild_not_started']);
const maxSteps = 8;
const storageAssessments = new Map([
  ['pool_expected_available', msg('With the captured pool layout and health, the pool is expected to remain available after this member is lost.')],
  ['pool_expected_unavailable', msg('With the captured pool layout and health, losing this member is expected to make the pool unavailable.')],
  ['pool_outcome_unknown', msg('The captured pool layout or health leaves the outcome of this member loss uncertain.')],
  ['array_slot_emulated', msg('The array slot was already mounted through parity emulation at capture time.')],
]);
const phaseLabels = new Map([
  ['replacement_pending', msg('Replacement pending')],
  ['rebuild_in_progress', msg('Rebuild in progress')],
  ['rebuild_complete', msg('Rebuild complete')],
]);
const stepStatuses = new Map([
  ['applied', msg('Previewed')],
  ['blocked', msg('Blocked')],
  ['conditional', msg('Conditional')],
]);
const comparisonStates = new Map([
  ['affected', msg('Potentially affected')],
  ['partial', msg('Verified file impact')],
  ['uncertain', msg('Uncertain impact')],
  ['unavailable', msg('Unavailable in the plan')],
  ['keeps_access', msg('Verified access retained')],
]);
const blockerReasons = new Map([
  ['already_unavailable', msg('This component is already unavailable in the plan.')],
  ['nothing_to_restore', msg('The plan has no matching stop or outage to reverse.')],
  ['target_removed', msg('The plan already removed this component.')],
  ['prerequisite_unavailable', msg('A required component is unavailable at this step.')],
  ['prerequisite_uncertain', msg('A required component may be unavailable at this step.')],
  ['configured_network_missing', msg('The configured Docker network is unavailable at this step.')],
  ['host_port_conflict', msg('Another container already publishes the required host port at this step.')],
  ['rebuild_not_started', msg('The plan has no active rebuild for this member.')],
  ['rebuild_storage_unavailable', msg('The pool needs to be available before this rebuild can finish.')],
  ['rebuild_survivability_unverified', msg('The captured topology leaves rebuild survivability unverified.')],
  ['replacement_not_pool_member', msg('Pool membership could not be verified for this disk.')],
]);

function plannerQuery(snapshot, steps, step) {
  return {snapshot, steps: JSON.stringify(steps), step};
}

function validPreview(value, snapshotID, id, operation, steps, step) {
  if (snapshotID !== id || value?.snapshot_id !== id || value.action !== operation.action
    || value.report?.selected?.id !== operation.node || !Array.isArray(value.components)
    || !Array.isArray(value.relationships)
    || (value.keeps_access !== undefined && !Array.isArray(value.keeps_access))
    || (value.explanations !== undefined && !Array.isArray(value.explanations))) return false;
  return !steps || (value.step === step && Array.isArray(value.timeline) && value.timeline.length === steps.length
    && steps.every((item, i) => item.node === value.timeline[i]?.node && item.action === value.timeline[i]?.action
      && stepStatuses.has(value.timeline[i].status) && Array.isArray(value.timeline[i].components)
      && (!value.timeline[i].blockers || Array.isArray(value.timeline[i].blockers))));
}

function establishedPlanBlocker(blocker) {
  return blocker.provenance === 'plan' || (!blocker.provenance && planOrderBlockers.has(blocker.reason));
}

function suppressStorageClaims(value, storageChanging, aged, currentDockerBlocker) {
  if ((!storageChanging && value.storage_changing !== true)
    || !(storageActions.has(value.action) || value.timeline?.some(entry => storageActions.has(entry.action)))) return value;
  const browserOnly = value.storage_changing !== true;
  const reason = aged && browserOnly ? 'storage_evidence_stale' : 'storage_changing';
  const cautiousState = item => item.state === 'partial' || (browserOnly && item.state !== 'unavailable')
    ? {...item, state: 'uncertain'} : item;
  const withoutProof = entry => ({
    ...entry, storage_assessment: undefined, keeps_access: undefined,
    components: entry.components.map(cautiousState),
  });
  let storageDependent = false;
  const timeline = value.timeline?.map(entry => {
    storageDependent ||= storageActions.has(entry.action);
    if (!storageDependent) return entry;
    const result = withoutProof(entry);
    if (!browserOnly || !storageActions.has(entry.action)) return result;
    const definiteBlocker = blocker => establishedPlanBlocker(blocker) || currentDockerBlocker(entry, blocker);
    const blockers = entry.blockers?.filter(blocker => definiteBlocker(blocker) || blocker.provenance === 'uncertain');
    const explicitPoolOutage = entry.action === 'offline_pool' && entry.status === 'applied';
    const status = explicitPoolOutage || blockers?.some(definiteBlocker) ? entry.status : 'conditional';
    return {...result, status, rebuild_phase: undefined, blockers};
  });
  if (value.step !== undefined && !(timeline?.slice(0, value.step + 1).some(entry => storageActions.has(entry.action)))) {
    return {...value, timeline, storage_changing: true};
  }
  return {
    ...withoutProof(value), timeline, storage_changing: true, storage_verification: undefined,
    relationships: value.relationships.map(cautiousState),
    explanations: value.explanations?.map(explanation => (
      (browserOnly && explanation.reason !== 'simulated_unavailable')
      || ['verified_file_impact', 'placement_verified_elsewhere'].includes(explanation.reason)
        ? {...explanation, reason} : explanation)),
  };
}

function cloneMap(source) {
  const map = source.cloneNode(true);
  map.querySelector('[data-map-mode="overview"]').remove();
  const prefix = id => 'planner-' + id;
  for (const node of [map, ...map.querySelectorAll('*')]) {
    if (node.id) node.id = prefix(node.id);
    for (const attribute of ['for', 'aria-controls', 'aria-labelledby', 'aria-describedby']) {
      const value = node.getAttribute(attribute);
      if (value) node.setAttribute(attribute, value.split(/\s+/).map(prefix).join(' '));
    }
  }
  return map;
}

export function createPlanner(root, {request, storageFenced, reloadSnapshot, containerIconURL, detail, recheckEvidence}) {
  const workspace = cloneMap(root.querySelector('#map-workspace'));
  const find = id => root.querySelector('#planner-' + id);
  const resourceType = find('kind');
  const target = find('target');
  const actions = find('actions');
  const undo = find('undo');
  const reset = find('reset');
  const rebase = find('latest');
  const retry = find('retry');
  const status = find('status');
  const capture = find('capture');
  const summary = find('summary');
  const preflight = find('preflight');
  const timeline = find('timeline');
  const stepList = find('step-list');
  const timelineNote = find('timeline-note');
  const addStep = find('add-step');
  const fork = find('fork');
  const variants = find('variants');
  const planButtons = [find('plan-a'), find('plan-b')];
  const discardB = find('discard-b');
  const comparison = find('comparison');
  const compare = find('compare');
  const compareStep = find('compare-step');
  const compareStepLabel = find('compare-step-label');
  const compareStatus = find('compare-status');
  const compareResults = find('compare-results');
  const actionButtons = new Map();
  let map;
  let latest;
  let baseline;
  let baselineFacts;
  let evidenceTimer;
  let candidates = [];
  let targetLabels = new Map();
  let plan = {kind: '', node: '', action: '', lists: [[]], active: 0, step: -1};
  let previousPlans = [];
  let pending;
  let delay;
  let sourcePreview;
  let displayedPreview;
  let priorCapture;
  let comparisonRequest;
  let comparisonData;
  let conflicted = false;
  let rebasing = false;
  let storageChanging = false;
  let diagnosticStatus = 'awaiting_capture';

  function stepsFor(state = plan) {
    return state.lists[state.active];
  }

  function activeOperation(state = plan) {
    return stepsFor(state)[state.step] ?? (state.action && state.node ? {node: state.node, action: state.action} : null);
  }

  function previewInput(state = plan) {
    const operation = activeOperation(state);
    if (!operation) return null;
    const saved = stepsFor(state);
    if (state.step < 0 && !saved.length && operations[operation.action].quick) {
      return {operation, parameters: {...operation, snapshot: baseline.id}};
    }
    const steps = state.step < 0 ? [...saved, operation] : saved;
    if (steps.length > maxSteps || steps.some(step => !validStep(step))) return null;
    const step = state.step < 0 ? steps.length - 1 : state.step;
    return {operation, steps, step, parameters: plannerQuery(baseline.id, steps, step)};
  }

  function validStep(step) {
    return baseline?.index.nodes.get(step.node)?.kind === operations[step.action].kind;
  }

  function publishDiagnostics(nextStatus = diagnosticStatus, preview, dropPreview = false) {
    diagnosticStatus = nextStatus;
    const operation = activeOperation();
    detail?.planner({
      status: nextStatus, preview, dropPreview, action: operation?.action, resourceKind: baseline?.index.nodes.get(operation?.node ?? plan.node)?.kind,
      resourceFilter: plan.kind, choices: target.value ? target.options.length : 0, undoDepth: previousPlans.length,
      storageChanging, pin: rebasing ? 'rebasing' : conflicted ? 'conflict'
        : hasNewSnapshot() ? 'update_available' : baseline ? 'current' : 'none',
    });
  }

  function availableActions(node) {
    return Object.entries(operations).filter(([, action]) => action.kind === node?.kind
      && (!action.after || stepsFor().some(step => step.node === node.id && step.action === action.after)));
  }

  function hasNewSnapshot() {
    return conflicted || Boolean(baseline && latest?.id !== baseline.id);
  }

  function showSnapshotChange() {
    stopRequest();
    clearComparison();
    retry.hidden = true;
    status.textContent = t('A newer snapshot is available. Use it to continue this plan.');
    if (diagnosticStatus !== 'snapshot_changed') detail?.event('planner_snapshot_changed');
    publishDiagnostics('snapshot_changed');
    renderControls();
  }

  function targetsFor(kind) {
    return kind ? candidates.filter(node => node.kind === kind) : candidates;
  }

  function planForKind(kind, preferred) {
    const available = targetsFor(kind);
    const node = available.find(({id}) => id === preferred) ?? available[0];
    const action = node?.id === plan.node && operations[plan.action]?.kind === node.kind ? plan.action : '';
    return {...plan, kind, node: node?.id ?? '', action, step: node?.id === plan.node ? plan.step : -1};
  }

  function renderTargets() {
    const options = targetsFor(plan.kind).map(node => {
      const option = new Option(targetLabels.get(node.id), node.id);
      option.dir = 'auto';
      return option;
    });
    target.replaceChildren(...(options.length ? options : [new Option(t('No available components'), '')]));
  }

  function renderControls() {
    const stale = hasNewSnapshot();
    const node = baseline?.index.nodes.get(plan.node);
    const supported = availableActions(node);
    const atLimit = stepsFor().length >= maxSteps;
    resourceType.value = plan.kind;
    resourceType.disabled = !candidates.length || rebasing;
    target.value = plan.node;
    target.disabled = !node || rebasing;
    for (const [key, control] of actionButtons) {
      control.hidden = !supported.some(([action]) => action === key);
      control.disabled = stale || rebasing || atLimit;
      control.setAttribute('aria-pressed', String(plan.step < 0 && plan.action === key));
    }
    undo.disabled = !previousPlans.length || rebasing;
    reset.disabled = (!plan.action && !previousPlans.length && !stepsFor().length) || rebasing;
    rebase.hidden = !stale;
    rebase.disabled = rebasing;
    addStep.disabled = !plan.action || plan.step >= 0 || !node || stale || rebasing || atLimit || stepsFor().some(step => !validStep(step));
    variants.hidden = plan.lists.length < 2;
    for (const [i, control] of planButtons.entries()) {
      control.disabled = stale || rebasing;
      control.setAttribute('aria-pressed', String(plan.active === i));
    }
    fork.hidden = plan.lists.length > 1 || !stepsFor().length;
    fork.disabled = stale || rebasing;
    discardB.disabled = stale || rebasing;
    renderTimeline();
    renderComparison();
    publishDiagnostics();
  }

  function stepTitle(step) {
    return t('{action} · {name}', {action: t(operations[step.action].title), name: nameFor(step.node)});
  }

  function nameFor(id) {
    return componentName(baseline?.index.nodes.get(id)) ?? t('Component missing from this snapshot');
  }

  function stateBadge(label, state, className = 'planner-step-state') {
    const badge = element('strong', label, className);
    badge.dataset.plannerState = state;
    return badge;
  }

  function stepButton(label, index, operation, handler, disabled) {
    const control = element('button', label, 'secondary');
    control.type = 'button';
    control.dataset.timelineControl = `${operation}-${index}`;
    control.setAttribute('aria-label', t('{action} · Step {step}', {action: label, step: number(index + 1)}));
    control.disabled = disabled;
    control.addEventListener('click', handler);
    return control;
  }

  function renderTimeline() {
    const steps = stepsFor();
    const locked = hasNewSnapshot() || rebasing;
    const focused = document.activeElement?.dataset.timelineControl;
    const statuses = displayedPreview?.timeline;
    const missing = steps.some(step => !validStep(step));
    timelineNote.textContent = missing ? t('Remove steps whose components are missing before previewing this plan.')
      : steps.length >= maxSteps ? p('This plan has reached the limit of {count} step.', 'This plan has reached the limit of {count} steps.', maxSteps)
      : !steps.length ? t('Choose an action, then add it to the timeline.')
      : plan.step < 0 && plan.action ? t('Previewing a draft step at the end of this plan.') : '';
    timelineNote.hidden = !timelineNote.textContent;
    stepList.hidden = !steps.length;
    stepList.replaceChildren(...steps.map((item, index) => {
      const row = element('li', undefined, 'planner-step');
      const view = element('button', undefined, 'secondary component-button planner-step-select');
      view.type = 'button';
      view.dataset.timelineControl = `view-${index}`;
      view.dataset.plannerStep = String(index);
      view.disabled = locked || missing;
      if (plan.step === index) view.setAttribute('aria-current', 'step');
      view.append(element('strong', t('Step {step}', {step: number(index + 1)})), element('span', stepTitle(item)));
      if (statuses?.[index]) {
        const {status, rebuild_phase: phase} = statuses[index];
        view.append(stateBadge(t(stepStatuses.get(status)), status));
        if (phaseLabels.has(phase)) view.append(stateBadge(t(phaseLabels.get(phase)), status));
      }
      view.addEventListener('click', () => {
        const node = baseline.index.nodes.get(item.node);
        setPlan({...plan, kind: plan.kind ? node.kind : '', node: item.node, action: '', step: index});
      });
      const controls = element('div', undefined, 'planner-step-controls');
      controls.append(
        stepButton(t('Move up'), index, 'up', () => moveStep(index, index - 1), locked || index === 0),
        stepButton(t('Move down'), index, 'down', () => moveStep(index, index + 1), locked || index === steps.length - 1),
        stepButton(t('Remove step'), index, 'remove', () => removeStep(index), locked),
      );
      row.append(view, controls);
      return row;
    }));
    if (focused) {
      const match = [...stepList.querySelectorAll('button')].find(control => control.dataset.timelineControl === focused && !control.disabled);
      const fallback = stepList.querySelector('[aria-current="step"]:enabled') ?? target;
      if (!timeline.closest('[hidden]')) (match ?? fallback).focus({preventScroll: true});
    }
  }

  function stopRequest() {
    clearTimeout(delay);
    pending?.abort();
    pending = undefined;
  }

  function showCapture(freshness = baselineFacts.captureState) {
    if (baselineFacts.captureState === 'stale') freshness = 'stale';
    const time = dateText(baseline.facts.capturedAt);
    capture.textContent = [captureStateLabel(freshness),
      time ? t('Captured {time}', {time}) : t('Capture time unavailable')].filter(Boolean).join(' · ');
  }

  function showSummary(preview) {
    summary.replaceChildren();
    summary.hidden = !preview;
    preflight.replaceChildren();
    preflight.hidden = true;
    if (!preview) return;
    const affected = preview.components.filter(node => ['affected', 'partial', 'unavailable'].includes(node.state)).length;
    const uncertain = preview.components.filter(node => node.state === 'uncertain').length;
    const verified = preview.storage_verification?.filter(path => path.files_on_pool > 0).length ?? 0;
    const surviving = preview.keeps_access?.length ?? 0;
    const counts = element('div', undefined, 'planner-counts');
    counts.append(
      element('span', p('{count} potentially affected component', '{count} potentially affected components', affected)),
      element('span', p('{count} component with uncertain impact', '{count} components with uncertain impact', uncertain)),
    );
    if (preview.storage_verification?.length) {
      counts.append(element('span', p('{count} path with verified file impact', '{count} paths with verified file impact', verified)));
    }
    if (surviving > 0) counts.append(element('span', p('{count} component with verified access retained',
      '{count} components with verified access retained', surviving)));
    const coverage = coverageStateLabel(preview.report.coverage_state);
    counts.append(element('span', preview.timeline ? t('Current step coverage · {coverage}', {coverage}) : coverage, 'freshness'));
    summary.append(counts);
    const storageAssessment = storageAssessments.get(preview.storage_assessment);
    if (storageAssessment) {
      summary.append(element('p', t(storageAssessment), 'planner-uncertainty'));
    }
    if (preview.storage_outcome_unknown) {
      summary.append(element('p', t('Disk redundancy, emulation and pool health are unverified. Review the affected storage paths before acting.'), 'planner-uncertainty'));
    }
    if (preview.action === 'remove_disk') {
      const note = preview.report.selected.attributes?.storage_device_class === 'pool_member'
        ? t('Pool disk removal can change the filesystem layout. Verify removal feasibility and capacity on the remaining storage.')
        : t('Disk removal assumes the array slot is unavailable after removal.');
      summary.append(element('p', note, 'planner-uncertainty'));
    }
    const selected = preview.timeline?.[preview.step];
    if (selected) {
      const reviewed = element('p', t('{step} · {action} · {state}', {
        step: t('Step {step}', {step: number(preview.step + 1)}),
        action: stepTitle(selected), state: t(stepStatuses.get(selected.status)),
      }), 'planner-reviewed-step');
      summary.prepend(reviewed);
      const phase = phaseLabels.get(selected.rebuild_phase);
      if (phase) summary.append(element('p', t(phase), 'planner-reviewed-step'));
      if (selected.rebuild_phase === 'rebuild_in_progress') {
        summary.append(element('p', t('The affected storage may have reduced redundancy until the simulated rebuild completes.'), 'planner-uncertainty'));
      }
      if (selected.blockers?.length) {
        const list = element('ul', undefined, 'planner-reviewed-step');
        for (const blocker of selected.blockers) list.append(blockerItem(blocker));
        const blockers = element('section', undefined, 'planner-outcome-changes');
        blockers.append(element('h3', t('Step blockers')), list);
        summary.append(blockers);
      }
      const previous = preview.step > 0 ? comparisonView(preview, preview.step - 1).rows : new Map();
      const current = comparisonView(preview, preview.step).rows;
      appendChanges(summary, t('Changes at this step'), previous, current, msg('Previously'), msg('At this step'));
    }
    if (priorCapture?.report.selected.id === preview.report.selected.id && priorCapture.action === preview.action && priorCapture.step === preview.step) {
      appendChanges(summary, t('Changes since accepting the latest snapshot'), outcomeRows(priorCapture), outcomeRows(preview),
        msg('Previous snapshot'), msg('Latest snapshot'));
    }
    if (preview.report.findings?.length || preview.report.assessment?.manual_checks?.length) {
      preflight.append(preflightSection(preview.report, baseline.index.nodes, 'planner-preflight-heading'));
      preflight.hidden = false;
    }
  }

  function blockerItem({id, reason}) {
    return element('li', t('{name} · {reason}', {name: nameFor(id), reason: t(blockerReasons.get(reason) ?? msg('Review this step before continuing.'))}));
  }

  function renderComparison() {
    comparison.hidden = plan.lists.length < 2;
    compare.disabled = hasNewSnapshot() || rebasing || !!comparisonRequest
      || plan.lists.some(steps => !steps.length || steps.some(step => !validStep(step)));
    compareStep.hidden = compareStepLabel.hidden = !comparisonData;
    compareResults.hidden = !comparisonData;
    compareStatus.hidden = !compareStatus.textContent;
  }

  function clearComparison() {
    comparisonRequest?.abort();
    comparisonRequest = undefined;
    comparisonData = undefined;
    compareStatus.textContent = '';
    compareResults.replaceChildren();
    renderComparison();
  }

  function outcomeRows(entry, changing = entry.storage_changing) {
    const rows = new Map(entry.components.map(({id, state}) => [id, state]));
    if (!changing) {
      for (const item of entry.keeps_access ?? []) rows.set(item.id, item.state);
    } else {
      for (const [id, state] of rows) {
        if (state === 'partial') rows.set(id, 'uncertain');
      }
    }
    return rows;
  }

  function comparisonView(value, through) {
    const position = Math.min(through, value.timeline.length - 1);
    const entry = value.timeline[position];
    const rows = outcomeRows(position === value.step ? value : entry, storageChanging || value.storage_changing);
    return {entry, rows, position};
  }

  function evidencePending(value) {
    return storageChanging || value.storage_changing || hasNewSnapshot() || rebasing
      || !['fresh', 'demo'].includes(value.capture_freshness) || baselineFacts.storageEvidenceStale;
  }

  function guardedPreview(value) {
    const captureState = baselineFacts.captureState === 'stale' ? 'stale' : value.capture_freshness ?? baselineFacts.captureState;
    const aged = baselineFacts.storageEvidenceStale || captureState === 'stale' || captureState === 'unknown';
    const docker = baselineFacts.coverage.filter(source => source.source === 'docker');
    const dockerCurrent = captureState === 'fresh' && docker.length === 1 && !docker[0].stale
      && ['complete', 'partial'].includes(docker[0].status) && Number.isFinite(Date.parse(docker[0].observed_at));
    const currentDockerBlocker = (entry, blocker) => {
      if (!dockerCurrent || entry.action !== 'start_container' || blocker.provenance !== 'capture') return false;
      if (blocker.reason === 'configured_network_missing' || blocker.reason === 'host_port_conflict') return true;
      return blocker.reason === 'prerequisite_unavailable' && baseline.index.connected.get(entry.node)?.some(edge =>
        edge.from === entry.node && edge.to === blocker.id && edge.relation === 'shares_network_namespace' && edge.confidence === 'observed');
    };
    return suppressStorageClaims({...value, capture_freshness: captureState}, storageChanging || aged,
      aged && !storageChanging, currentDockerBlocker);
  }

  function comparisonPDFView(value, position) {
    const view = comparisonView(value, position);
    if (!evidencePending(value)) return view;
    return {...view, evidencePending: true, rows: outcomeRows(view.position === value.step ? value : view.entry, true)};
  }

  function exportBrief({alias}) {
    const preview = displayedPreview;
    if (!preview || preview.snapshot_id !== baseline?.id) return;
    const pendingEvidence = evidencePending(preview);
    const reviewed = preview.timeline ? comparisonPDFView(preview, preview.step) : {
      entry: {node: preview.report.selected.id, action: preview.action, status: 'applied'},
      rows: outcomeRows(preview, pendingEvidence),
      position: 0,
    };
    const timeline = preview.timeline?.map((_, i) => comparisonPDFView(preview, i)) ?? [reviewed];
    const through = compareStep.value === 'final' ? maxSteps : Number(compareStep.value);
    const compared = !hasNewSnapshot() && !rebasing && comparisonData?.every(value => value.snapshot_id === baseline.id)
      ? comparisonData.map(guardedPreview) : undefined;
    const comparison = compared && {timelines: compared.map(value => value.timeline.map((_, i) => comparisonPDFView(value, i))),
      views: compared.map(value => comparisonPDFView(value, through))};
    const storageForecast = storageAssessments.get(preview.storage_assessment);
    return plannerPDFBrief({
      preview, reviewed, timeline, comparison, evidencePending: pendingEvidence, alias,
      storageForecast: !pendingEvidence && storageForecast ? t(storageForecast) : undefined,
      labelAction: ({action, node}) => {
        const title = t(operations[action].title);
        const name = alias(node);
        return name ? t('{action} · {name}', {action: title, name}) : title;
      },
      labelStatus: value => t(stepStatuses.get(value)),
      labelOutcome: value => t(comparisonStates.get(value) ?? msg('No recorded impact')),
      labelBlocker: ({id, reason}) => {
        const text = t(blockerReasons.get(reason) ?? msg('Review this step before continuing.'));
        const name = alias(id);
        return name ? t('{name} · {reason}', {name, reason: text}) : text;
      },
    });
  }

  function appendChanges(section, heading, left, right, before, after, messageWhenSame) {
    const changed = [...new Set([...left.keys(), ...right.keys()])]
      .filter(id => baseline.index.nodes.has(id) && left.get(id) !== right.get(id))
      .sort((a, b) => compareNodes(baseline.index.nodes.get(a), baseline.index.nodes.get(b)));
    if (!changed.length && !messageWhenSame) return;
    const delta = element('section', undefined, 'planner-outcome-changes');
    delta.append(element('h3', heading));
    if (changed.length) {
      const list = element('ul');
      for (const id of changed) {
        const item = element('li');
        const name = element('strong', nameFor(id));
        name.dir = 'auto';
        item.append(name);
        for (const [label, state] of [[before, left.get(id)], [after, right.get(id)]]) {
          item.append(stateBadge(t('{label} · {state}', {label: t(label),
            state: t(comparisonStates.get(state) ?? msg('No recorded impact'))}), state ?? '', 'planner-comparison-state'));
        }
        list.append(item);
      }
      delta.append(list);
    } else {
      delta.append(element('p', t(messageWhenSame)));
    }
    section.append(delta);
  }

  function displayComparison() {
    if (!comparisonData) return;
    const through = compareStep.value === 'final' ? maxSteps : Number(compareStep.value);
    const views = comparisonData.map(value => comparisonView(guardedPreview(value), through));
    const cards = views.map(({entry, rows, position}, i) => {
      const card = element('section', undefined, 'planner-compare-card');
      card.append(element('h3', i === 0 ? t('Plan A') : t('Plan B')),
        element('p', t('Step {step} · {action}', {step: number(position + 1), action: stepTitle(entry)})),
        stateBadge(t(stepStatuses.get(entry.status)), entry.status, 'planner-comparison-state'));
      const affected = [...rows.values()].filter(state => ['affected', 'partial', 'unavailable'].includes(state)).length;
      const uncertain = [...rows.values()].filter(state => state === 'uncertain').length;
      const inaccessible = [...rows].filter(([id, state]) => baseline.index.nodes.get(id)?.kind === 'storage_path'
        && ['affected', 'partial', 'unavailable'].includes(state)).length;
      const counts = element('ul');
      counts.append(element('li', p('{count} potentially affected component', '{count} potentially affected components', affected)),
        element('li', p('{count} component with uncertain impact', '{count} components with uncertain impact', uncertain)),
        element('li', p('{count} storage path may lose access', '{count} storage paths may lose access', inaccessible)));
      card.append(counts);
      if (entry.blockers?.length) {
        const list = element('ul');
        for (const blocker of entry.blockers) list.append(blockerItem(blocker));
        card.append(element('h4', t('Step blockers')), list);
      }
      return card;
    });
    const [left, right] = views.map(view => view.rows);
    compareResults.replaceChildren(...cards);
    appendChanges(compareResults, t('Different component outcomes'), left, right, msg('Plan A'), msg('Plan B'),
      msg('Both plans show the same component outcomes at this point.'));
    renderComparison();
  }

  compare.addEventListener('click', async () => {
    if (compare.disabled) return;
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(new DOMException('Comparison timed out', 'TimeoutError')), 15_000);
    comparisonRequest = controller;
    comparisonData = undefined;
    const {id} = baseline;
    compareStatus.textContent = t('Comparing plans…');
    renderComparison();
    try {
      const results = await Promise.all(plan.lists.map(async steps => {
        const step = steps.length - 1;
        const {value, snapshotID} = await request(plannerQuery(id, steps, step), controller.signal);
        if (!validPreview(value, snapshotID, id, steps[step], steps, step)) throw new TypeError('Unexpected simulation response.');
        return value;
      }));
      if (comparisonRequest !== controller) return;
      if (controller.signal.aborted) throw controller.signal.reason;
      comparisonData = results;
      const count = Math.max(...results.map(value => value.timeline.length));
      const options = Array.from({length: count}, (_, i) => new Option(t('Step {step}', {step: number(i + 1)}), String(i)));
      compareStep.replaceChildren(new Option(t('Final state'), 'final'), ...options);
      compareStatus.textContent = t('Both plans use the same inventory snapshot.');
      if (results.some(value => value.storage_changing === true)) storageFenced?.(id);
      displayComparison();
    } catch (error) {
      if (comparisonRequest !== controller) return;
      controller.abort();
      if (error.status === 409) {
        conflicted = true;
        showSnapshotChange();
      }
      comparisonData = undefined;
      compareStatus.textContent = error.status === 409 ? t('Use the latest snapshot before comparing again.')
        : error.status === 401 || error.status === 403
          ? t('Your session may have expired. Sign in to Unraid and reload the page.')
          : t('Could not compare the plans. Try again.');
      renderComparison();
    } finally {
      clearTimeout(timeout);
      if (comparisonRequest === controller) {
        comparisonRequest = undefined;
        renderComparison();
      }
    }
  });
  compareStep.addEventListener('change', displayComparison);

  function showPreview(value) {
    const preview = guardedPreview(value);
    displayedPreview = preview;
    map.setSimulation({...preview, label: t(operations[preview.action].label)});
    showCapture(preview.capture_freshness);
    showSummary(preview);
    renderTimeline();
    return preview;
  }

  function startPreview() {
    stopRequest();
    retry.hidden = true;
    sourcePreview = undefined;
    displayedPreview = undefined;
    renderControls();
    map.setSimulation(null);
    showSummary(null);
    if (hasNewSnapshot()) {
      status.textContent = t('A newer snapshot is available. Use it to continue this plan.');
      publishDiagnostics('snapshot_changed');
      return;
    }
    if (!plan.node) {
      status.textContent = t('No captured containers, pools or disks are available to simulate.');
      publishDiagnostics('no_target');
      return;
    }
    const context = previewInput();
    if (!context) {
      status.textContent = t('Choose an action to preview its impact on this snapshot.');
      publishDiagnostics('awaiting_action');
      return;
    }

    const controller = new AbortController();
    pending = controller;
    const {operation, steps, step, parameters} = context;
    const {action} = operation;
    const {id} = baseline;
    status.textContent = t('Updating simulation…');
    detail?.event('planner_preview_started');
    publishDiagnostics('pending');
    delay = setTimeout(async () => {
      const timeout = setTimeout(() => controller.abort(new DOMException('Preview timed out', 'TimeoutError')), 15_000);
      let invalidResponse = false;
      try {
        const {value, snapshotID} = await request(parameters, controller.signal);
        if (pending !== controller) return;
        if (controller.signal.aborted) throw controller.signal.reason;
        if (!validPreview(value, snapshotID, id, operation, steps, step)) {
          invalidResponse = true;
          detail?.validation('planner', 'invalid_response');
          throw new TypeError('Unexpected simulation response.');
        }
        sourcePreview = value;
        const preview = showPreview(sourcePreview);
        const refreshPlacement = preview.storage_changing && (storageActions.has(action)
          || steps?.slice(0, step + 1).some(item => storageActions.has(item.action)));
        status.textContent = refreshPlacement ? t('Storage evidence needs rechecking.') : t('Simulation updated.');
        detail?.event(refreshPlacement ? 'planner_preview_storage_recheck' : 'planner_preview_applied');
        publishDiagnostics(refreshPlacement ? 'storage_recheck' : 'ready', preview);
        if (value.storage_changing === true) storageFenced?.(id);
      } catch (error) {
        if (pending !== controller) return;
        if (error.status === 409) {
          conflicted = true;
          showSnapshotChange();
        } else if (error.status === 401 || error.status === 403) {
          status.textContent = t('Your session may have expired. Sign in to Unraid and reload the page.');
          detail?.event('planner_preview_auth');
          publishDiagnostics('unauthorized');
        } else {
          status.textContent = t('The simulation could not be updated.');
          retry.hidden = false;
          if (error.name === 'TimeoutError') {
            detail?.event('planner_preview_timeout');
            publishDiagnostics('timed_out');
          } else if (invalidResponse) {
            detail?.event('planner_preview_invalid');
            publishDiagnostics('invalid_response');
          } else {
            detail?.event('planner_preview_failed');
            publishDiagnostics('failed');
          }
        }
      } finally {
        clearTimeout(timeout);
        if (pending === controller) pending = undefined;
      }
    }, 100);
  }

  function setPlan(next, restoreFocus) {
    const nodeChanged = next.node !== plan.node;
    const before = previewInput()?.parameters;
    const after = previewInput(next)?.parameters;
    const previewChanged = nodeChanged || JSON.stringify(before) !== JSON.stringify(after);
    const kindChanged = next.kind !== plan.kind;
    const comparisonChanged = next.lists !== plan.lists;
    if (previewChanged || comparisonChanged || next.active !== plan.active) priorCapture = undefined;
    plan = next;
    if (comparisonChanged) clearComparison();
    if (kindChanged) renderTargets();
    if (nodeChanged) map.setSelection(plan.node, restoreFocus);
    if (previewChanged) startPreview();
    else renderControls();
  }

  function remember(next, restoreFocus) {
    if (next.kind === plan.kind && next.node === plan.node && next.action === plan.action && next.lists === plan.lists
      && next.active === plan.active && next.step === plan.step) return;
    previousPlans.push(plan);
    if (previousPlans.length > 32) previousPlans.shift();
    setPlan(next, restoreFocus);
  }

  function withStep(next, index) {
    const item = stepsFor(next)[index];
    if (!item) return {...next, action: '', step: -1};
    const node = baseline.index.nodes.get(item.node);
    return {...next, kind: next.kind && node ? node.kind : next.kind, node: node?.id ?? next.node, action: '', step: index};
  }

  function replaceSteps(steps, index) {
    const lists = plan.lists.map((previous, i) => i === plan.active ? steps : previous);
    remember(withStep({...plan, lists}, index));
  }

  function moveStep(from, to) {
    const focused = document.activeElement?.dataset.timelineControl;
    const steps = [...stepsFor()];
    const [item] = steps.splice(from, 1);
    steps.splice(to, 0, item);
    replaceSteps(steps, to);
    if (focused) {
      const action = to < from ? 'up' : 'down';
      const next = stepList.querySelector(`[data-timeline-control="${action}-${to}"]:enabled`)
        ?? stepList.querySelector('[aria-current="step"]');
      next?.focus({preventScroll: true});
    }
  }

  function removeStep(index) {
    const steps = stepsFor().filter((_, position) => position !== index);
    replaceSteps(steps, Math.min(steps.length - 1, index));
  }

  function installBaseline(preferred) {
    if (!latest || rebasing) return;
    stopRequest();
    priorCapture = displayedPreview;
    baseline = latest;
    baselineFacts = currentSnapshotFacts(baseline.facts, storageChanging);
    scheduleEvidenceCheck();
    conflicted = false;
    previousPlans = [];
    clearComparison();
    candidates = [...baseline.index.nodes.values()].filter(node => supportedKinds.has(node.kind)).sort(compareNodes);
    targetLabels = componentOptionLabels(candidates);
    const kinds = new Set(candidates.map(node => node.kind));
    const options = [...kinds].map(kind => new Option(kindLabel(kind), kind));
    options.sort((a, b) => a.text.localeCompare(b.text, locale));
    resourceType.replaceChildren(new Option(t('All types'), ''), ...options);
    const next = planForKind(kinds.has(plan.kind) ? plan.kind : '', preferred);
    plan = plan.step >= 0 ? withStep(next, plan.step) : next;
    renderTargets();
    showCapture();
    map.setSnapshot(baseline.graph, baseline.index, baselineFacts);
    map.setSelection(plan.node);
    startPreview();
  }

  function chooseTarget(id, restoreFocus) {
    const node = baseline?.index.nodes.get(id);
    if (!supportedKinds.has(node?.kind) || id === plan.node) return;
    remember({...plan, kind: plan.kind ? node.kind : '', node: id, action: '', step: -1}, restoreFocus);
  }

  function restoreControlFocus(control) {
    if ((control.hidden || control.disabled) && !find('panel').hidden
      && [control, document.body].includes(document.activeElement)) {
      const selected = actionButtons.get(plan.action);
      (selected && !selected.disabled ? selected : target).focus({preventScroll: true});
    }
  }

  for (const [key, action] of Object.entries(operations)) {
    const control = element('button', t(action.label), 'secondary');
    control.type = 'button';
    control.dataset.plannerAction = key;
    control.hidden = true;
    control.addEventListener('click', () => {
      if (control.disabled) return;
      remember({...plan, step: -1, action: plan.step < 0 && plan.action === key ? '' : key});
    });
    actions.append(control);
    actionButtons.set(key, control);
  }
  resourceType.addEventListener('change', () => remember(planForKind(resourceType.value, plan.node)));
  target.addEventListener('change', () => chooseTarget(target.value));
  addStep.addEventListener('click', () => {
    if (addStep.disabled) return;
    const steps = [...stepsFor(), activeOperation()];
    replaceSteps(steps, steps.length - 1);
    stepList.querySelector('[aria-current="step"]:enabled')?.focus({preventScroll: true});
  });
  fork.addEventListener('click', () => {
    if (fork.disabled || fork.hidden) return;
    const steps = stepsFor();
    remember(withStep({...plan, lists: [steps, steps], active: 1}, plan.step >= 0 ? plan.step : steps.length - 1));
    planButtons[1].focus({preventScroll: true});
  });
  for (const [i, control] of planButtons.entries()) {
    control.addEventListener('click', () => {
      if (control.disabled || control.closest('[hidden]') || i === plan.active) return;
      setPlan(withStep({...plan, active: i}, plan.lists[i].length - 1));
    });
  }
  discardB.addEventListener('click', () => {
    if (discardB.disabled || variants.hidden) return;
    remember(withStep({...plan, lists: [plan.lists[0]], active: 0}, plan.lists[0].length - 1));
    (fork.hidden ? target : fork).focus({preventScroll: true});
  });
  undo.addEventListener('click', () => {
    if (!previousPlans.length) return;
    detail?.event('planner_undo');
    setPlan(previousPlans.pop());
    restoreControlFocus(undo);
  });
  reset.addEventListener('click', () => {
    detail?.event('planner_reset');
    previousPlans = [];
    const lists = plan.lists.map((items, i) => i === plan.active ? [] : items);
    setPlan({...plan, lists, action: '', step: -1});
    restoreControlFocus(reset);
  });
  retry.addEventListener('click', () => {
    detail?.event('planner_retry');
    startPreview();
    restoreControlFocus(retry);
  });
  rebase.addEventListener('click', async () => {
    if (rebasing) return;
    detail?.event('planner_rebase');
    if (conflicted && latest?.id === baseline?.id) {
      rebasing = true;
      renderControls();
      const reloaded = await reloadSnapshot();
      rebasing = false;
      if (!reloaded || latest?.id === baseline?.id) {
        renderControls();
        status.textContent = t('Could not load the latest snapshot for this plan.');
        detail?.event('planner_rebase_failed');
        return;
      }
    }
    installBaseline(plan.node);
    restoreControlFocus(rebase);
  });

  function open(preferred) {
    if (map) {
      // A preview can finish while the tab is hidden. Measure labels again when visible.
      map.setSelection(plan.node);
      return;
    }
    find('map').replaceChildren(workspace);
    map = createDependencyMap(workspace, {
      idPrefix: 'planner-', selectComponent: chooseTarget, containerIconURL,
      detail, recheckEvidence,
      canFocusComponent: node => supportedKinds.has(node.kind),
      focusLabel: t('Choose for simulation'),
      pdf: {
        title: t('Maintenance Planner'),
        filename: 'impactguard-planner.pdf',
        brief: exportBrief,
        facts: () => [
          {label: t('Preview status'), value: status.textContent === t('Simulation updated.') ? '' : status.textContent},
          {label: t('Active plan'), value: plan.lists.length > 1 ? planButtons[plan.active].textContent : ''},
        ],
        sections: [{element: timeline, when: () => stepList.children.length > 0},
          {element: summary, title: t('Simulation results'), when: () => displayedPreview && !evidencePending(displayedPreview)},
          {element: preflight}, {element: comparison, when: () => !displayedPreview}],
      },
    });
    if (latest) installBaseline(preferred);
    else {
      status.textContent = t('Waiting for snapshot');
      publishDiagnostics('awaiting_capture');
    }
  }

  function scheduleEvidenceCheck() {
    clearTimeout(evidenceTimer);
    const expiration = baselineFacts.nextExpiry;
    if (Number.isFinite(expiration)) {
      evidenceTimer = setTimeout(refreshBaselineEvidence, Math.max(50, expiration - Date.now()));
    }
  }

  function refreshBaselineEvidence() {
    if (!map || !baseline) return;
    const facts = currentSnapshotFacts(baseline.facts, storageChanging);
    const changed = snapshotEvidenceChanged(baselineFacts, facts);
    const justFenced = facts.storageChanging && !baselineFacts.storageChanging;
    baselineFacts = facts;
    scheduleEvidenceCheck();
    if (!changed) return;
    map.setFacts(facts);
    showCapture();
    const keepComparison = justFenced && comparisonData?.some(value => value.storage_changing === true);
    if ((comparisonData || comparisonRequest) && !keepComparison) clearComparison();
    const operation = activeOperation();
    const usesStorage = operation && (storageActions.has(operation.action) || stepsFor().some(step => storageActions.has(step.action)));
    if (usesStorage && !hasNewSnapshot() && !(justFenced && sourcePreview?.storage_changing === true)) {
      publishDiagnostics(diagnosticStatus, undefined, true);
      startPreview();
    } else if (usesStorage && sourcePreview) {
      publishDiagnostics(diagnosticStatus, showPreview(sourcePreview));
    } else {
      publishDiagnostics();
    }
  }

  function setLatest(graph, index, facts, changing = false) {
    storageChanging = changing;
    const id = graph.snapshot_id;
    if (!id || graph.origin === 'unavailable') {
      if (map && !baseline) {
        status.textContent = t('No captured containers, pools or disks are available to simulate.');
        publishDiagnostics('no_target');
      }
      return;
    }
    const latestID = latest?.id;
    latest = {id, graph, index, facts};
    if (!map) return;
    if (!baseline) installBaseline();
    else {
      if (baseline.id === id) baseline = latest;
      else if (id !== latestID) showSnapshotChange();
      refreshBaselineEvidence();
    }
  }

  function canSelectTarget(id) {
    return !rebasing && supportedKinds.has((baseline ?? latest)?.index.nodes.get(id)?.kind)
      && (!baseline || !hasNewSnapshot());
  }

  function selectTarget(id) {
    if (!canSelectTarget(id)) return;
    chooseTarget(id);
    target.focus();
  }

  return {open, setLatest, canSelectTarget, selectTarget};
}
