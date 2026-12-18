import {
  captureStateLabel, currentSnapshotFacts, filterNodes, indexGraph, isStorageEvidenceSource, routeURL, scenarioAllowed,
  snapshotEvidenceChanged, snapshotFacts,
} from './explorer.js';
import {element, kindLabel, renderReport} from './presentation.js';
import {bindWorkspaceTabs, createDiagnostics} from './diagnostics.js';
import {createDependencyMap} from './map.js';
import {createPlanner} from './planner.js';
import {impactPDFBrief} from './pdf-brief.js';
import {createSnapshotComparison} from './comparison.js';
import {createFindings} from './findings.js';
import {createResultFilters} from './result-filters.js';
import {msg, number, p, t} from './i18n.js';
import {watchNativeActivity} from './native-activity.js';
import {createStorageCoverageDetails} from './storage-coverage-details.js';
import {createDockerTemplateIssues} from './docker-template-issues.js';
import {componentOptionLabels, displayGraph} from './resource-identity.js';
import {exactEdgeIndex, groupConnections, liveNetworkIDs} from './map-model.js';

const historyCopyWarning = msg('Inventory refreshed. The history copy could not be saved.');
const savedTemplatePrompt = msg('Saved templates are available for configuration review.');
const defaultRefreshRetrySeconds = 15;
const snapshotStatusRetryMilliseconds = 5_000;
const activitySources = new Map([
  ['mover', t('Mover')], ['storage', t('Storage paths')], ['hardware', t('Hardware')],
  ['docker', t('Docker')], ['libvirt', t('VM definitions')], ['network', t('Networks')],
  ['configuration', t('Configuration')], ['array-log', t('Array log signal')], ['storage-log', t('Storage log signal')],
]);

const root = document.getElementById('impactguard-app');
const elements = Object.fromEntries(Object.entries({
  mode: 'mode', refresh: 'refresh', search: 'node-search', kind: 'kind-filter',
  component: 'component', scenario: 'scenario', run: 'run', nodeCount: 'node-count', edgeCount: 'edge-count',
  observedCount: 'observed-count', inferredCount: 'inferred-count', refreshStatus: 'refresh-status', activityStatus: 'native-activity-status',
  results: 'impact-results', resultsStatus: 'results-status',
  resultsContent: 'results-content', selectedBadge: 'selected-badge', risk: 'risk',
}).map(([name, id]) => [name, root.querySelector(`#${id}`)]));

