import {t} from './i18n.js';
import {element} from './presentation.js';

const svgNS = 'http://www.w3.org/2000/svg';
const evidenceStyles = {
  observed: {label: t('Observed')},
  inferred: {label: t('Inferred')},
  unknown: {label: t('Unknown confidence')},
};
const networkLabels = {
  live: t('Live'),
  configured: t('Configured'),
  template: t('Saved template'),
  unconfirmed: t('Unconfirmed'),
};

export function edgeLegendKey({confidence, networkRole, state}) {
  if (state) return `simulation:${state}`;
  if (networkRole) return `network:${networkRole}`;
  return `evidence:${confidence}`;
}

export function mapLegendGroups(networkStyles, simulationStates) {
  return [
    {key: 'evidence', label: t('Evidence'), styles: evidenceStyles},
    {key: 'network', label: t('Network'), styles: networkStyles},
    {key: 'simulation', label: t('Simulation'), styles: simulationStates},
  ];
}

function svgElement(tag, attributes) {
  const node = document.createElementNS(svgNS, tag);
  for (const [name, value] of Object.entries(attributes)) node.setAttribute(name, value);
  return node;
}

function swatch(group, state, symbol) {
  const hasLine = group !== 'simulation' || ['broken', 'partial', 'uncertain', 'affected'].includes(state);
  const width = hasLine ? 32 : 16;
  const sample = svgElement('svg', {width, height: 16, viewBox: `0 0 ${width} 16`, 'aria-hidden': 'true', class: 'map-legend-sample'});
  if (hasLine) {
    if (state === 'broken') {
      sample.append(svgElement('path', {d: 'M1 8 H8 M24 8 H31'}));
    } else {
      sample.append(svgElement('path', {d: 'M1 8 H31'}));
    }
  }
  if (symbol) {
    const center = width / 2;
    const mark = svgElement('text', {x: center, y: 8});
    mark.textContent = symbol;
    sample.append(svgElement('circle', {cx: center, cy: 8, r: 6.5}), mark);
  }
  return sample;
}

export function createMapLegend(container, plot, groups, focusFallback) {
  const buttons = new Map();
  const sections = [];
  let selected = '';
  let marks = [];

  for (const {key, label, styles} of groups) {
    const section = element('div', undefined, 'map-legend-group');
    section.dataset.legendGroup = key;
    section.setAttribute('role', 'group');
    section.setAttribute('aria-label', label);
    const heading = element('span', label, 'map-legend-heading');
    heading.setAttribute('aria-hidden', 'true');
    section.append(heading);
    const entries = [];
    for (const [state, style] of Object.entries(styles)) {
      const id = `${key}:${state}`;
      const control = element('button', undefined, 'map-legend-control');
      control.type = 'button';
      control.hidden = true;
      control.dataset.legendKey = id;
      control.setAttribute('aria-pressed', 'false');
      control.setAttribute('aria-controls', plot.id);
      const caption = key === 'network' ? networkLabels[state] : style.label;
      if (caption !== style.label) {
        control.title = style.label;
        control.setAttribute('aria-label', style.label);
      }
      if (key === 'evidence') control.dataset.confidence = state;
      if (key === 'network') control.dataset.networkRole = state;
      if (key === 'simulation') control.dataset.simulationState = state;
      control.append(swatch(key, state, style.symbol ?? (state === 'unconfirmed' ? '?' : '')), element('span', caption));
      control.addEventListener('click', () => select(selected === id ? '' : id));
      buttons.set(id, control);
      entries.push(control);
      section.append(control);
    }
    sections.push({section, entries});
  }
  container.replaceChildren(...sections.map(({section}) => section));

  function select(id) {
    selected = id;
    let links = false;
    let nodes = false;
    for (const mark of marks) {
      if (id && mark.dataset.legendKey === id) {
        mark.dataset.legendMatch = 'true';
        if (mark.classList.contains('map-edge')) links = true;
        else nodes = true;
      } else if (mark.dataset.legendMatch) {
        delete mark.dataset.legendMatch;
      }
    }
    plot.classList.toggle('map-legend-links-active', links);
    plot.classList.toggle('map-legend-nodes-active', nodes);
    for (const [key, control] of buttons) control.setAttribute('aria-pressed', String(key === id));
  }

  function update() {
    const focused = container.contains(document.activeElement) ? document.activeElement : null;
    marks = [...plot.children].filter(mark => mark.dataset.legendKey);
    const present = new Set(marks.map(mark => mark.dataset.legendKey));
    for (const [id, control] of buttons) control.hidden = !present.has(id);
    for (const {section, entries} of sections) section.hidden = entries.every(control => control.hidden);
    container.hidden = sections.every(({section}) => section.hidden);
    select(present.has(selected) ? selected : '');
    if (focused?.hidden) focusFallback();
  }

  function clear() {
    if (!selected) return false;
    select('');
    return true;
  }

  return {update, clear};
}
