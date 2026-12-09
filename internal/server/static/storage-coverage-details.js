import {locale, number, t} from './i18n.js';
import {componentEvidenceFacts} from './map-evidence-facts.js';
import {element} from './presentation.js';

const pageSize = 24;
const pathOrder = new Intl.Collator(locale, {numeric: true});
const groups = [
  ['review', t('Needs review')],
  ['matched', t('Matched share locations')],
  ['outside', t('Outside physical verification')],
];

function pathGroup(attributes, stale) {
  if (['outside_managed_storage', 'external_mount'].includes(attributes.storage_unresolved_reason)
    || ['aggregate_share_view', 'array_only_share_view'].includes(attributes.storage_share_backing_reason)) return 'outside';
  if (!stale && attributes.storage_resolution === 'virtual_share' && !attributes.storage_share_backing_reason
    && attributes.storage_backing_reported === '1' && attributes.storage_backing_candidates === '1') return 'matched';
  return 'review';
}

// Use only the graph already loaded into the workspace. The support export
// has its own aggregate data and never receives these paths.
export function createStorageCoverageDetails(root) {
  const section = root.querySelector('#diagnostic-storage-path-details');
  const freshness = section.querySelector('#diagnostic-storage-path-freshness');
  const group = section.querySelector('#diagnostic-storage-path-group');
  const list = section.querySelector('ul');
  const pagination = section.querySelector('.diagnostic-coverage-pagination');
  const [previous, next] = pagination.querySelectorAll('button');
  const range = pagination.querySelector('span');
  let pathsByGroup = new Map();
  let connections;
  let start = 0;
  let stale = false;

  function render() {
    if (!section.open || section.hidden) return;
    const paths = pathsByGroup.get(group.value);
    const end = Math.min(start + pageSize, paths.length);
    list.replaceChildren(...paths.slice(start, end).map(path => {
      const {badges, notes} = componentEvidenceFacts(path, connections.get(path.id), stale);
      const attributes = path.attributes ?? {};
      const status = group.value === 'matched' ? t('Reported location matched')
        : attributes.storage_share_backing_reason === 'path_missing' ? t('Path missing') : badges[0];
      const row = element('li');
      const name = element('code', path.name);
      name.dir = 'ltr';
      const detail = element('div', undefined, 'diagnostic-storage-path-detail');
      detail.append(element('strong', status));
      if (notes.length) detail.append(element('span', notes.join(' ')));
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

  return (graph, index, facts) => {
    const source = facts.coverage.find(row => row.source === 'storage-path-resolution');
    stale = source?.stale === true || facts.captureState === 'stale';
    const paths = graph.nodes.filter(node => node.kind === 'storage_path' && typeof node.name === 'string'
      && (stale || node.attributes?.storage_resolution !== 'verified'))
      .sort((a, b) => pathOrder.compare(a.name, b.name));
    pathsByGroup = new Map(groups.map(([key]) => [key, []]));
    for (const path of paths) pathsByGroup.get(pathGroup(path.attributes ?? {}, stale)).push(path);
    connections = index.connected;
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