const state = {
  graph: null, index: null, display: null, selected: '', snapshotID: '', legacyIncomplete: true, snapshotRequest: null, analysisRequest: null, updateAffected: null,
  captureFacts: null, facts: null, storageChanging: false, awaitingStorageStatus: false,
  statusRequest: null, retryStatusAt: 0, storageFenceRevision: 0,
};
let refreshNoticeTimer;
let evidenceTimer;
const diagnostics = createDiagnostics(root, async signal => {
  try {
    return (await fetchJSON(apiURL('diagnostics', {workspace: 1}), {signal}, 'diagnostics')).value;
  } catch (error) {
    if (error.status !== 400) throw error;
    return (await fetchJSON(apiURL('diagnostics'), {signal}, 'diagnostics')).value;
  }
}, refreshEvidence, storageEvidencePending);
const showStorageCoverageDetails = createStorageCoverageDetails(root, openMapComponent);
const showDockerTemplateIssues = createDockerTemplateIssues(root);
const {detail} = diagnostics;
const containerIconURL = root.dataset.apiGateway ? name => apiURL('container-icon', {name}) : null;
const planner = createPlanner(root, {
  request: (parameters, signal) => fetchJSON(apiURL('planner', parameters), {signal}, 'planner'),
  storageFenced: snapshotID => fenceStorageEvidence(snapshotID),
  reloadSnapshot: () => loadSnapshot({keepPreviousReport: true}),
  recheckEvidence: root.dataset.apiGateway && root.dataset.csrfToken ? recheckPlannerPath : undefined,
  containerIconURL,
  detail,
});
const dependencyMap = createDependencyMap(root, {
  selectComponent: chooseFromGraph,
  containerIconURL,
  detail,
  pdf: {
    title: t('Dependency Map'),
    filename: 'impactguard-dependency-map.pdf',
    brief: ({report, isHidden}) => impactPDFBrief(report, isHidden),
    facts: () => [{label: t('Scenario'), value: elements.scenario.selectedOptions[0]?.textContent}],
    sections: [{element: elements.results, when: () => elements.resultsContent.childElementCount > 0}],
  },
});
const resultFilters = createResultFilters(root.querySelector('#result-filters'), (isHidden, rules) => {
  detail.event('result_exclusions_changed');
  detail.resultExclusions(rules);
  dependencyMap.setResultExclusions(isHidden);
  state.updateAffected?.(isHidden);
});
detail.resultExclusions(resultFilters.rules);
if (resultFilters.isHidden) dependencyMap.setResultExclusions(resultFilters.isHidden);
const comparison = createSnapshotComparison(root, {
  request: async (route, parameters, signal) => (await fetchJSON(apiURL(route, parameters), {signal}, route)).value,
  detail,
  selectComponent: {
    available: id => state.index?.nodes.has(currentComponentID(id)),
    open: openMapComponent,
    canPlan: canPlanCurrentComponent,
    plan: openPlannerComponent,
  },
});
const findings = createFindings(root, {openComponent: openMapComponent});
bindWorkspaceTabs(root, {
  'explorer-tab': () => {
    detail.workspace('dependency_map');
    dependencyMap.setSelection(state.selected);
  },
  'planner-tab': () => {
    detail.workspace('planner');
    planner.open(state.selected);
  },
  'history-tab': () => {
    detail.workspace('history');
    comparison.open();
  },
  'findings-tab': () => {
    detail.workspace('findings');
    refreshEvidence();
    findings.open();
  },
  'diagnostics-tab': () => {
    detail.workspace('diagnostics');
    refreshEvidence();
    diagnostics.open();
  },
}, {'history-tab': () => comparison.close()});

function apiURL(route, parameters) {
  return routeURL(location.href, root.dataset.apiGateway, route, parameters);
}

async function fetchJSON(url, options, operation) {
  const started = performance.now();
  let outcome = 'network_error';
  let httpStatus;
  try {
    const response = await fetch(url, {
      credentials: 'same-origin', cache: 'no-store', headers: {Accept: 'application/json'}, ...options,
    });
    httpStatus = response.status;
    outcome = 'http_error';
    if (!response.ok) {
      const error = new Error('ImpactGuard API request failed.');
      error.status = response.status;
      if (operation === 'refresh' && response.status === 429) {
        const seconds = Number(response.headers.get('Retry-After'));
        error.noticeDuration = 1000 * (Number.isSafeInteger(seconds) && seconds > 0 ? Math.min(seconds, 60) : defaultRefreshRetrySeconds);
      }
      if (operation === 'planner-recheck' || (operation === 'diagnostics' && response.status === 503)) {
        const failure = await response.json().catch(() => null);
        error.code = failure?.code;
      }
      throw error;
    }
    outcome = 'invalid_response';
    const body = await response.json();
    const value = body?.data ?? body;
    const captureRequest = operation === 'refresh' || operation === 'planner-recheck';
    if (captureRequest && value?.status !== 'ok') throw new Error('Unexpected refresh response.');
    outcome = captureRequest && typeof value?.warning === 'string' && value.warning.trim() ? 'warning' : 'ok';
    return {value, snapshotID: response.headers.get('X-ImpactGuard-Snapshot-ID')};
  } catch (error) {
    if (error.name === 'TimeoutError') outcome = 'timed_out';
    else if (error.name === 'AbortError') outcome = 'aborted';
    throw error;
  } finally {
    const duration = performance.now() - started;
    detail.request(operation, outcome, duration, httpStatus);
    diagnostics.record(operation, outcome, duration, httpStatus);
  }
}

