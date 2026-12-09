import {locale, number, t} from './i18n.js';
import {componentEvidenceFacts} from './map-evidence-facts.js';
import {element} from './presentation.js';
import {componentName, staleAfterMilliseconds} from './explorer.js';

const pageSize = 24;
const pathOrder = new Intl.Collator(locale, {numeric: true});
const groups = [
  ['review', t('Needs review')],
  ['matched', t('Matched share locations')],
  ['outside', t('Outside physical verification')],
];
const workloadRelations = new Map([['container', 'mounts'], ['vm', 'disk_on'], ['docker_template', 'configured_for']]);
const workloadSources = new Map([['docker', 'container'], ['libvirt', 'vm'], ['docker-templates', 'docker_template']]);
const stoppedStates = new Set(['created', 'exited', 'dead']);
const containerStates = new Map([
  ['running', t('Running container')], ['paused', t('Paused container')], ['restarting', t('Restarting container')],
]);

function pathGroup(attributes, stale) {
  if (['outside_managed_storage', 'external_mount'].includes(attributes.storage_unresolved_reason)
    || ['aggregate_share_view', 'array_only_share_view'].includes(attributes.storage_share_backing_reason)) return 'outside';
  if (!stale && attributes.storage_resolution === 'virtual_share' && !attributes.storage_share_backing_reason
    && attributes.storage_backing_reported === '1' && attributes.storage_backing_candidates === '1') return 'matched';
  return 'review';
}

function isMissing(attributes) {
  return attributes.storage_resolution === 'missing'
    || (attributes.storage_resolution === 'virtual_share' && attributes.storage_share_backing_reason === 'path_missing');
}

function storageDependents(path, index) {
  const dependents = new Map();
  for (const edge of index.connected.get(path.id) ?? []) {
    if (edge.to !== path.id || edge.confidence !== 'observed') continue;
    const source = index.nodes.get(edge.from);
    const relation = workloadRelations.get(source?.kind);
    if (relation && relation === edge.relation) {
      dependents.set(source.id, {node: source, savedDisk: false});
    } else if (source?.kind === 'vm' && edge.relation === 'configured_for' && !dependents.has(source.id)) {
      dependents.set(source.id, {node: source, savedDisk: true});
    }
  }
  return [...dependents.values()].sort(({node: a}, {node: b}) =>
    Number(a.kind === 'docker_template') - Number(b.kind === 'docker_template')
      || pathOrder.compare(componentName(a), componentName(b)));
}

