import {captureStateLabel, componentName, coverageStateLabel, dateText} from './explorer.js';
import {locale, msg, p, t} from './i18n.js';
import {createDependencyMap} from './map.js';
import {compareNodes} from './map-model.js';
import {element, kindLabel} from './presentation.js';

const operations = {
  stop_container: {kind: 'container', label: msg('Simulate container stop')},
  remove_container: {kind: 'container', label: msg('Simulate container removal')},
  offline_pool: {kind: 'pool', label: msg('Simulate pool offline')},
  fail_disk: {kind: 'disk', label: msg('Simulate disk failure')},
  remove_disk: {kind: 'disk', label: msg('Simulate disk removal')},
};
const supportedKinds = new Set(Object.values(operations).map(operation => operation.kind));
const storageActions = new Set(['offline_pool', 'fail_disk', 'remove_disk']);
const storageAssessments = new Map([
  ['pool_expected_available', msg('With the captured pool layout and health, the pool is expected to remain available after this member is lost.')],
  ['pool_expected_unavailable', msg('With the captured pool layout and health, losing this member is expected to make the pool unavailable.')],
  ['pool_outcome_unknown', msg('The captured pool layout or health leaves the outcome of this member loss uncertain.')],
  ['array_slot_emulated', msg('The array slot was already mounted through parity emulation at capture time.')],
]);