async function recheckPlannerPath(node, snapshot) {
  if (state.snapshotID !== snapshot) return t('A newer snapshot is available. Use it to continue this plan.');
  try {
    const options = {
      method: 'POST', body: new URLSearchParams({csrf_token: root.dataset.csrfToken}), signal: AbortSignal.timeout(45_000),
    };
    await fetchJSON(apiURL('planner-recheck', {node, snapshot}), options, 'planner-recheck');
    if (!await loadSnapshot({keepPreviousReport: true})) {
      return t('The recheck finished. Reload the snapshot to review the result.');
    }
    return t('Path recheck finished. Use the latest snapshot to see what changed.');
  } catch (error) {
    if (error.code === 'snapshot_changed') {
      await loadSnapshot({keepPreviousReport: true});
      return t('A newer snapshot is available. Use it to continue this plan.');
    }
    if (error.code === 'storage_changing') return t('Storage or Mover activity prevented verification. Try again after it finishes.');
    if (error.code === 'placement_unavailable') return t('The recheck could not verify file placement for this path.');
    if (error.status === 429) return t('Inventory refresh is busy or rate-limited. Try again shortly.');
    if (error.status === 401 || error.status === 403) return t('Sign in to Unraid and reload this page before retrying.');
    return t('Could not recheck this path. The plan still uses the previous evidence.');
  }
}

function reportStatus(text, visuallyHidden = false) {
  elements.resultsStatus.textContent = text;
  elements.resultsStatus.hidden = !text;
  elements.resultsStatus.classList.toggle('sr-only', visuallyHidden);
}

function resetReport(text) {
  state.analysisRequest?.abort();
  state.analysisRequest = null;
  diagnostics.setScenario(null);
  elements.results.removeAttribute('aria-busy');
  elements.selectedBadge.hidden = true;
  elements.selectedBadge.textContent = '';
  elements.risk.className = 'risk risk-muted';
  elements.risk.textContent = t('Awaiting analysis');
  elements.resultsContent.replaceChildren();
  state.updateAffected = null;
  dependencyMap.setReport(null);
  reportStatus(text);
  const node = state.index?.nodes.get(state.selected);
  elements.run.disabled = !node || !scenarioAllowed(node.kind, elements.scenario.value);
}

function syncSelection(force = false, restoreFocus) {
  const node = state.index?.nodes.get(elements.component.value);
  const previous = state.selected;
  state.selected = node?.id ?? '';
  for (const option of elements.scenario.options) option.disabled = !node || !scenarioAllowed(node.kind, option.value);
  elements.scenario.disabled = !node || [...elements.scenario.options].every(option => option.disabled);
  if (node && elements.scenario.selectedOptions[0]?.disabled) elements.scenario.value = 'failure';
  if (force || previous !== state.selected) {
    resetReport(node?.kind === 'docker_template' ? t(savedTemplatePrompt)
      : node ? t('Run an impact analysis for the selected component.') : t('No component is available to analyze.'));
  }
  dependencyMap.setSelection(state.selected, restoreFocus);
  detail.selection({resourceFilter: elements.kind.value, searchActive: Boolean(elements.search.value.trim()),
    choices: elements.component.value ? elements.component.options.length : 0, scenario: elements.scenario.value});
}

function updateOptions(preferred = state.selected, restoreFocus) {
  const options = filterNodes(state.display?.graph.nodes ?? [], elements.search.value, elements.kind.value, state.display?.labels);
  preferred = state.display?.aliases.get(preferred) ?? preferred;
  elements.component.replaceChildren();
  for (const node of options) {
    const option = element('option', state.display.labels.get(node.id));
    option.dir = 'auto';
    option.value = node.id;
    elements.component.append(option);
  }
  if (!options.length) elements.component.append(element('option', state.graph?.nodes.length ? t('No matching components') : t('No available components')));
  if (options.some(node => node.id === preferred)) elements.component.value = preferred;
  elements.component.disabled = !options.length;
  syncSelection(false, restoreFocus);
}

