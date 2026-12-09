import {backendText} from './backend-text.js';
import {displayLabel, evidenceSourceLabel} from './explorer.js';
import {locale, p, t} from './i18n.js';
import {dateText, element, kindLabel} from './presentation.js';

const snapshotID = /^[0-9a-f]{64}$/u;
const changeLabels = new Map([['added', t('Added')], ['removed', t('Removed')], ['modified', t('Changed')]]);
const settingLabels = new Map([
  ['network_mode', t('Network mode')],
  ['autostart', t('Autostart')],
  ['filesystem', t('Filesystem')],
  ['storage_redundancy', t('Redundancy')],
  ['storage_primary_kind', t('Primary storage type')],
  ['storage_primary', t('Primary storage')],
  ['storage_secondary_kind', t('Secondary storage type')],
  ['storage_secondary', t('Secondary storage')],
  ['storage_mover', t('Mover direction')],
]);
const settingValues = new Map([
  ['array', t('Array')], ['pool', kindLabel('pool')], ['none', t('None')],
  ['primary_to_secondary', t('Primary to secondary')], ['secondary_to_primary', t('Secondary to primary')],
  ['enable', t('Enabled')], ['disable', t('Disabled')],
]);
const componentOrder = new Intl.Collator(locale, {numeric: true});
const mountAccessLabels = new Map([['read_only', t('Read-only mount')], ['read_write', t('Writable mount')]]);
const validID = id => typeof id === 'string' && id.length === 64 && snapshotID.test(id);
const localCount = (value, otherwise = 0) => Number.isSafeInteger(value) && value >= 0 ? value : otherwise;
const captureTime = capture => dateText(capture?.collected_at, 'medium') || t('Capture time unavailable');

