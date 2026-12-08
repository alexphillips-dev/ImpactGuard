import {coverageReasonLabel, coverageSourceLabel, coverageStateLabel} from './explorer.js';
import {element, kindLabel} from './presentation.js';
import {branchKey, branchPageSize, cardHeight, cardWidth, compareNodes, edgeKey, exactEdgeIndex, layoutMap, projectMap} from './map-model.js';
import {createMapViewport, maxMapScale, minMapScale} from './map-viewport.js';

const svgNS = 'http://www.w3.org/2000/svg';
const narrowScreen = '(max-width: 760px)';
const labelTop = 22;
const labelBottomPadding = 11;
const directions = ['dependents', 'prerequisites'];
const impactPageSize = 8;
const overviewPageSize = 12;
const kindGroups = new Map([
  ['container', 'Containers'], ['vm', 'Virtual machines'], ['pool', 'Pools'], ['disk', 'Disks'],
  ['share', 'Shares'], ['storage_path', 'Storage paths'], ['network', 'Networks'], ['service', 'Services'],
  ['backup', 'Backups'], ['filesystem', 'Filesystems'], ['device', 'Devices'], ['host', 'Hosts'],
]);
const shareReasons = new Map([
  ['aggregate_share_view', 'This is the aggregate user-share mount.'],
  ['array_only_share_view', 'This path uses the array-only user-share view.'],
  ['path_missing', 'The configured share entry is missing.'],
  ['unsupported_entry_type', 'The share entry is neither a file nor a directory.'],
  ['location_missing', 'Unraid returned no storage location for this entry.'],
  ['location_unreadable', 'ImpactGuard could not read the current share location.'],
  ['multiple_locations', 'Unraid reports multiple storage locations for this entry.'],
  ['location_invalid', 'Unraid returned a location that could not be interpreted.'],
  ['location_unknown', 'The location is outside the known disk and pool inventory.'],
  ['backing_path_missing', 'The matching path is missing from the reported volume.'],
  ['backing_path_type_mismatch', 'The share entry and backing path have different types.'],
  ['exclusive_alias_unverified', 'ImpactGuard could not verify the exclusive share link.'],
]);
const pathReasons = new Map([
  ['invalid_path', 'The configured path could not be checked as a local path.'],
  ['outside_managed_storage', 'The path is outside managed storage.'],
  ['volume_unverified', 'ImpactGuard could not verify the disk or pool.'],
  ['mount_table_unavailable', 'Kernel mount evidence is unavailable.'],
  ['mount_not_found', 'The expected mount could not be found.'],
  ['mount_scope_uncertain', 'A covering mount could not be verified.'],
  ['mount_backing_mismatch', 'Kernel mount evidence and volume inventory differ.'],
  ['symlink', 'A symbolic link prevented verification of the path.'],
  ['path_metadata_unavailable', 'ImpactGuard could not read path metadata.'],
]);
const evidenceSources = new Map([
  ['docker inspect', ['docker']], ['libvirt domain XML', ['libvirt', 'libvirt-dependencies']],
  ['Unraid user share path', ['unraid-shares']],
  ['Unraid disks.ini and kernel mount table', ['unraid-storage', 'storage-path-resolution']],
  ['Unraid exclusive share and kernel mount table', ['unraid-shares', 'unraid-storage', 'storage-path-resolution']],
  ['Unraid share entry location and kernel mount table', ['unraid-shares', 'unraid-storage', 'storage-path-resolution']],
]);
const confidenceValues = new Set(['observed', 'inferred']);
const dateFormat = new Intl.DateTimeFormat(undefined, {dateStyle: 'medium', timeStyle: 'short'});

function confidenceOf(edge) {
  return confidenceValues.has(edge.confidence) ? edge.confidence : 'unknown';
}

function dateLabel(value) {
  const date = Date.parse(value);
  return Number.isFinite(date) ? dateFormat.format(date) : '';
}

function button(label, click, className = 'secondary') {
  const item = element('button', label, className);
  item.type = 'button';
  item.addEventListener('click', click);
  return item;
}

function svgElement(tag, attributes, label) {
  const item = document.createElementNS(svgNS, tag);
  for (const [name, value] of Object.entries(attributes)) item.setAttribute(name, String(value));
  if (label !== undefined) item.textContent = label;
  return item;
}