function chooseFromGraph(id, restoreFocus) {
  elements.search.value = '';
  elements.kind.value = '';
  updateOptions(id, restoreFocus);
}

function currentComponentID(id) {
  return state.display?.aliases.get(id) ?? id;
}

function canPlanCurrentComponent(id) {
  const current = currentComponentID(id);
  return state.index?.nodes.has(current) && planner.canSelectTarget(current);
}

function openPlannerComponent(id) {
  if (!canPlanCurrentComponent(id)) return;
  root.querySelector('#planner-tab').click();
  planner.selectTarget(currentComponentID(id));
}

function openMapComponent(id) {
  if (!state.index?.nodes.has(currentComponentID(id))) return;
  root.querySelector('#explorer-tab').click();
  dependencyMap.focusComponent(id);
}

function summarize(graph) {
  const {nodes} = graph === state.graph ? state.index : indexGraph(graph);
  const edges = exactEdgeIndex(graph, {nodes});
  const connections = groupConnections(edges, nodes, liveNetworkIDs(edges.values(), nodes)).edges;
  elements.nodeCount.textContent = number(graph.nodes.length);
  elements.edgeCount.textContent = number(connections.length);
  elements.observedCount.textContent = number(connections.filter(([, edge]) => edge.confidence === 'observed').length);
  elements.inferredCount.textContent = number(connections.filter(([, edge]) => edge.confidence === 'inferred').length);
}

function updateSnapshotFacts(facts) {
  state.facts = facts;
  state.legacyIncomplete = !facts.isDemo && (facts.captureState !== 'fresh' || facts.coverageState !== 'complete');
  elements.mode.textContent = facts.isDemo ? t('Synthetic demo')
    : facts.captureState === 'stale' ? captureStateLabel(facts.captureState) : t('Read-only snapshot');
  showStorageCoverageDetails(state.graph, state.index, facts);
  findings.setSnapshot(state.graph, state.index, facts);
}

function scheduleEvidenceCheck(nextExpiry) {
  clearTimeout(evidenceTimer);
  if (Number.isFinite(nextExpiry)) evidenceTimer = setTimeout(refreshEvidence, Math.max(50, nextExpiry - Date.now()));
}

function storageEvidencePending() {
  return state.storageChanging || state.awaitingStorageStatus;
}

function fenceStorageEvidence(snapshotID, {preserveReport = false} = {}) {
  if (!state.facts || !snapshotID || snapshotID !== state.snapshotID
    || (state.facts.storageEvidenceStale && !state.statusRequest && !state.snapshotRequest)) return;
  state.storageFenceRevision++;
  if (state.statusRequest) {
    state.statusRequest.abort();
    state.statusRequest = null;
    state.retryStatusAt = 0;
  }
  state.awaitingStorageStatus = true;
  refreshEvidence({preserveReport});
  if (!state.storageChanging) void refreshSnapshotStatus(snapshotID);
}

function refreshEvidence({preserveReport = false} = {}) {
  if (!state.captureFacts) return;
  const facts = currentSnapshotFacts(state.captureFacts, storageEvidencePending());
  scheduleEvidenceCheck(facts.nextExpiry);
  if (snapshotEvidenceChanged(state.facts, facts)) {
    const hadAnalysis = !preserveReport && (state.analysisRequest || state.updateAffected);
    if (hadAnalysis) resetReport(t('Run an impact analysis for the selected component.'));
    updateSnapshotFacts(facts);
    dependencyMap.setFacts(facts);
    diagnostics.inventoryChanged();
    if (hadAnalysis && !state.snapshotRequest) void analyze();
  }
  planner.setLatest(state.graph, state.index, state.captureFacts, storageEvidencePending());
}

function matchesStorageStatus(status, graph, snapshotID) {
  if (status?.snapshot_id !== snapshotID || !Array.isArray(status.coverage)) return false;
  return !Array.isArray(graph.coverage) || graph.coverage.every(source =>
    !isStorageEvidenceSource(source.source) || status.coverage.some(row => row?.source === source.source));
}