function cloneMap(source) {
  const map = source.cloneNode(true);
  map.querySelector('#comparison-toggle').remove();
  map.querySelector('#snapshot-comparison').remove();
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

export function createPlanner(root, {request, reloadSnapshot, containerIconURL, detail}) {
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
  const actionButtons = new Map();
  let map;
  let latest;
  let baseline;
  let candidates = [];
  let plan = {kind: '', node: '', action: ''};
  let previousPlans = [];
  let pending;
  let delay;
  let conflicted = false;
  let rebasing = false;
  let storageChanging = false;
  let diagnosticStatus = 'awaiting_capture';

  function publishDiagnostics(nextStatus = diagnosticStatus, preview) {
    diagnosticStatus = nextStatus;
    detail?.planner({
      status: nextStatus, preview, action: plan.action, resourceKind: baseline?.index.nodes.get(plan.node)?.kind,
      resourceFilter: plan.kind, choices: target.value ? target.options.length : 0, undoDepth: previousPlans.length,
      storageChanging, pin: rebasing ? 'rebasing' : conflicted ? 'conflict'
        : hasNewSnapshot() ? 'update_available' : baseline ? 'current' : 'none',
    });
  }

  function availableActions(node) {
    return Object.entries(operations).filter(([, action]) => action.kind === node?.kind);
  }

  function hasNewSnapshot() {
    return conflicted || Boolean(baseline && latest?.id !== baseline.id);
  }

  function targetsFor(kind) {
    return kind ? candidates.filter(node => node.kind === kind) : candidates;
  }

  function planForKind(kind, preferred) {
    const available = targetsFor(kind);
    const node = available.find(({id}) => id === preferred) ?? available[0];
    const action = node?.id === plan.node && operations[plan.action]?.kind === node.kind ? plan.action : '';
    return {kind, node: node?.id ?? '', action};
  }

  function renderTargets() {
    const options = targetsFor(plan.kind).map(node => {
      const option = new Option(t('{name} · {kind}', {name: componentName(node), kind: kindLabel(node.kind)}), node.id);
      option.dir = 'auto';
      return option;
    });
    target.replaceChildren(...(options.length ? options : [new Option(t('No available components'), '')]));
  }

  function renderControls() {
    const stale = hasNewSnapshot();
    const node = baseline?.index.nodes.get(plan.node);
    const supported = availableActions(node);
    resourceType.value = plan.kind;
    resourceType.disabled = !candidates.length || rebasing;
    target.value = plan.node;
    target.disabled = !node || rebasing;
    for (const [key, control] of actionButtons) {
      control.hidden = !supported.some(([action]) => action === key);
      control.disabled = stale || rebasing;
      control.setAttribute('aria-pressed', String(plan.action === key));
    }
    undo.disabled = !previousPlans.length || rebasing;
    reset.disabled = (!plan.action && !previousPlans.length) || rebasing;
    rebase.hidden = !stale;
    rebase.disabled = rebasing;
    publishDiagnostics();
  }

  function stopRequest() {
    clearTimeout(delay);
    pending?.abort();
    pending = undefined;
  }

  function showCapture(freshness = baseline.facts.captureState) {
    const time = dateText(baseline.facts.capturedAt);
    capture.textContent = [captureStateLabel(freshness),
      time ? t('Captured {time}', {time}) : t('Capture time unavailable')].filter(Boolean).join(' · ');
  }

  function showSummary(preview) {
    summary.replaceChildren();
    summary.hidden = !preview;
    if (!preview) return;
    const affected = preview.components.filter(node => ['affected', 'partial'].includes(node.state)).length;
    const uncertain = preview.components.filter(node => node.state === 'uncertain').length;
    const verified = preview.storage_verification?.filter(path => path.files_on_pool > 0).length ?? 0;
    const counts = element('div', undefined, 'planner-counts');
    counts.append(
      element('span', p('{count} potentially affected component', '{count} potentially affected components', affected)),
      element('span', p('{count} component with uncertain impact', '{count} components with uncertain impact', uncertain)),
    );
    if (preview.storage_verification?.length) {
      counts.append(element('span', p('{count} path with verified file impact', '{count} paths with verified file impact', verified)));
    }
    counts.append(element('span', coverageStateLabel(preview.report.coverage_state), 'freshness'));
    summary.append(counts);
    const legend = element('div', undefined, 'planner-legend');
    const categories = [
      ['×', 'broken', t('Simulated break')], ['!', 'affected', t('Potentially affected')], ['?', 'uncertain', t('Uncertain impact')],
    ];
    if (verified) categories.push(['◐', 'partial', t('Verified file impact')]);
    for (const [symbol, key, label] of categories) {
      const entry = element('span', undefined, 'planner-legend-item');
      entry.dataset.simulationState = key;
      const glyph = element('strong', symbol);
      glyph.setAttribute('aria-hidden', 'true');
      entry.append(glyph, element('span', label));
      legend.append(entry);
    }
    summary.append(legend);
    const storageAssessment = storageAssessments.get(preview.storage_assessment);
    if (storageAssessment) {
      summary.append(element('p', t(storageAssessment), 'planner-uncertainty'));
    }
    if (preview.storage_outcome_unknown) {
      summary.append(element('p', t('Disk redundancy, emulation and pool health are unverified. Review the affected storage paths before acting.'), 'planner-uncertainty'));
    }
    if (preview.action === 'remove_disk' && preview.report.selected.attributes?.storage_device_class !== 'pool_member') {
      summary.append(element('p', t('Disk removal assumes the array slot is unavailable after removal.'), 'planner-uncertainty'));
    }
  }

  function startPreview() {
    stopRequest();
    retry.hidden = true;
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
    if (!plan.action) {
      status.textContent = t('Choose an action to preview its impact on this snapshot.');
      publishDiagnostics('awaiting_action');
      return;
    }

    const controller = new AbortController();
    pending = controller;
    const {node, action} = plan;
    const {id} = baseline;
    status.textContent = t('Updating simulation…');
    detail?.event('planner_preview_started');
    publishDiagnostics('pending');
    delay = setTimeout(async () => {
      const timeout = setTimeout(() => controller.abort(new DOMException('Preview timed out', 'TimeoutError')), 15_000);
      let invalidResponse = false;
      try {
        const {value, snapshotID} = await request({node, action, snapshot: id}, controller.signal);
        if (pending !== controller || controller.signal.aborted) return;
        if (snapshotID !== id || value?.snapshot_id !== id || value.action !== action || value.report?.selected?.id !== node
          || !Array.isArray(value.components) || !Array.isArray(value.relationships)) {
          invalidResponse = true;
          detail?.validation('planner', 'invalid_response');
          throw new TypeError('Unexpected simulation response.');
        }
        const refreshPlacement = storageActions.has(action) && (storageChanging || value.storage_changing === true);
        const preview = refreshPlacement ? {
          ...value,
          storage_verification: undefined,
          storage_assessment: undefined,
          components: value.components.map(item => item.state === 'partial' ? {...item, state: 'uncertain'} : item),
          relationships: value.relationships.map(item => item.state === 'partial' ? {...item, state: 'uncertain'} : item),
        } : value;
        map.setSimulation({...preview, label: t(operations[action].label)});
        showCapture(preview.capture_freshness);
        showSummary(preview);
        status.textContent = refreshPlacement ? t('Storage evidence needs rechecking.') : t('Simulation updated.');
        detail?.event(refreshPlacement ? 'planner_preview_storage_recheck' : 'planner_preview_applied');
        publishDiagnostics(refreshPlacement ? 'storage_recheck' : 'ready', preview);
      } catch (error) {
        if (pending !== controller) return;
        if (error.status === 409) {
          conflicted = true;
          status.textContent = t('A newer snapshot is available. Use it to continue this plan.');
          detail?.event('planner_snapshot_changed');
          publishDiagnostics('snapshot_changed');
          renderControls();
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
    const previewChanged = nodeChanged || next.action !== plan.action;
    const kindChanged = next.kind !== plan.kind;
    plan = next;
    if (kindChanged) renderTargets();
    if (nodeChanged) map.setSelection(plan.node, restoreFocus);
    if (previewChanged) startPreview();
    else renderControls();
  }

  function remember(next, restoreFocus) {
    if (next.kind === plan.kind && next.node === plan.node && next.action === plan.action) return;
    previousPlans.push(plan);
    if (previousPlans.length > 32) previousPlans.shift();
    setPlan(next, restoreFocus);
  }

  function installBaseline(preferred) {
    if (!latest || rebasing) return;
    stopRequest();
    baseline = latest;
    conflicted = false;
    previousPlans = [];
    candidates = [...baseline.index.nodes.values()].filter(node => supportedKinds.has(node.kind)).sort(compareNodes);
    const kinds = new Set(candidates.map(node => node.kind));
    const options = [...kinds].map(kind => new Option(kindLabel(kind), kind));
    options.sort((a, b) => a.text.localeCompare(b.text, locale));
    resourceType.replaceChildren(new Option(t('All types'), ''), ...options);
    plan = planForKind(kinds.has(plan.kind) ? plan.kind : '', preferred);
    renderTargets();
    showCapture();
    map.setSnapshot(baseline.graph, baseline.index, baseline.facts);
    map.setSelection(plan.node);
    startPreview();
  }

  function chooseTarget(id, restoreFocus) {
    const node = baseline?.index.nodes.get(id);
    if (!supportedKinds.has(node?.kind) || id === plan.node) return;
    remember({kind: plan.kind ? node.kind : '', node: id, action: ''}, restoreFocus);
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
    control.addEventListener('click', () => remember({...plan, action: plan.action === key ? '' : key}));
    actions.append(control);
    actionButtons.set(key, control);
  }
  resourceType.addEventListener('change', () => remember(planForKind(resourceType.value, plan.node)));
  target.addEventListener('change', () => chooseTarget(target.value));
  undo.addEventListener('click', () => {
    if (!previousPlans.length) return;
    detail?.event('planner_undo');
    setPlan(previousPlans.pop());
    restoreControlFocus(undo);
  });
  reset.addEventListener('click', () => {
    detail?.event('planner_reset');
    previousPlans = [];
    setPlan({...plan, action: ''});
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
      detail,
      canFocusComponent: node => supportedKinds.has(node.kind),
      focusLabel: t('Choose for simulation'),
      pdf: {
        title: t('Maintenance Planner'),
        filename: 'impactguard-planner.pdf',
        facts: () => [status.textContent],
        sections: [summary],
      },
    });
    if (latest) installBaseline(preferred);
    else {
      status.textContent = t('Waiting for snapshot');
      publishDiagnostics('awaiting_capture');
    }
  }

  function setLatest(graph, index, facts) {
    const id = graph.snapshot_id;
    if (!id || graph.origin === 'unavailable') {
      if (map && !baseline) {
        status.textContent = t('No captured containers, pools or disks are available to simulate.');
        publishDiagnostics('no_target');
      }
      return;
    }
    latest = {id, graph, index, facts};
    if (!map) return;
    if (!baseline) installBaseline();
    else if (hasNewSnapshot()) {
      stopRequest();
      retry.hidden = true;
      status.textContent = t('A newer snapshot is available. Use it to continue this plan.');
      if (diagnosticStatus !== 'snapshot_changed') detail?.event('planner_snapshot_changed');
      publishDiagnostics('snapshot_changed');
      renderControls();
    } else {
      showCapture(facts.captureState);
    }
  }

  function setStorageChanging(value) {
    if (storageChanging === value) return;
    storageChanging = value;
    if (map && storageActions.has(plan.action)) startPreview();
    else if (map) publishDiagnostics();
  }

  return {open, setLatest, setStorageChanging};
}