function svgControl(attributes, title, click) {
  const control = svgElement('g', {role: 'button', tabindex: 0, 'aria-label': title, ...attributes});
  control.append(svgElement('title', {}, title));
  control.addEventListener('click', click);
  control.addEventListener('keydown', event => {
    if (!['Enter', ' '].includes(event.key)) return;
    event.preventDefault();
    click();
  });
  return control;
}

function connection(from, to, offset) {
  if (from.x === to.x && from.y === to.y) {
    const x = from.x + cardWidth / 2;
    const y = from.y;
    const loop = 45 + Math.abs(offset);
    return {path: `M ${x} ${y - 8} C ${x + loop} ${y - loop}, ${x + loop} ${y + loop}, ${x + 3} ${y + 8}`, badgeX: x + loop * 0.7, badgeY: y};
  }
  if (Math.abs(to.x - from.x) < cardWidth && Math.abs(to.y - from.y) > (from.height + to.height) / 2 + 3) {
    const direction = Math.sign(to.y - from.y);
    const start = from.y + direction * from.height / 2;
    const end = to.y - direction * (to.height / 2 + 3);
    const middle = (start + end) / 2;
    const x1 = from.x + offset;
    const x2 = to.x + offset;
    return {path: `M ${x1} ${start} C ${x1} ${middle}, ${x2} ${middle}, ${x2} ${end}`, badgeX: (x1 + x2) / 2, badgeY: middle};
  }
  if (from.x === to.x) {
    const x = from.x + cardWidth / 2;
    const bend = x + 23 + Math.abs(offset);
    return {
      path: `M ${x} ${from.y} C ${bend} ${from.y}, ${bend} ${to.y}, ${x + 3} ${to.y}`,
      badgeX: bend, badgeY: (from.y + to.y) / 2,
    };
  }
  const direction = Math.sign(to.x - from.x);
  const start = from.x + direction * cardWidth / 2;
  const end = to.x - direction * (cardWidth / 2 + 3);
  const middle = (start + end) / 2;
  const y1 = from.y + offset;
  const y2 = to.y + offset;
  return {path: `M ${start} ${y1} C ${middle} ${y1}, ${middle} ${y2}, ${end} ${y2}`, badgeX: middle, badgeY: (y1 + y2) / 2};
}