async function refreshSnapshotStatus(snapshotID) {
  if (state.statusRequest || Date.now() < state.retryStatusAt) return;
  const controller = new AbortController();
  state.statusRequest = controller;
  state.retryStatusAt = Date.now() + snapshotStatusRetryMilliseconds;
  const timer = setTimeout(() => controller.abort(), 10_000);
  try {
    const {value, snapshotID: header} = await fetchJSON(apiURL('status'), {signal: controller.signal}, 'status');
    if (state.statusRequest !== controller || state.snapshotID !== snapshotID || state.storageChanging
        || (header && header !== snapshotID) || !matchesStorageStatus(value, state.graph, snapshotID)) return;
    state.captureFacts = snapshotFacts(state.graph, value);
    state.awaitingStorageStatus = value.storage_changing === true;
    refreshEvidence();
  } catch {
    // Keep the last assessment until the gateway can verify the same capture.
  } finally {
    clearTimeout(timer);
    if (state.statusRequest === controller) state.statusRequest = null;
  }
}

function installGraph(graph, status, snapshotID, storageFenceAtRequest) {
  if (!graph || (graph.nodes !== null && !Array.isArray(graph.nodes)) || (graph.edges !== null && !Array.isArray(graph.edges))) {
    detail.validation('graph', 'invalid_response');
    diagnostics.record('graph', 'invalid_response');
    throw new Error('Unexpected graph response.');
  }
  if (snapshotID && graph.snapshot_id && snapshotID !== graph.snapshot_id) {
    detail.validation('graph', 'snapshot_changed');
    throw new Error('Unexpected capture identifier.');
  }
  graph = {...graph, nodes: graph.nodes ?? [], edges: graph.edges ?? [], snapshot_id: snapshotID ?? graph.snapshot_id};
  const captureChanged = state.snapshotID !== (graph.snapshot_id ?? '');
  if (!state.captureFacts || captureChanged || storageFenceAtRequest === state.storageFenceRevision) {
    state.statusRequest?.abort();
    state.statusRequest = null;
    state.captureFacts = snapshotFacts(graph, graph.snapshot_id ? status : null);
    if (root.dataset.activityEnabled === 'true' || state.awaitingStorageStatus) {
      state.awaitingStorageStatus = state.storageChanging || status?.storage_changing === true
        || !matchesStorageStatus(status, graph, graph.snapshot_id);
    }
  }
  const facts = currentSnapshotFacts(state.captureFacts, storageEvidencePending());
  const evidenceChanged = snapshotEvidenceChanged(state.facts, facts);
  state.graph = graph;
  state.index = indexGraph(graph);
  state.display = displayGraph(graph);
  state.display.labels = componentOptionLabels(state.display.graph.nodes);
  state.snapshotID = graph.snapshot_id ?? '';
  updateSnapshotFacts(facts);
  scheduleEvidenceCheck(facts.nextExpiry);
  summarize(state.display.graph);
  showRefreshNotice('');
  dependencyMap.setSnapshot(graph, state.index, facts);
  planner.setLatest(graph, state.index, state.captureFacts, storageEvidencePending());
  showDockerTemplateIssues(graph.coverage);

  const kindBefore = elements.kind.value;
  const kinds = [...new Set(state.display.graph.nodes.map(node => node.kind))].sort();
  resultFilters.setKinds(kinds);
  elements.kind.replaceChildren(new Option(t('All types'), ''));
  for (const kind of kinds) {
    elements.kind.append(new Option(kindLabel(kind), kind));
  }
  if ([...elements.kind.options].some(option => option.value === kindBefore)) elements.kind.value = kindBefore;
  elements.kind.disabled = graph.nodes.length === 0;
  elements.search.disabled = graph.nodes.length === 0;
  const starterSelection = facts.isDemo && state.index.nodes.has('pool:cache_apps') ? 'pool:cache_apps' : '';
  updateOptions(state.selected || starterSelection);
  if (captureChanged || evidenceChanged) diagnostics.inventoryChanged();
  void comparison.inventoryChanged();
}

