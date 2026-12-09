import {componentName, dateText, evidenceSourceLabel, staleAfterMilliseconds} from './explorer.js';
import {locale, number, p, t} from './i18n.js';
import {componentEvidenceFacts} from './map-evidence-facts.js';
import {element, kindLabel} from './presentation.js';

const pageSize = 20;
const collator = new Intl.Collator(locale, {numeric: true});
const dockerNetworkID = /^docker-network:(?:[0-9a-f]{64}|[0-9a-z]{25})$/;
const builtinNetwork = new Set(['', 'bridge', 'default', 'host', 'none']);
const missingNetworkEvidence = 'Docker unresolved network reference';
const content = {
  storage: {
    group: t('Storage paths'), title: t('Missing storage path'),
    empty: t('No confirmed missing paths were found for running workloads.'),
    description: t('The path could not be found while checking a running workload’s recorded storage assignment.'),
    source: t('Storage paths'),
  },
  network: {
    group: t('Docker networks'), title: t('Configured Docker network missing'),
    empty: t('No confirmed missing Docker networks were found for installed containers.'),
    description: t('Docker reported that the recorded network ID was missing. Check the network assignment before the container next starts.'),
    source: t('Docker network inventory'),
  },
};

function sourceObservation(facts, name, reference) {
  const rows = facts.coverage.filter(row => row.source === name);
  if (rows.length !== 1) return {state: 'unavailable'};
  const [row] = rows;
  if (name === 'libvirt' && row.reason === 'vm_manager_disabled') return {state: 'disabled'};
  const when = Date.parse(row.observed_at);
  if (row.stale || reference - when >= staleAfterMilliseconds) return {state: 'stale'};
  // The server reports capture age in whole seconds. Two observations
  // within that final second can both belong to the accepted capture.
  if (!['complete', 'partial'].includes(row.status) || !(when - reference < 1_000)) return {state: 'unavailable'};
  return {state: row.status, when, observedAt: row.observed_at};
}

function observationTime(value, source, reference) {
  const when = Date.parse(value);
  // Scoped capture may reuse the original source census and update selected
  // records. Evidence older than that census cannot establish current proof.
  return when >= source.when && when - reference < 1_000 ? when : -Infinity;
}

function workloadObservation(edge, source, reference, name, matches = () => true) {
  let latest;
  let when = -Infinity;
  for (const item of edge.evidence ?? []) {
    if (item?.source !== name || !matches(item)) continue;
    const observed = observationTime(item.observed_at, source, reference);
    if (observed > when) {
      latest = item;
      when = observed;
    }
  }
  return latest;
}

function missingPath(node) {
  const attrs = node.attributes;
  return attrs?.storage_resolution === 'missing'
    || attrs?.storage_resolution === 'virtual_share' && attrs.storage_share_backing_reason === 'path_missing';
}

function missingNetworkAt(edge, target, source, reference) {
  if (target.attributes?.namespace !== 'docker' || builtinNetwork.has(target.name) || !dockerNetworkID.test(target.id)) return '';
  const negative = workloadObservation(edge, source, reference, missingNetworkEvidence);
  if (negative) return negative.observed_at;
  const attrs = target.attributes;
  if (attrs.docker_network_inventory === 'missing'
    && Number.isFinite(observationTime(attrs.docker_network_observed_at, source, reference))) return attrs.docker_network_observed_at;
  return '';
}

function sortResources(a, b) {
  return collator.compare(componentName(a), componentName(b)) || collator.compare(a.id, b.id);
}

function groupFor(kind, groups, target, observedAt, workload, assignment) {
  let group = groups.get(target.id);
  if (!group) {
    group = {kind, target, observedAt, workloads: new Map()};
    groups.set(target.id, group);
  }
  if (Date.parse(group.observedAt) < Date.parse(observedAt)) group.observedAt = observedAt;
  const previous = group.workloads.get(workload.id);
  if (!previous || Date.parse(previous.evidence.observed_at) < Date.parse(assignment.observed_at)) {
    group.workloads.set(workload.id, {node: workload, evidence: assignment});
  }
}

