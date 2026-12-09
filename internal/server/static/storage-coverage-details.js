import {locale, number, t} from './i18n.js';
import {componentEvidenceFacts} from './map-evidence-facts.js';
import {element} from './presentation.js';

const pageSize = 24;
const pathOrder = new Intl.Collator(locale, {numeric: true});

// Use only the graph already loaded into the workspace. The support export
// has its own aggregate data and never receives these paths.
export function createStorageCoverageDetails(root) {
  const section = root.querySelector('#diagnostic-storage-path-details');
  const freshness = section.querySelector('#diagnostic-storage-path-freshness');
  const list = section.querySelector('ul');
  const pagination = section.querySelector('.diagnostic-coverage-pagination');
  const [previous, next] = pagination.querySelectorAll('button');
  const range = pagination.querySelector('span');
  let paths = [];
  let connections;
  let start = 0;
  let stale = false;

  function render() {
    if (!section.open || section.hidden) return;
    const end = Math.min(start + pageSize, paths.length);
    list.replaceChildren(...paths.slice(start, end).map(path => {
      const {badge, notes} = componentEvidenceFacts(path, connections.get(path.id), stale);
      const row = element('li');
      const name = element('code', path.name);
      name.dir = 'ltr';
      const status = element('strong', badge);
      const explanation = notes.length ? element('span', notes.join(' ')) : null;
      row.append(name, status);
      if (explanation) row.append(explanation);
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
  previous.addEventListener('click', () => {
    start = Math.max(0, start - pageSize);
    render();
  });
  next.addEventListener('click', () => {
    if (start + pageSize < paths.length) start += pageSize;
    render();
  });

  return (graph, index, facts) => {
    const source = facts.coverage.find(row => row.source === 'storage-path-resolution');
    stale = source?.stale === true || facts.captureState === 'stale';
    paths = graph.nodes.filter(node => node.kind === 'storage_path' && typeof node.name === 'string'
      && (stale || node.attributes?.storage_resolution !== 'verified'))
      .sort((a, b) => pathOrder.compare(a.name, b.name));
    connections = index.connected;
    start = 0;
    section.hidden = !paths.length;
    if (section.hidden) {
      section.open = false;
      list.replaceChildren();
    } else {
      render();
    }
  };
}