async function analyze() {
  const id = state.selected;
  const node = state.index?.nodes.get(id);
  if (!node || !scenarioAllowed(node.kind, elements.scenario.value)) return;
  state.analysisRequest?.abort();
  const request = new AbortController();
  state.analysisRequest = request;
  dependencyMap.setReport(null);
  diagnostics.setScenario(null);
  elements.run.disabled = true;
  elements.results.setAttribute('aria-busy', 'true');
  reportStatus(t('Analyzing dependencies…'));
  const timer = setTimeout(() => request.abort(new DOMException('Analysis timed out', 'TimeoutError')), 15_000);
  try {
    const {value: report, snapshotID} = await fetchJSON(apiURL('impact', {node: id, scenario: elements.scenario.value}), {signal: request.signal}, 'impact');
    if (state.analysisRequest !== request) return;
    if (state.snapshotID && [snapshotID, report?.snapshot_id].some(value => value && value !== state.snapshotID)) {
      detail.validation('impact', 'snapshot_changed');
      diagnostics.record('impact', 'snapshot_changed');
      resetReport(t('The snapshot changed during analysis. Reload the page or refresh the snapshot to review updated results.'));
      return;
    }
    if (report?.selected?.id !== id || (report.scenario && report.scenario !== elements.scenario.value)) {
      detail.validation('impact', 'invalid_response');
      throw new TypeError('Unexpected impact selection');
    }
    const sameCapture = state.snapshotID && [snapshotID, report.snapshot_id].includes(state.snapshotID);
    if (report.freshness === 'stale' || report.freshness === 'unknown') state.legacyIncomplete = true;
    const captureFreshness = state.facts.captureState === 'stale' ? 'stale' : report.capture_freshness ?? report.freshness;
    if (sameCapture) {
      // A newer assessment may detect a storage transition before the activity
      // poll arrives. Keep the evidence fence when the scenario is cleared.
      if (Array.isArray(report.coverage)
        && report.coverage.some(source => isStorageEvidenceSource(source?.source)
          && (source.stale === true || source.status === 'unavailable'))) {
        fenceStorageEvidence(state.snapshotID, {preserveReport: true});
      }
      if (captureFreshness === 'stale' || captureFreshness === 'unknown') {
        elements.mode.textContent = captureStateLabel(captureFreshness);
      } else if (captureFreshness === 'fresh') {
        elements.mode.textContent = t('Read-only snapshot');
      }
      dependencyMap.setReport(report, captureFreshness);
    }
    state.updateAffected = renderReport(elements, report, state.index.nodes, state.legacyIncomplete,
      sameCapture ? dependencyMap.focusImpact : undefined, resultFilters.isHidden);
    diagnostics.setScenario(report);
    const count = Number.isInteger(report.observed_count) && Number.isInteger(report.inferred_count)
      ? report.observed_count + report.inferred_count
      : report.impacts?.length ?? 0;
    reportStatus(p('Analysis complete. {count} potentially affected component.', 'Analysis complete. {count} potentially affected components.', count), true);
  } catch (error) {
    if (state.analysisRequest !== request) return;
    if (error.name === 'TimeoutError') {
      resetReport(t('Analysis timed out. Run it again to retry.'));
    } else if (error instanceof SyntaxError || error instanceof TypeError) {
      resetReport(t('The server returned an unexpected analysis response.'));
    } else if (error.status === 401 || error.status === 403) {
      resetReport(t('Your session may have expired. Sign in to Unraid and reload the page.'));
    } else {
      resetReport(t('The request failed. Try again or reload the snapshot.'));
    }
  } finally {
    clearTimeout(timer);
    if (state.analysisRequest === request) {
      state.analysisRequest = null;
      elements.results.removeAttribute('aria-busy');
      elements.run.disabled = !scenarioAllowed(node.kind, elements.scenario.value);
    }
  }
}

