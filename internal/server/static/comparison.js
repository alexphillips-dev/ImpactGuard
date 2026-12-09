import {backendText} from './backend-text.js';
import {displayLabel} from './explorer.js';
import {t, p} from './i18n.js';
import {dateText, element, kindLabel} from './presentation.js';

const snapshotID = /^[0-9a-f]{64}$/;
const changeLabels = {added: t('Added'), removed: t('Removed'), modified: t('Changed')};

export function createSnapshotComparison(root, {request, selectComponent, detail}) {
  const toggle = root.querySelector('#comparison-toggle');
  const panel = root.querySelector('#snapshot-comparison');
  const base = root.querySelector('#comparison-base');
  const target = root.querySelector('#comparison-target');
  const run = root.querySelector('#comparison-run');
  const reload = root.querySelector('#comparison-reload');
  const status = root.querySelector('#comparison-status');
  const results = root.querySelector('#comparison-results');
  const native = Boolean(root.dataset.apiGateway);
  let activeRequest;
  let activeKind;
  let refreshPending = false;
  let diagnosticState = native ? 'idle' : 'standalone';
  let unreadableCaptures = 0;
  let comparisonCounts;

  function hasComparisonStatus() {
    return diagnosticState === 'ready' || diagnosticState === 'failed';
  }

  function publishDiagnostics(nextState = diagnosticState) {
    diagnosticState = nextState;
    detail?.comparison({open: !panel.hidden, state: nextState, snapshots: base.options.length,
      unreadable: unreadableCaptures, ...comparisonCounts});
  }

  function updateControls() {
    const hasPair = base.options.length >= 2;
    base.disabled = target.disabled = Boolean(activeRequest) || !hasPair;
    run.disabled = Boolean(activeRequest) || !base.value || !target.value || base.value === target.value;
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
      return await operation(current.signal, () => activeRequest === current);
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
        if (refreshPending) {
          refreshPending = false;
          void loadHistory(hasComparisonStatus());
        }
      }
    }
  }

  async function loadHistory(preserveComparison = false) {
    if (panel.hidden || !native) return;
    await perform('history', t('Loading saved snapshots…'), async (signal, isCurrent) => {
      const listing = await request('history', {}, signal);
      if (!isCurrent()) return;
      if (!Array.isArray(listing?.snapshots)) {
        detail?.validation('history', 'invalid_response');
        throw new Error('Invalid snapshot listing');
      }
      const before = base.value;
      const after = target.value;
      const entries = new Map(listing.snapshots.slice(0, 256)
        .filter(entry => typeof entry?.id === 'string' && snapshotID.test(entry.id))
        .map(entry => [entry.id, entry]));
      for (const select of [base, target]) {
        select.replaceChildren(...[...entries.values()].map(entry => new Option(
          t('{date} · {coverage}', {
            date: dateText(entry.collected_at, 'medium') || t('Capture time unavailable'),
            coverage: entry.incomplete ? t('Partial coverage') : t('Complete coverage'),
          }), entry.id,
        )));
      }
      target.value = entries.has(after) ? after : target.options[0]?.value ?? '';
      base.value = entries.has(before) && before !== target.value ? before
        : [...base.options].find(option => option.value !== target.value)?.value ?? '';
      const samePair = before === base.value && after === target.value;
      if (!samePair) {
        results.replaceChildren();
        comparisonCounts = undefined;
      }
      const count = entries.size;
      const message = count >= 2 ? p('{count} capture available for comparison.', '{count} captures available for comparison.', count)
        : t('Compare two captures after this server has saved enough snapshot history.');
      const unavailable = Number.isInteger(listing.unavailable) && listing.unavailable > 0
        ? p('{count} stored capture could not be read.', '{count} stored captures could not be read.', listing.unavailable) : '';
      const retainStatus = preserveComparison && samePair;
      if (!retainStatus) {
        status.textContent = unavailable ? t('{message} {warning}', {message, warning: unavailable}) : message;
      }
      unreadableCaptures = listing.unavailable;
      detail?.event('history_loaded');
      const historyState = comparisonCounts ? 'ready' : 'history_ready';
      publishDiagnostics(retainStatus ? diagnosticState : historyState);
    }, preserveComparison);
  }

  function setOpen(open) {
    panel.hidden = !open;
    toggle.setAttribute('aria-expanded', String(open));
    detail?.event(open ? 'comparison_opened' : 'comparison_closed');
    publishDiagnostics(!open && ['loading_history', 'comparing'].includes(diagnosticState) ? 'idle' : diagnosticState);
    if (open && native) void loadHistory();
    if (open && !native) status.textContent = t('Saved snapshot comparison is available in Unraid.');
    if (!open) {
      activeRequest?.abort();
      activeRequest = undefined;
      activeKind = undefined;
      refreshPending = false;
      panel.removeAttribute('aria-busy');
      updateControls();
    }
  }

  function resourceName(report, id) {
    const resources = report.resource_names;
    const entry = resources && Object.hasOwn(resources, id) ? resources[id] : null;
    return typeof entry?.name === 'string' && entry.name ? entry.name : t('Component details unavailable');
  }

  function renderChanges(report) {
    const components = p('{count} component change', '{count} component changes', report.resource_change_count ?? report.resources.length);
    const relationships = p('{count} relationship change', '{count} relationship changes', report.dependency_change_count ?? report.dependencies.length);
    const sections = [element('p', t('{components} · {relationships}', {components, relationships}))];
    for (const warning of Array.isArray(report.warnings) ? report.warnings : []) {
      if (typeof warning === 'string') sections.push(element('p', backendText(warning), 'state-notice'));
    }
    const suppressed = (report.suppressed_removed_resources ?? 0) + (report.suppressed_removed_dependencies ?? 0);
    if (Number.isInteger(suppressed) && suppressed > 0) {
      sections.push(element('p', p('{count} previously captured item could not be confirmed as removed.',
        '{count} previously captured items could not be confirmed as removed.', suppressed)));
    }
    if (report.details_limited === true) sections.push(element('p', t('The comparison shows a limited number of changes. The totals include all detected changes.')));

    for (const [label, changes] of [[t('Components'), report.resources], [t('Relationships'), report.dependencies]]) {
      if (!changes.length) continue;
      const section = element('section', undefined, 'comparison-change-group');
      const list = element('ul');
      for (const change of changes) {
        if (!change || !Object.hasOwn(changeLabels, change.change)) continue;
        const item = element('li');
        const relationship = typeof change.relation === 'string';
        let name;
        if (relationship) {
          const values = {from: resourceName(report, change.from), to: resourceName(report, change.to), relation: kindLabel(change.relation)};
          name = ['observed', 'inferred'].includes(change.confidence)
            ? t('{from} → {to} · {relation} · {confidence}', {...values, confidence: displayLabel(change.confidence)})
            : t('{from} → {to} · {relation}', values);
        } else name = resourceName(report, change.id);
        item.textContent = t('{change} {name}', {change: changeLabels[change.change], name});
        const id = relationship ? change.from : change.id;
        if (selectComponent.available(id)) {
          const button = element('button', t('Show on map'), 'secondary');
          button.type = 'button';
          button.addEventListener('click', () => {
            if (!selectComponent.available(id)) {
              status.textContent = t('This component is unavailable in the current dependency map.');
              return;
            }
            setOpen(false);
            selectComponent.open(id);
          });
          item.append(button);
        }
        list.append(item);
      }
      section.append(element('h3', label), list);
      sections.push(section);
    }
    if (!report.resources.length && !report.dependencies.length) sections.push(element('p', t('No configuration changes were detected between these captures.')));
    results.replaceChildren(...sections);
  }

  toggle.addEventListener('click', () => setOpen(panel.hidden));
  reload.addEventListener('click', () => loadHistory());
  for (const select of [base, target]) {
    select.addEventListener('change', () => {
      results.replaceChildren();
      comparisonCounts = undefined;
      publishDiagnostics(base.value && target.value && base.value !== target.value ? 'pair_ready' : 'pair_invalid');
      status.textContent = base.value === target.value ? t('Choose two different snapshots.') : t('Ready to compare.');
      updateControls();
    });
  }
  run.addEventListener('click', () => {
    const pair = {base: base.value, target: target.value};
    if (!snapshotID.test(pair.base) || !snapshotID.test(pair.target) || pair.base === pair.target) return;
    results.replaceChildren();
    comparisonCounts = undefined;
    void perform('compare', t('Comparing snapshots…'), async (signal, isCurrent) => {
      const report = await request('compare', pair, signal);
      if (!isCurrent()) return;
      if (report?.base_snapshot_id !== pair.base || report.snapshot_id !== pair.target ||
          !Array.isArray(report.resources) || !Array.isArray(report.dependencies)) {
        detail?.validation('compare', 'invalid_response');
        throw new Error('Invalid comparison report');
      }
      renderChanges(report);
      status.textContent = t('Snapshot comparison ready.');
      comparisonCounts = {
        resourceChanges: report.resource_change_count ?? report.resources.length,
        relationshipChanges: report.dependency_change_count ?? report.dependencies.length,
        suppressedResourceRemovals: report.suppressed_removed_resources,
        suppressedRelationshipRemovals: report.suppressed_removed_dependencies,
        detailsLimited: report.details_limited === true,
      };
      detail?.event('comparison_loaded');
      publishDiagnostics('ready');
    });
  });
  updateControls();
  publishDiagnostics();

  return {
    inventoryChanged() {
      if (activeKind === 'compare') refreshPending = true;
      else void loadHistory(hasComparisonStatus());
    },
  };
}