// Use only the graph already loaded into the workspace. The support export
// has its own aggregate data and never receives these paths.
export function createStorageCoverageDetails(root, openComponent) {
  const section = root.querySelector('#diagnostic-storage-path-details');
  const freshness = section.querySelector('#diagnostic-storage-path-freshness');
  const group = section.querySelector('#diagnostic-storage-path-group');
  const list = section.querySelector('ul');
  const pagination = section.querySelector('.diagnostic-coverage-pagination');
  const [previous, next] = pagination.querySelectorAll('button');
  const range = pagination.querySelector('span');
  let pathsByGroup = new Map();
  let index;
  let start = 0;
  let stale = false;
  let dockerComplete = false;
  let staleKinds = new Set();

  function renderDependents(path) {
    const dependents = storageDependents(path, index);
    if (!dependents.length) return element('span', t('No observed workload references'));
    const savedOnly = dockerComplete && dependents.every(({node}) => node.kind === 'docker_template');
    const references = element('ul', undefined, 'diagnostic-storage-dependents');
    references.setAttribute('aria-label', t('Dependents'));
    references.setAttribute('role', 'list');
    for (const {node, savedDisk} of dependents) {
      const row = element('li');
      const link = element('button', undefined, 'secondary diagnostic-storage-dependent');
      link.type = 'button';
      link.append(element('bdi', componentName(node)));
      link.addEventListener('click', () => openComponent(node.id));
      const state = node.attributes?.state;
      const category = node.kind === 'docker_template' ? (savedOnly ? t('Saved template only') : t('Saved Docker template'))
        : node.kind === 'vm' ? (savedDisk ? t('Saved VM disk assignment') : t('Virtual machine'))
        : stoppedStates.has(state) ? t('Stopped container') : containerStates.get(state) ?? t('Container state unverified');
      const label = staleKinds.has(node.kind) ? t('{label} · stale', {label: category}) : category;
      row.append(link, element('span', label, 'diagnostic-storage-dependent-status'));
      references.append(row);
    }
    return references;
  }

  function render() {
    if (!section.open || section.hidden) return;
    const paths = pathsByGroup.get(group.value);
    const end = Math.min(start + pageSize, paths.length);
    list.replaceChildren(...paths.slice(start, end).map(path => {
      const {badges, notes} = componentEvidenceFacts(path, index.connected.get(path.id), stale);
      const attributes = path.attributes ?? {};
      const missing = isMissing(attributes);
      const status = group.value === 'matched' ? t('Reported location matched')
        : missing ? t('Path missing') : badges[0];
      const row = element('li');
      const name = element('code', path.name);
      name.dir = 'ltr';
      const detail = element('div', undefined, 'diagnostic-storage-path-detail');
      detail.append(element('strong', status));
      if (notes.length) detail.append(element('span', notes.join(' ')));
      if (missing) detail.append(renderDependents(path));
      row.append(name, detail);
      return row;
    }));
    freshness.hidden = !stale;
    pagination.hidden = paths.length <= pageSize;
    previous.disabled = start === 0;
    next.disabled = end === paths.length;
    range.textContent = t('{start}–{limit} of {total}', {
      start: number(start + 1), limit: number(end), total: number(paths.length),
    });
  }

  section.addEventListener('toggle', render);
  group.addEventListener('change', () => {
    start = 0;
    render();
  });
  previous.addEventListener('click', () => {
    start = Math.max(0, start - pageSize);
    render();
  });
  next.addEventListener('click', () => {
    if (start + pageSize < pathsByGroup.get(group.value).length) start += pageSize;
    render();
  });

  return (graph, graphIndex, facts) => {
    const source = facts.coverage.find(row => row.source === 'storage-path-resolution');
    stale = source?.stale === true || facts.captureState === 'stale';
    const docker = facts.coverage.filter(row => row.source === 'docker');
    const now = Date.now();
    const sourceStale = row => {
      const age = row.observed_at ? now - Date.parse(row.observed_at) : 0;
      return row.stale === true || !(age >= 0 && age < staleAfterMilliseconds);
    };
    dockerComplete = facts.captureState === 'fresh' && docker.length === 1
      && docker[0].status === 'complete' && !sourceStale(docker[0]);
    staleKinds = facts.captureState === 'stale' ? new Set(workloadSources.values())
      : new Set(facts.coverage.filter(sourceStale).map(row => workloadSources.get(row.source)));
    const paths = graph.nodes.filter(node => node.kind === 'storage_path' && typeof node.name === 'string'
      && (stale || node.attributes?.storage_resolution !== 'verified'))
      .sort((a, b) => pathOrder.compare(a.name, b.name));
    pathsByGroup = new Map(groups.map(([key]) => [key, []]));
    for (const path of paths) pathsByGroup.get(pathGroup(path.attributes ?? {}, stale)).push(path);
    index = graphIndex;
    start = 0;
    section.hidden = !paths.length;
    if (section.hidden) {
      section.open = false;
      list.replaceChildren();
    } else {
      const previousGroup = group.value;
      const available = groups.filter(([key]) => pathsByGroup.get(key).length);
      group.replaceChildren(...available.map(([key, label]) =>
        new Option(t('{label} ({count})', {label, count: number(pathsByGroup.get(key).length)}), key)));
      group.value = available.some(([key]) => key === previousGroup) ? previousGroup : available[0][0];
      render();
    }
  };
}