async function loadSnapshot({keepPreviousReport = false, quiet = false} = {}) {
  state.snapshotRequest?.abort();
  const request = new AbortController();
  state.snapshotRequest = request;
  const storageFenceAtRequest = state.storageFenceRevision;
  if (!keepPreviousReport) {
    resetReport(t('Loading the dependency snapshot…'));
    elements.run.disabled = true;
  }
  const timer = setTimeout(() => request.abort(new DOMException('Snapshot load timed out', 'TimeoutError')), 10_000);
  try {
    const [graph, status] = await Promise.all([
      fetchJSON(apiURL('graph'), {signal: request.signal}, 'graph'),
      fetchJSON(apiURL('status'), {signal: request.signal}, 'status').then(reply => reply.value).catch(() => null),
    ]);
    if (state.snapshotRequest !== request) return false;
    if (keepPreviousReport && graph.value?.origin === 'unavailable') {
      throw new Error('No saved snapshot is available.');
    }
    installGraph(graph.value, status, graph.snapshotID, storageFenceAtRequest);
    if (state.index.nodes.get(state.selected)?.kind === 'docker_template') resetReport(t(savedTemplatePrompt));
    else if (state.selected) {
      if (keepPreviousReport) resetReport('');
      await analyze();
    } else resetReport(t('No component is available to analyze.'));
    return true;
  } catch (error) {
    if (state.snapshotRequest !== request || quiet) return false;
    if (!state.graph) elements.mode.textContent = t('Snapshot unavailable');
    const message = state.graph
      ? t('Could not reload the snapshot. Showing the previously loaded data.')
      : t('Could not load the dependency snapshot. Reload the page to try again.');
    showRefreshNotice(message);
    if (!keepPreviousReport) resetReport(error.name === 'TimeoutError' ? t('Timed out while loading the dependency snapshot.') : message);
    return false;
  } finally {
    clearTimeout(timer);
    if (state.snapshotRequest === request) state.snapshotRequest = null;
  }
}

async function refreshSnapshot(trigger = 'automatic') {
  if (elements.refresh.disabled) return;
  elements.refresh.disabled = true;
  elements.refresh.textContent = t('Refreshing…');
  detail.capture(trigger, 'started');
  try {
    const signal = AbortSignal.timeout(45_000);
    const options = {method: 'POST', body: new URLSearchParams({csrf_token: root.dataset.csrfToken}), signal};
    const {value: result} = await fetchJSON(routeURL(location.href, root.dataset.refreshAction, 'refresh'), options, 'refresh');
    const reloaded = await loadSnapshot();
    const warn = typeof result.warning === 'string' && result.warning.trim();
    detail.capture(trigger, reloaded ? warn ? 'warning' : 'ok' : 'reload_failed');
    if (!reloaded) diagnostics.inventoryChanged();
    if (reloaded && warn) {
      const warning = result.warning === historyCopyWarning
        ? t(historyCopyWarning)
        : t('Inventory refreshed with a warning.');
      showRefreshNotice(warning);
    }
  } catch (error) {
    const beforeReload = state.snapshotID;
    if (error.status === 429) {
      detail.capture(trigger, 'busy');
      const hadSavedCapture = Boolean(state.graph && state.graph.origin !== 'unavailable');
      const reloaded = await loadSnapshot({keepPreviousReport: hadSavedCapture});
      if (beforeReload === state.snapshotID) diagnostics.inventoryChanged();
      if (reloaded && state.graph.origin !== 'unavailable') {
        showRefreshNotice(t('Inventory refresh is busy or rate-limited. Showing the latest saved capture.'), error.noticeDuration);
      } else if (reloaded || !hadSavedCapture) {
        showRefreshNotice(t('Inventory refresh is busy or rate-limited. Try again shortly.'));
      }
      return;
    }
    detail.capture(trigger, error.name === 'TimeoutError' ? 'timed_out' : 'failed');
    if (!state.graph) await loadSnapshot();
    if (beforeReload === state.snapshotID) diagnostics.inventoryChanged();
    const saved = state.graph && state.graph.origin !== 'unavailable';
    if (error.name === 'TimeoutError') {
      showRefreshNotice(t('Refresh timed out. Reload the page to check for an updated snapshot.'));
    } else {
      showRefreshNotice(saved
        ? t('Could not refresh the snapshot. Existing results still describe the previous capture.')
        : t('Could not refresh the snapshot.'));
    }
  } finally {
    elements.refresh.textContent = t('Refresh');
    elements.refresh.disabled = false;
  }
}