export function createSnapshotComparison(root, {request, selectComponent, detail}) {
  const panel = root.querySelector('#history-panel');
  const captures = root.querySelector('#history-captures');
  const base = root.querySelector('#comparison-base');
  const target = root.querySelector('#comparison-target');
  const reload = root.querySelector('#comparison-reload');
  const status = root.querySelector('#comparison-status');
  const results = root.querySelector('#comparison-results');
  const native = Boolean(root.dataset.apiGateway);
  let open = false;
  let activeRequest;
  let activeKind;
  let refreshPending = false;
  let diagnosticState = native ? 'idle' : 'standalone';
  let unreadableCaptures = 0;
  let comparisonCounts;
  let entries = [];
  let baselineID = '';
  let targetID = '';

  function hasComparisonStatus() {
    return diagnosticState === 'ready' || diagnosticState === 'failed';
  }

  function publishDiagnostics(nextState = diagnosticState) {
    diagnosticState = nextState;
    detail?.comparison({open, state: nextState, snapshots: entries.length,
      unreadable: unreadableCaptures, ...comparisonCounts});
  }

  function updateControls() {
    base.disabled = base.options.length === 0 || activeKind === 'history';
    reload.disabled = Boolean(activeRequest) || !native;
  }

  async function perform(kind, message, operation, preserveComparison = false) {
    activeRequest?.abort();
    const current = new AbortController();
    activeRequest = current;
    activeKind = kind;
    const timer = setTimeout(() => current.abort(new DOMException('Snapshot comparison timed out', 'TimeoutError')), 12_000);
    if (!preserveComparison) {
      status.textContent = message;
      publishDiagnostics(kind === 'history' ? 'loading_history' : 'comparing');
    }
    panel.setAttribute('aria-busy', 'true');
    updateControls();
    try {
      const value = await operation(current.signal);
      if (activeRequest !== current) return;
      current.signal.throwIfAborted();
      return value;
    } catch (error) {
      if (activeRequest === current) {
        detail?.event(kind === 'history' ? 'history_failed' : 'comparison_failed');
        if (!preserveComparison) {
          results.replaceChildren();
          comparisonCounts = undefined;
          publishDiagnostics(kind === 'history' ? 'history_failed' : 'failed');
          status.textContent = error.status === 401 || error.status === 403 ? t('Sign in to Unraid again to access snapshot history.')
            : error.status === 404 ? t('Snapshot history or one of the selected captures is unavailable. Reload the history.')
            : t('Could not load saved snapshot data. Reload the history to try again.');
        }
      }
    } finally {
      clearTimeout(timer);
      if (activeRequest === current) {
        activeRequest = undefined;
        activeKind = undefined;
        panel.removeAttribute('aria-busy');
        updateControls();
      }
    }
  }

  function renderCaptures() {
    const previousFocus = captures.contains(document.activeElement) ? document.activeElement.dataset.historyCapture : '';
    let restoreFocus;
    const controls = entries.map((entry, index) => {
      const button = element('button', undefined, 'history-capture');
      button.type = 'button';
      button.dataset.historyCapture = entry.id;
      button.disabled = index === entries.length - 1;
      button.setAttribute('aria-pressed', String(entry.id === targetID));
      const when = element('strong', captureTime(entry));
      const coverage = element('span', entry.incomplete ? t('Partial coverage') : t('Complete coverage'), 'history-meta');
      button.append(when, coverage);
      if (button.disabled) button.append(element('span', t('Baseline only'), 'history-meta'));
      button.addEventListener('click', () => {
        if (!open || targetID === entry.id) return;
        targetID = entry.id;
        baselineID = entries[index + 1].id;
        renderCaptures();
        void compareSelected();
      });
      if (entry.id === previousFocus && !button.disabled) restoreFocus = button;
      return button;
    });
    if (unreadableCaptures) {
      controls.push(element('p', p('{count} stored capture could not be read.',
        '{count} stored captures could not be read.', unreadableCaptures), 'history-meta history-capture-warning'));
    }
    captures.replaceChildren(...controls);
    restoreFocus?.focus({preventScroll: true});
    const selected = entries.findIndex(entry => entry.id === targetID);
    const options = selected < 0 ? [] : entries.slice(selected + 1);
    base.replaceChildren(...options.map(entry => new Option(t('{date} · {coverage}', {
      date: captureTime(entry), coverage: entry.incomplete ? t('Partial coverage') : t('Complete coverage'),
    }), entry.id)));
    base.value = baselineID;
    target.textContent = selected >= 0 ? captureTime(entries[selected]) : '—';
    updateControls();
  }

  async function loadHistory({preserve = false} = {}) {
    if (!open || !native) return;
    const listing = await perform('history', t('Loading saved snapshots…'), async signal => {
      const value = await request('history', {}, signal);
      if (!Array.isArray(value?.snapshots)) {
        detail?.validation('history', 'invalid_response');
        throw new Error('Invalid snapshot listing');
      }
      return value;
    }, preserve);
    if (!open || !listing) return flushPending();
    const oldBaseline = baselineID;
    const oldTarget = targetID;
    entries = [...new Map(listing.snapshots.slice(0, 256)
      .filter(entry => validID(entry?.id)).map(entry => [entry.id, entry])).values()];
    unreadableCaptures = localCount(listing.unavailable);
    const previousTarget = entries.findIndex(entry => entry.id === oldTarget);
    const selected = previousTarget >= 0 && (entries.length === 1 || previousTarget < entries.length - 1) ? previousTarget : 0;
    targetID = entries[selected]?.id ?? '';
    const older = entries.slice(selected + 1);
    baselineID = older.some(entry => entry.id === oldBaseline) ? oldBaseline : older[0]?.id ?? '';
    const samePair = oldBaseline === baselineID && oldTarget === targetID;
    renderCaptures();
    detail?.event('history_loaded');
    if (!baselineID) {
      results.replaceChildren();
      comparisonCounts = undefined;
      status.textContent = entries.length ? t('Compare two captures after this server has saved enough snapshot history.')
        : t('No saved captures are available for this boot.');
      publishDiagnostics('history_ready');
      return flushPending();
    }
    if (preserve && samePair && hasComparisonStatus()) {
      publishDiagnostics();
      return flushPending();
    }
    return compareSelected();
  }

  function resource(report, id) {
    const resources = report.resource_names;
    return resources && Object.hasOwn(resources, id) ? resources[id] : undefined;
  }

  function resourceName(report, id) {
    const name = resource(report, id)?.name;
    return typeof name === 'string' && name ? name : t('Component details unavailable');
  }

  function changeTitle(report, change) {
    return typeof change.relation === 'string'
      ? t('{relationship} · {component}', {relationship: kindLabel(change.relation), component: resourceName(report, change.to)})
      : t('Component configuration');
  }

  function renderVersion(report, change, side, capture) {
    const before = side === 'before';
    const version = change[side];
    const relationship = typeof change.relation === 'string';
    const box = element('section', undefined, 'history-version');
    box.append(element('h4', before ? t('Before · {date}', {date: captureTime(capture)})
      : t('After · {date}', {date: captureTime(capture)})));
    if ((before && change.change === 'added') || (!before && change.change === 'removed')) {
      box.append(element('p', t('Not present in this capture.'), 'history-meta'));
      return box;
    }
    if (relationship) {
      const from = typeof version?.from_name === 'string' && version.from_name ? version.from_name : resourceName(report, change.from);
      const to = typeof version?.to_name === 'string' && version.to_name ? version.to_name : resourceName(report, change.to);
      box.append(element('p', t('{from} → {to}', {from, to})));
      const observations = Array.isArray(version?.observations) ? version.observations.slice(0, 4) : [];
      if (observations.length) {
        const list = element('ul', undefined, 'history-observations');
        for (const observation of observations) {
          if (typeof observation?.source !== 'string') continue;
          const source = evidenceSourceLabel(observation.source);
          const time = dateText(observation.observed_at);
          const access = mountAccessLabels.get(observation.mount_access);
          const label = time ? t('{source} · {date}', {source, date: time}) : source;
          const row = element('li', label);
          if (access) row.append(element('strong', access, 'history-mount-access'));
          list.append(row);
        }
        box.append(list);
      }
    } else if (version && typeof version.name === 'string') {
      box.append(element('bdi', version.name));
      const settings = element('dl', undefined, 'history-settings');
      for (const [key, label] of settingLabels) {
        const value = version.settings?.[key];
        if (typeof value !== 'string' || !value) continue;
        const pair = element('div');
        const labelValue = ['autostart', 'storage_primary_kind', 'storage_secondary_kind', 'storage_mover'].includes(key)
          ? settingValues.get(value) ?? value : value;
        pair.append(element('dt', label), element('dd', labelValue));
        settings.append(pair);
      }
      if (settings.childElementCount) box.append(settings);
    } else {
      box.append(element('p', t('Details unavailable for this capture.'), 'history-meta'));
    }
    return box;
  }

  function renderActions(id) {
    const actions = element('div', undefined, 'history-actions');
    for (const [key, label, available, launch] of [
      ['map', t('Open in Dependency Map'), selectComponent.available, selectComponent.open],
      ['planner', t('Preview in Planner'), selectComponent.canPlan, selectComponent.plan],
    ]) {
      if (!available?.(id) || typeof launch !== 'function') continue;
      const button = element('button', label, 'secondary history-open-' + key);
      button.type = 'button';
      button.addEventListener('click', () => {
        if (available(id)) launch(id);
        else status.textContent = t('This component is unavailable in the current dependency map.');
      });
      actions.append(button);
    }
    return actions;
  }

  function renderChanges(report, pair) {
    const components = p('{count} component change', '{count} component changes',
      localCount(report.resource_change_count, report.resources.length));
    const relationships = p('{count} relationship change', '{count} relationship changes',
      localCount(report.dependency_change_count, report.dependencies.length));
    const sections = [element('p', t('{components} · {relationships}', {components, relationships}), 'history-result-count')];
    for (const warning of Array.isArray(report.warnings) ? report.warnings : []) {
      if (typeof warning === 'string') sections.push(element('p', backendText(warning), 'state-notice history-warning'));
    }
    const suppressed = localCount(report.suppressed_removed_resources) + localCount(report.suppressed_removed_dependencies);
    if (suppressed > 0) sections.push(element('p', p('{count} previously captured item could not be confirmed as removed.',
      '{count} previously captured items could not be confirmed as removed.', suppressed), 'history-meta history-suppressed'));
    if (report.details_limited === true) sections.push(element('p', t('The comparison shows a limited number of changes. The totals include all detected changes.')));

    const groups = new Map();
    for (const change of [...report.resources.slice(0, 250), ...report.dependencies.slice(0, 250)]) {
      if (!changeLabels.has(change?.change)) continue;
      const id = typeof change.relation === 'string' ? change.from : change.id;
      if (typeof id !== 'string' || !id) continue;
      if (!groups.has(id)) groups.set(id, []);
      groups.get(id).push(change);
    }
    if (!groups.size) sections.push(element('p', t('No configuration changes were detected between these captures.'), 'history-empty'));
    const oldCapture = entries.find(entry => entry.id === pair.base);
    const newCapture = entries.find(entry => entry.id === pair.target);
    let expanded;
    let rowIndex = 0;
    for (const [id, changes] of [...groups].sort(([a], [b]) => componentOrder.compare(resourceName(report, a), resourceName(report, b)))) {
      const name = resourceName(report, id);
      const kind = resource(report, id)?.kind;
      const group = element('section', undefined, 'history-change-group');
      const heading = element('h3');
      heading.append(element('bdi', name));
      if (typeof kind === 'string' && kind) heading.append(element('span', kindLabel(kind), 'history-meta'));
      group.append(heading);
      for (const change of changes) {
        const row = element('button', undefined, 'history-change-row');
        const content = element('div', undefined, 'history-change-detail');
        content.id = 'history-change-detail-' + ++rowIndex;
        content.hidden = true;
        row.type = 'button';
        row.setAttribute('aria-expanded', 'false');
        row.setAttribute('aria-controls', content.id);
        const label = element('span', changeTitle(report, change), 'history-change-title');
        if (['observed', 'inferred'].includes(change.confidence)) {
          label.append(element('small', displayLabel(change.confidence), 'history-meta'));
        }
        const badge = element('span', changeLabels.get(change.change), 'history-change-state');
        badge.dataset.change = change.change;
        row.append(label, badge);
        row.addEventListener('click', () => {
          const wasOpen = !content.hidden;
          if (expanded) {
            expanded.row.setAttribute('aria-expanded', 'false');
            expanded.content.hidden = true;
          }
          expanded = undefined;
          if (wasOpen) return;
          const versions = element('div', undefined, 'history-versions');
          versions.append(renderVersion(report, change, 'before', oldCapture), renderVersion(report, change, 'after', newCapture));
          content.replaceChildren(versions);
          const actions = renderActions(id);
          if (actions.childElementCount) content.append(actions);
          row.setAttribute('aria-expanded', 'true');
          content.hidden = false;
          expanded = {row, content};
        });
        group.append(row, content);
      }
      sections.push(group);
    }
    results.replaceChildren(...sections);
  }

  function flushPending() {
    if (!open || activeRequest || !refreshPending) return;
    refreshPending = false;
    void loadHistory({preserve: hasComparisonStatus()});
  }

  async function compareSelected() {
    const pair = {base: baselineID, target: targetID};
    if (!open || !validID(pair.base) || !validID(pair.target) || pair.base === pair.target) return;
    results.replaceChildren();
    comparisonCounts = undefined;
    const report = await perform('compare', t('Comparing snapshots…'), async signal => {
      const value = await request('compare', pair, signal);
      if (value?.base_snapshot_id !== pair.base || value.snapshot_id !== pair.target ||
          !Array.isArray(value.resources) || !Array.isArray(value.dependencies)) {
        detail?.validation('compare', 'invalid_response');
        throw new Error('Invalid comparison report');
      }
      return value;
    });
    if (open && report && pair.base === baselineID && pair.target === targetID) {
      renderChanges(report, pair);
      status.textContent = t('Snapshot comparison ready.');
      comparisonCounts = {
        resourceChanges: localCount(report.resource_change_count, report.resources.length),
        relationshipChanges: localCount(report.dependency_change_count, report.dependencies.length),
        suppressedResourceRemovals: localCount(report.suppressed_removed_resources),
        suppressedRelationshipRemovals: localCount(report.suppressed_removed_dependencies),
        detailsLimited: report.details_limited === true,
      };
      detail?.event('comparison_loaded');
      publishDiagnostics('ready');
    }
    flushPending();
  }

  reload.addEventListener('click', () => loadHistory());
  base.addEventListener('change', () => {
    baselineID = base.value;
    void compareSelected();
  });
  updateControls();
  publishDiagnostics();

  return {
    open() {
      if (open) return;
      open = true;
      detail?.event('comparison_opened');
      publishDiagnostics();
      if (native) void loadHistory({preserve: hasComparisonStatus()});
      else status.textContent = t('Saved snapshot comparison is available in Unraid.');
    },
    close() {
      if (!open) return;
      open = false;
      detail?.event('comparison_closed');
      activeRequest?.abort();
      activeRequest = activeKind = undefined;
      refreshPending = false;
      panel.removeAttribute('aria-busy');
      updateControls();
      publishDiagnostics(['loading_history', 'comparing'].includes(diagnosticState) ? 'idle' : diagnosticState);
    },
    inventoryChanged() {
      if (!open || !native) return;
      if (activeRequest) refreshPending = true;
      else void loadHistory({preserve: hasComparisonStatus()});
    },
  };
}
