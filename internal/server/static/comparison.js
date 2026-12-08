import {dateText, element, kindLabel} from './presentation.js';

const snapshotID = /^[0-9a-f]{64}$/;
const changeLabels = {added: 'Added', removed: 'Removed', modified: 'Changed'};

export function createSnapshotComparison(root, {request, selectComponent}) {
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

  function updateControls() {
    const hasPair = base.options.length >= 2;
    base.disabled = target.disabled = Boolean(activeRequest) || !hasPair;
    run.disabled = Boolean(activeRequest) || !base.value || !target.value || base.value === target.value;
    reload.disabled = Boolean(activeRequest) || !native;
  }

  async function perform(message, operation) {
    activeRequest?.abort();
    const current = new AbortController();
    activeRequest = current;
    const timer = setTimeout(() => current.abort(), 12_000);
    status.textContent = message;
    panel.setAttribute('aria-busy', 'true');
    updateControls();
    try {
      return await operation(current.signal, () => activeRequest === current);
    } catch (error) {
      if (activeRequest === current) {
        results.replaceChildren();
        status.textContent = error.status === 401 || error.status === 403 ? 'Sign in to Unraid again to access snapshot history.'
          : error.status === 404 ? 'Snapshot history or one of the selected captures is unavailable. Reload the history.'
          : 'Could not load saved snapshot data. Reload the history to try again.';
      }
    } finally {
      clearTimeout(timer);
      if (activeRequest === current) {
        activeRequest = undefined;
        panel.removeAttribute('aria-busy');
        updateControls();
      }
    }
  }

  async function loadHistory() {
    if (panel.hidden || !native) return;
    await perform('Loading saved snapshots…', async (signal, isCurrent) => {
      const listing = await request('history', {}, signal);
      if (!isCurrent()) return;
      if (!Array.isArray(listing?.snapshots)) throw new Error('Invalid snapshot listing');
      const before = base.value;
      const after = target.value;
      const entries = new Map(listing.snapshots.slice(0, 256)
        .filter(entry => typeof entry?.id === 'string' && snapshotID.test(entry.id))
        .map(entry => [entry.id, entry]));
      for (const select of [base, target]) {
        select.replaceChildren(...[...entries.values()].map(entry => new Option(
          [dateText(entry.collected_at, 'medium') || 'Capture time unavailable', entry.incomplete ? 'Partial coverage' : 'Complete coverage'].join(' · '), entry.id,
        )));
      }
      target.value = entries.has(after) ? after : target.options[0]?.value ?? '';
      base.value = entries.has(before) && before !== target.value ? before
        : [...base.options].find(option => option.value !== target.value)?.value ?? '';
      if (before !== base.value || after !== target.value) results.replaceChildren();
      const count = entries.size;
      const message = count >= 2 ? `${count} captures available for comparison.` : 'Compare two captures after this server has saved enough snapshot history.';
      const unavailable = Number.isInteger(listing.unavailable) && listing.unavailable > 0 ? ` ${listing.unavailable} stored captures could not be read.` : '';
      status.textContent = message + unavailable;
    });
  }

  function setOpen(open) {
    panel.hidden = !open;
    toggle.setAttribute('aria-expanded', String(open));
    if (open && native) void loadHistory();
    if (open && !native) status.textContent = 'Saved snapshot comparison is available in Unraid.';
    if (!open) {
      activeRequest?.abort();
      activeRequest = undefined;
      panel.removeAttribute('aria-busy');
      updateControls();
    }
  }

  function resourceName(report, id) {
    const resources = report.resource_names;
    const entry = resources && Object.hasOwn(resources, id) ? resources[id] : null;
    return typeof entry?.name === 'string' && entry.name ? entry.name : 'Component details unavailable';
  }

  function renderChanges(report) {
    const sections = [element('p', `${report.resource_change_count ?? report.resources.length} component changes · ${report.dependency_change_count ?? report.dependencies.length} relationship changes`)];
    for (const warning of Array.isArray(report.warnings) ? report.warnings : []) {
      if (typeof warning === 'string') sections.push(element('p', warning, 'state-notice'));
    }
    const suppressed = (report.suppressed_removed_resources ?? 0) + (report.suppressed_removed_dependencies ?? 0);
    if (Number.isInteger(suppressed) && suppressed > 0) {
      sections.push(element('p', `${suppressed} previously captured items could not be confirmed as removed.`));
    }
    if (report.details_limited === true) sections.push(element('p', 'The comparison shows a limited number of changes. The totals include all detected changes.'));

    for (const [label, changes] of [['Components', report.resources], ['Relationships', report.dependencies]]) {
      if (!changes.length) continue;
      const section = element('section', undefined, 'comparison-change-group');
      const list = element('ul');
      for (const change of changes) {
        if (!change || !Object.hasOwn(changeLabels, change.change)) continue;
        const item = element('li');
        const relationship = typeof change.relation === 'string';
        const name = relationship ? `${resourceName(report, change.from)} → ${resourceName(report, change.to)} · ${kindLabel(change.relation)}`
          : resourceName(report, change.id);
        item.append(element('strong', changeLabels[change.change]), document.createTextNode(` ${name}`));
        if (relationship && ['observed', 'inferred'].includes(change.confidence)) {
          item.append(document.createTextNode(` · ${change.confidence}`));
        }
        const id = relationship ? change.from : change.id;
        if (selectComponent.available(id)) {
          const button = element('button', 'Show on map', 'secondary');
          button.type = 'button';
          button.addEventListener('click', () => {
            if (!selectComponent.available(id)) {
              status.textContent = 'This component is unavailable in the current dependency map.';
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
    if (!report.resources.length && !report.dependencies.length) sections.push(element('p', 'No configuration changes were detected between these captures.'));
    results.replaceChildren(...sections);
  }

  toggle.addEventListener('click', () => setOpen(panel.hidden));
  reload.addEventListener('click', loadHistory);
  for (const select of [base, target]) {
    select.addEventListener('change', () => {
      results.replaceChildren();
      status.textContent = base.value === target.value ? 'Choose two different snapshots.' : 'Ready to compare.';
      updateControls();
    });
  }
  run.addEventListener('click', () => {
    const pair = {base: base.value, target: target.value};
    if (!snapshotID.test(pair.base) || !snapshotID.test(pair.target) || pair.base === pair.target) return;
    results.replaceChildren();
    void perform('Comparing snapshots…', async (signal, isCurrent) => {
      const report = await request('compare', pair, signal);
      if (!isCurrent()) return;
      if (report?.base_snapshot_id !== pair.base || report.snapshot_id !== pair.target ||
          !Array.isArray(report.resources) || !Array.isArray(report.dependencies)) throw new Error('Invalid comparison report');
      renderChanges(report);
      status.textContent = 'Snapshot comparison ready.';
    });
  });
  updateControls();

  return {inventoryChanged: loadHistory};
}