function showRefreshNotice(message, duration) {
  clearTimeout(refreshNoticeTimer);
  refreshNoticeTimer = undefined;
  elements.refreshStatus.textContent = message;
  elements.refreshStatus.hidden = !message;
  if (message && duration) refreshNoticeTimer = setTimeout(() => showRefreshNotice(''), duration);
}

function showNativeActivityNotice(message) {
  if (elements.activityStatus.textContent !== message) elements.activityStatus.textContent = message;
  elements.activityStatus.hidden = !message;
}

function updateNativeActivity(activity) {
  if (!activity || typeof activity !== 'object') return;
  const moverActive = activity.mover === 'active';
  const storageChanging = moverActive || activity.pending_storage === true;
  detail.activity(activity, storageChanging);
  const changes = Array.isArray(activity.changes)
    ? [...new Set(activity.changes.map(source => activitySources.get(source)).filter(Boolean))]
    : [];
  const logSignal = Array.isArray(activity.changes) && activity.changes.some(source => source === 'array-log' || source === 'storage-log');
  const minutesSinceChange = (Date.now() - Date.parse(activity.last_change_at)) / 60_000;
  const message = moverActive ? t('Mover is active. File placement needs rechecking.')
    : activity.storage_rechecking === true ? t('Storage changed. ImpactGuard is waiting for new evidence.')
      : activity.refreshing === true ? (changes.length
        ? t('Refreshing inventory for {sources}.', {sources: changes.join(' · ')})
        : t('Refreshing inventory after an Unraid change.'))
        : logSignal && minutesSinceChange >= 0 && minutesSinceChange < 1
          ? t('Unraid logged recent storage activity.') : '';
  showNativeActivityNotice(message);
  if (storageChanging && !state.storageChanging) {
    state.retryStatusAt = 0;
    state.storageFenceRevision++;
  }
  state.storageChanging = storageChanging;
  if (storageChanging) {
    state.awaitingStorageStatus = true;
    state.statusRequest?.abort();
    state.statusRequest = null;
  }
  refreshEvidence();
  const activityID = activity.snapshot_id;
  if (typeof activityID === 'string' && /^[0-9a-f]{64}$/.test(activityID) &&
      activityID !== state.snapshotID && !state.snapshotRequest && !elements.refresh.disabled) {
    detail.event('snapshot_activity_updated');
    void loadSnapshot({keepPreviousReport: true, quiet: true});
  } else if (!storageChanging && state.awaitingStorageStatus && activityID && activityID === state.snapshotID && !state.snapshotRequest) {
    void refreshSnapshotStatus(activityID);
  }
}

document.addEventListener('visibilitychange', () => {
  if (!document.hidden) refreshEvidence();
});
window.addEventListener('pageshow', refreshEvidence);
elements.search.addEventListener('input', () => updateOptions());
elements.kind.addEventListener('change', () => updateOptions());
elements.component.addEventListener('change', () => syncSelection());
elements.scenario.addEventListener('change', () => syncSelection(true));
elements.run.addEventListener('click', analyze);
if (root.dataset.refreshAction && root.dataset.csrfToken) {
  elements.refresh.hidden = false;
  elements.refresh.addEventListener('click', () => refreshSnapshot('manual'));
  if (root.dataset.activityEnabled === 'true') {
    void loadSnapshot({keepPreviousReport: true, quiet: true});
    watchNativeActivity({
      eventURL: root.dataset.refreshEvents,
      request: async signal => (await fetchJSON(apiURL('activity'), {signal}, 'activity')).value,
      update: updateNativeActivity,
      unavailable: () => showNativeActivityNotice(''),
      detail,
    });
  }
  void refreshSnapshot();
} else {
  void loadSnapshot();
}