// The active graph is the sole input. Existence proof and a workload's
// assignment both have to be current before their combination is a finding.
export function projectFindings(graph, index, facts, now = Date.now()) {
  const projection = {storage: {state: 'unavailable', rows: []}, network: {state: 'unavailable', rows: []}};
  const storage = projection.storage;
  const network = projection.network;
  if (!graph || !index || !facts || facts.captureState !== 'fresh') {
    if (facts?.captureState === 'stale') storage.state = network.state = 'stale';
    return projection;
  }

  const age = staleAfterMilliseconds - (facts.expiresAt - now);
  const reference = Number.isFinite(age) ? Date.parse(facts.capturedAt) + Math.max(0, age) : now;
  const paths = sourceObservation(facts, 'storage-path-resolution', reference);
  const docker = sourceObservation(facts, 'docker', reference);
  const libvirt = sourceObservation(facts, 'libvirt', reference);
  const networkCensus = Number.isFinite(docker.when) && graph.nodes.some(node =>
    node.kind === 'network' && node.attributes?.namespace === 'docker' && dockerNetworkID.test(node.id)
    && ['present', 'missing'].includes(node.attributes.docker_network_inventory)
    && Number.isFinite(observationTime(node.attributes.docker_network_observed_at, docker, reference)));
  const canCheckPaths = !facts.storageChanging && Number.isFinite(paths.when);
  const incompleteVMDependencies = libvirt.state !== 'disabled' && facts.coverage.some(row =>
    row.source === 'libvirt-dependencies' && (row.status !== 'complete' || row.stale === true));
  const incompleteWorkloads = [docker, libvirt].some(source => source.state !== 'complete' && source.state !== 'disabled');
  storage.state = facts.storageChanging ? 'rechecking' : paths.state;
  if (canCheckPaths && (incompleteVMDependencies || incompleteWorkloads)) storage.state = 'partial';
  network.state = networkCensus || docker.state === 'stale' ? docker.state : 'unavailable';

  const missingPaths = new Map();
  const missingNetworks = new Map();
  for (const edge of graph.edges) {
    if (edge.confidence !== 'observed') continue;
    const target = index.nodes.get(edge.to);
    const workload = index.nodes.get(edge.from);
    if (!target || !workload) continue;
    const container = workload.kind === 'container';
    const state = workload.attributes?.state;
    if (canCheckPaths && target.kind === 'storage_path' && missingPath(target)) {
      let assignment;
      if (container && state === 'running' && edge.relation === 'mounts') {
        assignment = workloadObservation(edge, docker, reference, 'docker inspect');
      } else if (workload.kind === 'vm' && ['running', 'idle'].includes(state) && edge.relation === 'disk_on') {
        assignment = workloadObservation(edge, libvirt, reference, 'libvirt domain XML',
          item => item.detail?.endsWith(' in the current definition.'));
      }
      if (assignment) groupFor('storage', missingPaths, target, paths.observedAt, workload, assignment);
    }
    if (container && target.kind === 'network' && ['configured_for', 'attached_to'].includes(edge.relation)) {
      const observedAt = missingNetworkAt(edge, target, docker, reference);
      if (!observedAt) continue;
      const assignment = workloadObservation(edge, docker, reference, 'docker inspect');
      if (assignment) groupFor('network', missingNetworks, target, observedAt, workload, assignment);
    }
  }

  for (const [check, rows] of [[storage, missingPaths], [network, missingNetworks]]) {
    check.rows = [...rows.values()].sort((a, b) => sortResources(a.target, b.target)).map(group => ({
      ...group,
      workloads: [...group.workloads.values()].sort((a, b) => sortResources(a.node, b.node)),
    }));
  }
  if (network.rows.length && network.state === 'unavailable') network.state = 'partial';
  return projection;
}

const scopeNotice = {
  partial: t('Coverage is partial. Only findings backed by current evidence are shown.'),
  unavailable: t('This check could not verify the required evidence.'),
  stale: t('This check needs a fresh observation before it can confirm findings.'),
  rechecking: t('Storage evidence needs rechecking.'),
};

function button(label, className, callback) {
  const control = element('button', label, 'secondary ' + className);
  control.type = 'button';
  control.addEventListener('click', callback);
  return control;
}