export function createDependencyMap(root, {selectComponent, containerIconURL}) {
  const find = id => root.querySelector(`#${id}`);
  const diagram = find('map-diagram');
  const svg = find('network-svg');
  const plot = find('network-plot');
  const evidence = find('map-evidence');
  const peerList = find('graph-components');
  const relationshipList = find('graph-relations');
  const overview = find('map-overview');
  const impactPanel = find('map-impacts');
  const confidence = find('map-confidence');
  const relation = find('map-relation');
  const zoomOut = find('map-zoom-out');
  const zoomIn = find('map-zoom-in');
  const zoomStatus = find('map-zoom-status');
  const media = window.matchMedia(narrowScreen);
  const modeButtons = [...find('map-mode').querySelectorAll('[data-map-mode]')];
  const expansions = new Map();
  const slots = new Map();
  const controls = new Map();
  const movedCards = new Map();
  const diagramCards = new Map();
  const diagramConnections = new Map();
  const groupsOpen = new Set(['pool']);
  const groupPages = new Map();
  let index = {nodes: new Map(), connected: new Map()};
  let edges = new Map();
  let groups = new Map();
  let facts = {coverage: []};
  let coverage = new Map();
  let selection = '';
  let inspection = null;
  let report = null;
  let trace = null;
  let highlights = new Set();
  let highlightedNodes = new Set();
  let impactPage = impactPageSize;
  let projection;
  let layout;
  let mode;
  let display = media.matches ? 'list' : 'diagram';
  const viewport = createMapViewport(diagram, svg, plot, {moveNode, onScale: updateZoomControls});

  function edgeSources(edge) {
    const ids = new Set();
    for (const item of edge.evidence ?? []) {
      if (coverage.has(item.source)) ids.add(item.source);
      for (const source of evidenceSources.get(item.source) ?? []) ids.add(source);
    }
    return [...ids].map(id => coverage.get(id)).filter(Boolean);
  }

  function nodeSources(node) {
    const sources = {
      container: ['docker'], network: [node.attributes?.namespace === 'libvirt' ? 'libvirt' : 'docker'],
      vm: ['libvirt'], share: ['unraid-shares'], pool: ['unraid-storage'], disk: ['unraid-storage'],
      storage_path: ['storage-path-resolution'],
    };
    return (Object.hasOwn(sources, node.kind) ? sources[node.kind] : []).map(id => coverage.get(id)).filter(Boolean);
  }

  function stale(sources) {
    return facts.captureState === 'stale' || (report?.capture_freshness ?? report?.freshness) === 'stale' || sources.some(source => source.stale === true);
  }

  function edgeName(edge) {
    return `${index.nodes.get(edge.from).name} → ${index.nodes.get(edge.to).name} · ${kindLabel(edge.relation)} · ${confidenceOf(edge)}`;
  }

  function controlsFor(type, key, control) {
    const id = `${type}:${key}`;
    if (!controls.has(id)) controls.set(id, []);
    controls.get(id).push(control);
  }

  function syncInspection() {
    for (const [key, matches] of controls) {
      const pressed = inspection && key === `${inspection.type}:${inspection.key}`;
      for (const match of matches) match.setAttribute('aria-pressed', String(Boolean(pressed)));
    }
  }

  function inspect(type, key, moveFocus = false) {
    inspection = {type, key};
    syncInspection();
    renderEvidence();
    if (moveFocus) find('map-evidence-heading').focus();
  }

  function focusComponent(id, restoreFocus) {
    if (mode === 'overview') {
      mode = display;
      setVisibility();
    }
    selectComponent(id, restoreFocus || display);
  }

  function drawEdge(key, edge, offset) {
    const isStale = stale(edgeSources(edge));
    const confidence = confidenceOf(edge);
    const group = svgControl({
      class: 'map-edge', 'data-edge-from': edge.from, 'data-edge-to': edge.to, 'data-edge-relation': edge.relation,
      'data-confidence': confidence, 'data-stale': isStale, 'data-highlighted': highlights.has(key),
      'data-active-path': projection.active.has(key),
    }, `${edgeName(edge)}${isStale ? ' · stale evidence' : ''}`, () => inspect('edge', key, media.matches));
    const hit = svgElement('path', {class: 'edge-hit', 'aria-hidden': true});
    const line = svgElement('path', {class: 'edge-line', 'marker-end': `url(#ig-${confidence}-arrow)`, 'aria-hidden': true});
    const badge = isStale ? svgElement('circle', {r: 4, class: 'map-stale-edge', 'aria-hidden': true}) : null;
    group.append(hit, line);
    if (badge) group.append(badge);
    const update = () => {
      const geometry = connection(layout.positions.get(edge.from), layout.positions.get(edge.to), offset);
      hit.setAttribute('d', geometry.path);
      line.setAttribute('d', geometry.path);
      badge?.setAttribute('cx', geometry.badgeX);
      badge?.setAttribute('cy', geometry.badgeY);
    };
    for (const id of new Set([edge.from, edge.to])) {
      if (!diagramConnections.has(id)) diagramConnections.set(id, []);
      diagramConnections.get(id).push(update);
    }
    update();
    controlsFor('edge', key, group);
    return group;
  }

  function drawNode(id, node, label) {
    const position = layout.positions.get(id);
    const isStale = stale(nodeSources(node));
    const active = trace?.path?.includes(id) === true;
    const group = svgControl({
      class: 'map-node', 'data-node-id': id, 'data-layer': position.layer, 'data-anchor': id === selection,
      'data-highlighted': highlightedNodes.has(id), 'data-active-path': active, 'data-stale': isStale, 'data-kind': node.kind,
    }, `${node.name} · ${kindLabel(node.kind)}${isStale ? ' · stale evidence' : ''}`, () => inspect('node', id, media.matches));
    group.append(svgElement('rect', {width: cardWidth, height: position.height, rx: 7, class: 'map-node-box', 'aria-hidden': true}));
    const kind = `${kindLabel(node.kind)}${isStale ? ' · stale' : ''}`;
    if (node.kind === 'container') {
      const fallback = svgElement('path', {
        class: 'map-node-icon-fallback', transform: 'translate(10 14)',
        d: 'M10 2l8 4.5v8.5l-8 4.5-8-4.5V6.5z M2 6.5l8 4.5 8-4.5 M10 11v8.5', 'aria-hidden': true,
      });
      group.append(fallback);
      if (containerIconURL && /^[A-Za-z0-9][A-Za-z0-9_.-]{0,245}$/.test(node.name)) {
        const icon = svgElement('image', {x: 10, y: 14, width: 21, height: 21, class: 'map-node-icon', 'aria-hidden': true});
        icon.addEventListener('load', () => fallback.setAttribute('visibility', 'hidden'), {once: true});
        icon.addEventListener('error', () => icon.remove(), {once: true});
        icon.setAttribute('href', containerIconURL(node.name));
        group.append(icon);
      }
    } else {
      group.append(svgElement('circle', {cx: 12, cy: 13.5, r: 3, class: 'map-kind-dot', 'aria-hidden': true}));
    }
    group.append(svgElement('text', {x: node.kind === 'container' ? label.x : 21, y: 17, class: 'map-node-kind', 'aria-hidden': true}, kind));
    const name = svgElement('foreignObject', {
      x: label.x, y: labelTop, width: label.width, height: label.height, overflow: 'visible', 'aria-hidden': true,
    });
    name.append(label.element);
    group.append(name);
    controlsFor('node', id, group);
    diagramCards.set(id, group);
    positionCard(group, position);
    return group;
  }

  function positionCard(card, {x, y, height}) {
    card.setAttribute('transform', `translate(${x - cardWidth / 2} ${y - height / 2})`);
  }

  function moveNode(id, dx, dy) {
    const position = layout?.positions.get(id);
    if (!position) return;
    position.x += dx;
    position.y += dy;
    movedCards.set(id, {x: position.x, y: position.y});
    positionCard(diagramCards.get(id), position);
    for (const update of diagramConnections.get(id) ?? []) update();
  }

  function diagramBounds() {
    const bounds = {left: layout.left, top: 0, right: layout.left + layout.width, bottom: layout.height};
    for (const {x, y, height} of layout.positions.values()) {
      bounds.left = Math.min(bounds.left, x - cardWidth / 2);
      bounds.right = Math.max(bounds.right, x + cardWidth / 2);
      bounds.top = Math.min(bounds.top, y - height / 2);
      bounds.bottom = Math.max(bounds.bottom, y + height / 2);
    }
    return bounds;
  }

  function measureLabels(nodes) {
    const labels = new Map();
    if (!nodes.size) return labels;
    // Measure the rendered wrapping in one batch, including while Diagram is hidden in List view.
    const probe = element('div', undefined, 'map-label-measure');
    probe.setAttribute('aria-hidden', 'true');
    for (const [id, {node}] of nodes) {
      const x = node.kind === 'container' ? 38 : 11;
      const width = cardWidth - x - 10;
      const name = element('div', node.name, 'map-node-name');
      name.dir = 'auto';
      name.style.width = `${width}px`;
      labels.set(id, {x, width, element: name});
      probe.append(name);
    }
    root.append(probe);
    for (const label of labels.values()) label.height = label.element.offsetHeight;
    probe.remove();
    return labels;
  }

  function drawDiagram() {
    const content = document.createDocumentFragment();
    const labels = measureLabels(projection.nodes);
    const heights = new Map([...labels].map(([id, label]) => [id, Math.max(cardHeight, labelTop + label.height + labelBottomPadding)]));
    layout = layoutMap(projection.nodes, slots, heights);
    diagramCards.clear();
    diagramConnections.clear();
    for (const [id, position] of layout.positions) Object.assign(position, movedCards.get(id));
    const pairs = new Map();
    for (const pair of projection.edges) {
      const [, edge] = pair;
      const endpoints = JSON.stringify([edge.from, edge.to].sort());
      if (!pairs.has(endpoints)) pairs.set(endpoints, []);
      pairs.get(endpoints).push(pair);
    }
    for (const samePair of pairs.values()) {
      for (const [i, [key, edge]] of samePair.entries()) {
        content.append(drawEdge(key, edge, (i - (samePair.length - 1) / 2) * Math.min(8, 33 / samePair.length)));
      }
    }
    for (const [id, {node}] of projection.nodes) content.append(drawNode(id, node, labels.get(id)));
    plot.replaceChildren(content);
    plot.classList.toggle('map-links-muted', Boolean(trace));
    if (layout.positions.size) viewport.setBounds(diagramBounds());
  }

  function renderList() {
    const lanes = element('div', undefined, 'map-list-lanes');
    for (const [label, sign] of [['Dependents', -1], ['Selected component', 0], ['Prerequisites', 1]]) {
      const column = element('div');
      const list = element('ul');
      column.append(element('h3', label), list);
      let count = 0;
      for (const [id, {node, layer}] of projection.nodes) {
        if (Math.sign(layer) !== sign) continue;
        count += 1;
        const item = element('li');
        const entry = button(`${node.name} · ${kindLabel(node.kind)}${stale(nodeSources(node)) ? ' · stale' : ''}`,
          () => inspect('node', id, media.matches), 'component-button');
        entry.dataset.nodeId = id;
        entry.dataset.layer = layer;
        entry.dataset.anchor = String(id === selection);
        entry.dataset.highlighted = String(highlightedNodes.has(id));
        controlsFor('node', id, entry);
        item.append(entry);
        list.append(item);
      }
      if (sign !== 0 && !count) list.append(element('li', 'None shown', 'impact-note'));
      lanes.append(column);
    }
    peerList.replaceChildren(lanes);
    relationshipList.replaceChildren();
    for (const [key, edge] of projection.edges) {
      const isStale = stale(edgeSources(edge));
      const row = element('li');
      const entry = button(`${edgeName(edge)}${isStale ? ' · stale' : ''}`, () => inspect('edge', key, media.matches), 'component-button');
      Object.assign(entry.dataset, {
        edgeFrom: edge.from, edgeTo: edge.to, edgeRelation: edge.relation, confidence: confidenceOf(edge),
        stale: String(isStale), highlighted: String(highlights.has(key)), activePath: String(projection.active.has(key)),
      });
      controlsFor('edge', key, entry);
      row.append(entry);
      relationshipList.append(row);
    }
    if (!projection.edges.length) relationshipList.append(element('li', 'No matching relationships in this view.', 'impact-note'));
  }

  function branchControls(parent, id) {
    for (const direction of directions) {
      const key = branchKey(id, direction);
      const {remaining, total, blocked} = projection.branch(id, direction);
      const expanded = expansions.get(key);
      if (remaining > 0 && !blocked) {
        const expand = button(`Show ${remaining} more ${direction}`, () => {
          const previousCount = expanded?.count ?? (id === selection ? branchPageSize : 0);
          expansions.set(key, {id, direction, count: Math.min(total, previousCount + branchPageSize)});
          renderTopology();
          restoreBranchFocus(id, direction);
        });
        expand.dataset.expandNode = id;
        expand.dataset.expandDirection = direction;
        parent.append(expand);
      }
      if (remaining > 0 && blocked && id === selection) parent.append(element('span', `${remaining} additional ${direction} beyond the display limit`));
      if (expanded) {
        const collapse = button(`Collapse ${direction}`, () => {
          expansions.delete(key);
          renderTopology();
          restoreBranchFocus(id, direction);
        });
        collapse.dataset.collapseDirection = direction;
        collapse.dataset.expandNode = id;
        parent.append(collapse);
      }
    }
  }

  function restoreBranchFocus(id, direction) {
    const matches = [...root.querySelectorAll('[data-expand-node]')].filter(item => item.dataset.expandNode === id);
    const next = matches.find(item => item.dataset.expandDirection === direction) ?? matches.find(item => item.dataset.collapseDirection === direction);
    (next ?? find('map-evidence-heading')).focus();
  }

  function sourceDetails(parent, sources) {
    if (stale(sources)) parent.append(element('span', 'Stale evidence', 'map-status map-status-stale'));
    if (!sources.length) return;
    const list = element('ul', undefined, 'map-evidence-list');
    for (const source of sources) {
      const row = element('li');
      const reason = coverageReasonLabel(source.reason);
      const status = ['complete', 'partial', 'unavailable', 'demo'].includes(source.status) ? source.status : 'unknown';
      row.append(element('strong', coverageSourceLabel(source.source)), document.createTextNode(` · ${status}${reason ? ` · ${reason}` : ''}${source.stale === true ? ' · stale' : ''}`));
      const date = dateLabel(source.last_success_at ?? source.observed_at);
      if (date) row.append(element('p', `Observed ${date}`));
      list.append(row);
    }
    parent.append(list);
  }

  function renderEdgeEvidence(edge) {
    const content = document.createDocumentFragment();
    content.append(element('h4', kindLabel(edge.relation)), element('p', `${index.nodes.get(edge.from).name} → ${index.nodes.get(edge.to).name}`),
      element('span', confidenceOf(edge), `confidence confidence-${confidenceOf(edge)}`));
    sourceDetails(content, edgeSources(edge));
    const list = element('ul', undefined, 'map-evidence-list');
    for (const item of (edge.evidence ?? []).slice(0, 12)) {
      const row = element('li');
      row.append(element('strong', item.source || 'Source unavailable'), element('p', item.detail || 'No evidence detail was recorded.'),
        element('small', dateLabel(item.observed_at) || 'Observation time unavailable'));
      list.append(row);
    }
    if (list.children.length) content.append(list);
    if ((edge.evidence?.length ?? 0) > 12) content.append(element('p', `${edge.evidence.length - 12} additional evidence records.`));
    return content;
  }

  function renderNodeEvidence(node) {
    const content = document.createDocumentFragment();
    const attributes = node.attributes ?? {};
    const actions = element('div', undefined, 'map-inspector-actions');
    content.append(element('h4', node.name), element('p', kindLabel(node.kind)));
    if (node.kind === 'storage_path') {
      const observed = attributes.storage_resolution === 'verified';
      const virtual = attributes.storage_resolution === 'virtual_share';
      const possible = virtual && (index.connected.get(node.id) ?? []).some(edge => edge.from === node.id && edge.relation === 'hosted_on' && edge.confidence === 'inferred');
      const state = observed ? 'Physically verified' : possible ? 'Share-level · possible backing' : virtual ? 'Share-level'
        : attributes.storage_resolution === 'missing' ? 'Path missing' : 'Physical backing unknown';
      content.append(element('span', state, 'map-status'));
      const code = virtual ? attributes.storage_share_backing_reason : attributes.storage_unresolved_reason;
      const reason = (virtual ? shareReasons.get(code) : undefined) ?? pathReasons.get(code);
      if (reason) content.append(element('p', reason));
      else if (virtual && !possible) content.append(element('p', 'This snapshot has no recorded backing reason for this path.'));
    }
    sourceDetails(content, nodeSources(node));
    if (node.id !== selection) {
      const focus = button('Focus component', () => focusComponent(node.id));
      focus.dataset.focusTarget = node.id;
      actions.append(focus);
      branchControls(actions, node.id);
    }
    if (actions.children.length) content.append(actions);
    return content;
  }

  function renderImpactEvidence(impact) {
    const content = document.createDocumentFragment();
    content.append(element('h4', impact.name ?? index.nodes.get(impact.id)?.name ?? 'Affected component'),
      element('p', `${confidenceOf({confidence: impact.classification})} path`, `confidence confidence-${confidenceOf({confidence: impact.classification})}`));
    if (impact.assumption) content.append(element('p', impact.assumption));
    const steps = element('ol', undefined, 'map-path-steps');
    const hops = Array.isArray(impact.hops) ? impact.hops : [];
    let recorded = 0;
    for (const hop of hops) {
      if (!hop) continue;
      const key = edgeKey(hop);
      const edge = edges.get(key);
      if (!edge) continue;
      recorded += 1;
      const step = element('li');
      step.append(button(edgeName(edge), () => inspect('edge', key, true), 'component-button'));
      steps.append(step);
    }
    if (recorded) content.append(steps);
    if (impact.path_truncated === true) content.append(element('p', '… The report abbreviated this path. Only recorded links are shown.'));
    if (!recorded) content.append(element('p', 'Link-by-link evidence is unavailable for this path.'));
    else if (projection.active.size < recorded) content.append(element('p', 'The diagram filters hide some of these links.'));
    return content;
  }

  function renderEvidence() {
    const node = inspection?.type === 'node' ? index.nodes.get(inspection.key) : null;
    const edge = inspection?.type === 'edge' ? edges.get(inspection.key) : null;
    evidence.replaceChildren(node ? renderNodeEvidence(node) : edge ? renderEdgeEvidence(edge)
      : inspection?.type === 'impact' && trace ? renderImpactEvidence(trace) : element('p', 'Select a component or a relationship.'));
  }

  function renderImpacts() {
    const impacts = Array.isArray(report?.impacts) ? report.impacts : [];
    impactPanel.hidden = !report;
    impactPanel.replaceChildren();
    if (!report) return;
    const actions = element('div', undefined, 'map-impact-buttons');
    for (const impact of impacts.slice(0, impactPage)) {
      if (!index.nodes.has(impact.id)) continue;
      const control = button(index.nodes.get(impact.id).name, () => focusImpact(impact.id), 'component-button');
      control.dataset.impactId = impact.id;
      control.setAttribute('aria-pressed', String(trace?.id === impact.id));
      actions.append(control);
    }
    if (impacts.length > impactPage) actions.append(button('Show more affected components', () => {
      const firstNew = impacts[impactPage]?.id;
      impactPage += impactPageSize;
      renderImpacts();
      [...impactPanel.querySelectorAll('[data-impact-id]')].find(item => item.dataset.impactId === firstNew)?.focus();
    }));
    if (trace) actions.append(button('Clear path highlight', () => {
      const id = trace.id;
      trace = null;
      inspection = {type: 'node', key: selection};
      renderTopology();
      [...impactPanel.querySelectorAll('[data-impact-id]')].find(item => item.dataset.impactId === id)?.focus();
    }));
    const count = Number.isSafeInteger(report.observed_count) && Number.isSafeInteger(report.inferred_count) ? report.observed_count + report.inferred_count : impacts.length;
    impactPanel.append(element('h3', `Change impact · ${count} potentially affected`), actions);
    if (report.coverage_state) impactPanel.append(element('p', coverageStateLabel(report.coverage_state)));
    if (report.details_limited === true) impactPanel.append(element('p', 'The report includes a limited number of detailed paths.'));
  }

  function renderOverview() {
    const grid = element('div', undefined, 'map-overview-grid');
    for (const [kind, nodes] of groups) {
      const group = element('details', undefined, 'map-overview-group');
      group.dataset.overviewKind = kind;
      group.open = groupsOpen.has(kind);
      const summary = element('summary', `${kindGroups.get(kind) ?? kindLabel(kind)} · ${nodes.length}`);
      const list = element('ul', undefined, 'map-overview-items');
      const pagination = element('div', undefined, 'map-overview-pages');
      const fill = (focusId = '') => {
        list.replaceChildren();
        pagination.replaceChildren();
        if (!group.open) return;
        const start = groupPages.get(kind) ?? 0;
        const limit = Math.min(start + overviewPageSize, nodes.length);
        for (const node of nodes.slice(start, limit)) {
          const row = element('li');
          const entry = button(node.name, () => focusComponent(node.id), 'component-button');
          entry.dataset.overviewNode = node.id;
          row.append(entry);
          list.append(row);
          if (node.id === focusId) entry.focus();
        }
        if (nodes.length <= overviewPageSize) return;
        const changePage = offset => {
          groupPages.set(kind, offset);
          fill(nodes[offset].id);
        };
        if (start > 0) pagination.append(button('Previous', () => changePage(start - overviewPageSize)));
        pagination.append(element('span', `${start + 1}–${limit} of ${nodes.length}`));
        if (limit < nodes.length) pagination.append(button('Next', () => changePage(limit)));
      };
      group.addEventListener('toggle', () => {
        if (group.open) groupsOpen.add(kind);
        else groupsOpen.delete(kind);
        fill();
      });
      group.append(summary, list, pagination);
      grid.append(group);
      fill();
    }
    overview.replaceChildren(groups.size ? grid : element('p', 'No captured resources are available.'));
  }

  function setVisibility() {
    const view = mode ?? display;
    const hasSelection = index.nodes.has(selection);
    find('map-topology').hidden = view === 'overview';
    overview.hidden = view !== 'overview';
    diagram.hidden = !hasSelection || view !== 'diagram';
    svg.toggleAttribute('hidden', diagram.hidden);
    find('graph-alternative').hidden = !hasSelection || view !== 'list';
    find('graph-empty').hidden = hasSelection;
    find('map-zoom').hidden = !hasSelection || view !== 'diagram';
    for (const button of modeButtons) button.setAttribute('aria-pressed', String(button.dataset.mapMode === view));
  }

  function updateZoomControls(scale) {
    zoomStatus.textContent = `${Math.round(scale * 100)}%`;
    zoomOut.disabled = !selection || scale <= minMapScale;
    zoomIn.disabled = !selection || scale >= maxMapScale;
  }

  function renderTopology() {
    viewport.cancelDrag();
    setVisibility();
    const filter = {confidence: confidence.value, relation: relation.value};
    projection = projectMap(index, edges, selection, filter, expansions, trace, highlights);
    controls.clear();
    drawDiagram();
    renderList();
    const branches = find('map-branches');
    branches.replaceChildren();
    if (selection) branchControls(branches, selection);
    const visibleCount = projection.nodes.size;
    const constrained = projection.totalEdges > projection.edges.length;
    const scope = selection ? `${visibleCount} ${visibleCount === 1 ? 'component' : 'components'} · ${projection.edges.length} ${projection.edges.length === 1 ? 'relationship' : 'relationships'}`
      : 'Choose a component to explore';
    find('graph-scope').textContent = constrained ? `${scope} · ${projection.totalEdges - projection.edges.length} relationships hidden by the display limit` : scope;
    find('map-fit').disabled = !visibleCount;
    confidence.disabled = !visibleCount;
    relation.disabled = !visibleCount;
    if (inspection?.type === 'node' && !projection.nodes.has(inspection.key)) inspection = selection ? {type: 'node', key: selection} : null;
    syncInspection();
    renderEvidence();
    renderImpacts();
  }

  function updateCoverage() {
    coverage = new Map((facts.coverage ?? []).map(source => [source.source, source]));
    if (Array.isArray(report?.coverage)) {
      for (const source of report.coverage) {
        if (typeof source?.source === 'string') coverage.set(source.source, source);
      }
    }
  }

  function setSnapshot(graph, nextIndex, snapshotFacts) {
    index = nextIndex;
    facts = snapshotFacts;
    edges = exactEdgeIndex(graph, index);
    groups = new Map();
    for (const node of graph.nodes) {
      if (!groups.has(node.kind)) groups.set(node.kind, []);
      groups.get(node.kind).push(node);
    }
    const kinds = [...new Set([...kindGroups.keys(), ...groups.keys()])];
    groups = new Map(kinds.filter(kind => groups.has(kind)).map(kind => [kind, groups.get(kind).sort(compareNodes)]));
    const previous = relation.value;
    const types = [...new Set([...edges.values()].map(edge => edge.relation))].sort();
    relation.replaceChildren(new Option('All', ''), ...types.map(type => new Option(kindLabel(type), type)));
    relation.value = types.includes(previous) ? previous : '';
    expansions.clear();
    slots.clear();
    groupPages.clear();
    for (const id of movedCards.keys()) {
      if (!index.nodes.has(id)) movedCards.delete(id);
    }
    renderOverview();
    setReport(null);
  }

  function setSelection(id, restoreFocus) {
    const next = index.nodes.has(id) ? id : '';
    if (next !== selection) {
      selection = next;
      inspection = next ? {type: 'node', key: next} : null;
      expansions.clear();
      slots.clear();
      movedCards.clear();
      viewport.reset();
      setReport(null);
    } else {
      renderTopology();
    }
    if (restoreFocus) {
      const container = restoreFocus === 'list' ? peerList : plot;
      const targets = container.querySelectorAll('[data-node-id]');
      [...targets].find(item => item.dataset.nodeId === next)?.focus();
    }
  }

  function setReport(value) {
    report = value?.selected?.id === selection ? value : null;
    trace = null;
    highlights = new Set();
    highlightedNodes = new Set();
    impactPage = impactPageSize;
    if (inspection?.type === 'impact') inspection = {type: 'node', key: selection};
    for (const impact of Array.isArray(report?.impacts) ? report.impacts : []) {
      for (const hop of Array.isArray(impact?.hops) ? impact.hops : []) {
        if (!hop) continue;
        const key = edgeKey(hop);
        if (!edges.has(key)) continue;
        highlights.add(key);
        highlightedNodes.add(hop.from);
        highlightedNodes.add(hop.to);
      }
    }
    updateCoverage();
    renderTopology();
  }

  function focusImpact(id) {
    const selectedImpact = report?.impacts?.find(impact => impact.id === id);
    if (!selectedImpact || !index.nodes.has(id)) return false;
    trace = selectedImpact;
    inspection = {type: 'impact', key: id};
    if (mode === 'overview') mode = display;
    renderTopology();
    find('map-evidence-heading').focus();
    return true;
  }

  for (const control of modeButtons) {
    control.addEventListener('click', () => {
      mode = control.dataset.mapMode;
      if (mode !== 'overview') display = mode;
      renderTopology();
    });
  }
  media.addEventListener('change', () => {
    if (mode) return;
    display = media.matches ? 'list' : 'diagram';
    renderTopology();
  });
  for (const input of [confidence, relation]) input.addEventListener('change', renderTopology);
  zoomOut.addEventListener('click', () => viewport.zoomBy(0.8));
  zoomIn.addEventListener('click', () => viewport.zoomBy(1.25));
  find('map-fit').addEventListener('click', () => {
    if (!layout?.positions.size) return;
    viewport.setBounds(diagramBounds());
    viewport.fit();
  });
  renderTopology();

  return {setSnapshot, setSelection, setReport, focusImpact, focusComponent};
}