export function createFindings(root, {openComponent}) {
  const panel = root.querySelector('#findings-panel');
  const view = panel.querySelector('#findings-results');
  const summary = element('p', undefined, 'findings-summary');
  summary.setAttribute('role', 'status');
  const label = element('label', t('Finding type'), 'findings-filter');
  const select = element('select');
  select.append(new Option(t('All findings'), 'all'));
  for (const [kind, {group}] of Object.entries(content)) select.append(new Option(group, kind));
  label.append(select);
  const header = element('div', undefined, 'panel findings-header');
  header.append(summary, label);
  const results = element('div', undefined, 'findings-groups');
  view.replaceChildren(header, results);
  let snapshot;
  const start = {storage: 0, network: 0};

  function renderIssue(issue, links) {
    const {kind, target, observedAt, workloads} = issue;
    const {title, description, source} = content[kind];
    const row = element('li', undefined, 'finding-card');
    row.dataset.findingKind = kind;
    const top = element('div', undefined, 'finding-card-head');
    const context = element('div');
    const name = element(kind === 'storage' ? 'code' : 'bdi', componentName(target), 'finding-name');
    if (kind === 'storage') name.dir = 'ltr';
    context.append(element('h3', title), name);
    const open = button(t('Open in Dependency Map'), 'finding-target-link', () => openComponent(target.id));
    links.set(open, target.id);
    top.append(context, open);
    const list = element('ul', undefined, 'finding-workloads');
    list.setAttribute('aria-label', t('Affected workloads'));
    for (const {node, evidence} of workloads) {
      const item = element('li', undefined, 'finding-workload');
      const navigate = button(undefined, 'finding-workload-link', () => openComponent(node.id));
      navigate.append(element('bdi', componentName(node)));
      links.set(navigate, target.id + '\u0000' + node.id);
      const facts = componentEvidenceFacts(node);
      const descriptor = [kindLabel(node.kind), facts.badges[0], evidenceSourceLabel(evidence.source), dateText(evidence.observed_at)].filter(Boolean);
      item.append(navigate, element('span', descriptor.join(' · '), 'finding-observation'));
      list.append(item);
    }
    const when = dateText(observedAt);
    row.append(top, element('p', description), element('p', [source, when].filter(Boolean).join(' · '), 'finding-observation'),
      element('h4', p('{count} affected workload', '{count} affected workloads', workloads.length)), list);
    return row;
  }

  let currentLinks = new Map();
  function render() {
    if (panel.hidden) return;
    const focused = currentLinks.get(document.activeElement);
    const links = new Map();
    const projection = projectFindings(snapshot?.graph, snapshot?.index, snapshot?.facts);
    const total = projection.storage.rows.length + projection.network.rows.length;
    summary.textContent = snapshot?.facts?.isDemo ? t('Synthetic example. These results do not describe a live server.')
      : snapshot ? p('{count} confirmed finding', '{count} confirmed findings', total)
        : t('Waiting for snapshot');
    const sections = [];
    for (const [kind, {rows, state}] of Object.entries(projection)) {
      if (select.value !== 'all' && select.value !== kind) continue;
      const section = element('section', undefined, 'panel findings-group');
      const heading = element('h2', content[kind].group);
      heading.id = 'findings-scope-' + kind;
      section.setAttribute('aria-labelledby', heading.id);
      section.append(heading);
      if (scopeNotice[state]) section.append(element('p', scopeNotice[state], 'findings-scope'));
      if (!rows.length) {
        if (state === 'complete' || state === 'partial') section.append(element('p', content[kind].empty, 'findings-empty'));
      } else {
        start[kind] = Math.min(start[kind], Math.floor((rows.length - 1) / pageSize) * pageSize);
        const end = Math.min(start[kind] + pageSize, rows.length);
        const list = element('ul', undefined, 'findings-items');
        list.append(...rows.slice(start[kind], end).map(issue => renderIssue(issue, links)));
        section.append(list);
        if (rows.length > pageSize) {
          const paging = element('div', undefined, 'findings-paging');
          const previous = button(t('Previous'), '', () => {
            start[kind] -= pageSize;
            render();
          });
          const next = button(t('Next'), '', () => {
            start[kind] += pageSize;
            render();
          });
          previous.disabled = start[kind] === 0;
          next.disabled = end === rows.length;
          links.set(previous, kind + '-previous');
          links.set(next, kind + '-next');
          paging.append(previous, element('span', t('{start}–{limit} of {total}', {
            start: number(start[kind] + 1), limit: number(end), total: number(rows.length),
          })), next);
          section.append(paging);
        }
      }
      sections.push(section);
    }
    results.replaceChildren(...sections);
    currentLinks = links;
    if (focused !== undefined) {
      const nextFocus = [...links].find(([control, key]) => key === focused && !control.disabled)?.[0] ?? select;
      nextFocus.focus();
    }
  }

  select.addEventListener('change', render);
  return {
    open: render,
    setSnapshot(graph, index, facts) {
      if (snapshot?.graph !== graph) start.storage = start.network = 0;
      snapshot = {graph, index, facts};
      render();
    },
  };
}
