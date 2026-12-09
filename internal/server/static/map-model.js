import {locale} from './i18n.js';

const laneGap = 56;
const rowHeight = 68;
const denseLayerSize = 10;
const groupGap = 14;
const hubColumnGap = 20;
const layoutPadding = 28;
const anchorY = 128;
const layoutAspectRatio = 1.6;
export const minCardWidth = 174;
export const cardHeight = 49;

export function edgeKey(edge) {
  const fields = [edge.from, edge.to, edge.relation, edge.confidence];
  if (edge.savedTemplateId) fields.push(edge.savedTemplateId);
  return JSON.stringify(fields);
}

export const networkRoles = ['live', 'configured', 'template', 'unconfirmed'];

export function isTemplateConnection(edge, nodes) {
  return Boolean(edge.savedTemplateId || nodes.get(edge.from)?.kind === 'docker_template');
}

export function networkRole(edge, nodes, liveNetworks) {
  const target = nodes.get(edge.to);
  if (target?.kind !== 'network' || !['attached_to', 'configured_for'].includes(edge.relation)) return;
  if (edge.evidence?.some(item => item.source === 'Docker unresolved network reference')
    || target.id.startsWith('docker-network-name:') || target.attributes?.namespace === 'docker-template'
    || edge.confidence !== 'observed') return 'unconfirmed';
  const workload = nodes.get(edge.from);
  if (edge.relation === 'attached_to') {
    if (workload?.kind === 'container') return 'live';
    if (workload?.kind === 'vm' && target.attributes?.manager === 'libvirt'
      && !['shut off', 'crashed'].includes(workload.attributes?.state)
      && edge.evidence?.some(item => item.source === 'libvirt domain XML'
        && item.detail?.endsWith(' in the current definition.'))) return 'live';
  }
  const inventory = target.attributes?.docker_network_inventory;
  if (inventory === 'missing' || target.attributes?.namespace === 'docker' && target.id.startsWith('docker-network:')
    && inventory !== 'present' && !liveNetworks?.has(edge.to)) return 'unconfirmed';
  if (isTemplateConnection(edge, nodes)) return 'template';
  return 'configured';
}

export function networkLinkRoles(edge, nodes, liveNetworks) {
  const role = networkRole(edge, nodes, liveNetworks);
  if (!role) return [];
  if (role === 'unconfirmed' && isTemplateConnection(edge, nodes)) return [role, 'template'];
  if (role === 'unconfirmed' && edge.relation === 'configured_for') return [role, 'configured'];
  return [role];
}

export function liveNetworkIDs(edges, nodes) {
  const ids = new Set();
  for (const edge of edges) {
    if (networkRole(edge, nodes) === 'live') ids.add(edge.to);
  }
  return ids;
}

function isWorkloadPathConnection(edge, nodes) {
  if (nodes.get(edge.to)?.kind !== 'storage_path') return false;
  const kind = nodes.get(edge.from)?.kind;
  if (kind === 'vm') return edge.relation === 'disk_on' || edge.relation === 'configured_for';
  return kind === 'container'
    && (edge.relation === 'mounts' || edge.relation === 'configured_for' && Boolean(edge.savedTemplateId));
}

// Group equivalent endpoints after filtering while preserving the exact
// relationships used for evidence, analysis traces, and simulation state.
export function groupConnections(entries, nodes, liveNetworks) {
  const visible = new Map();
  const grouped = new Map();
  for (const [key, edge] of entries) {
    const roles = networkLinkRoles(edge, nodes, liveNetworks);
    const [role] = roles;
    const kind = role ? 'network-connection' : isWorkloadPathConnection(edge, nodes) ? 'storage-connection' : '';
    if (!kind) {
      visible.set(key, edge);
      continue;
    }
    const pair = JSON.stringify([edge.from, edge.to, kind]);
    if (!grouped.has(pair)) {
      grouped.set(pair, []);
      visible.set(pair, null);
    }
    grouped.get(pair).push({key, edge, role, roles});
  }
  const aliases = new Map();
  for (const [pair, members] of grouped) {
    const roles = networkRoles.filter(role => members.some(member => member.role === role));
    const networkRole = roles[0];
    const preferred = networkRole ? members.filter(member => member.role === networkRole)
      : members.filter(({edge}) => edge.relation === 'mounts' || edge.relation === 'disk_on');
    const candidates = preferred.length ? preferred : members;
    const primary = candidates.find(member => member.edge.confidence === 'observed') ?? candidates[0];
    const ordered = networkRole ? members : [primary, ...members.filter(member => member !== primary)];
    const connection = {...primary.edge, members: ordered, evidence: ordered.flatMap(member => member.edge.evidence ?? [])};
    if (networkRole) {
      for (const role of networkRoles) {
        if (!roles.includes(role) && members.some(member => member.roles.includes(role))) roles.push(role);
      }
      Object.assign(connection, {networkRole, networkRoles: roles});
    }
    visible.set(pair, connection);
    for (const {key} of members) aliases.set(key, pair);
  }
  return {edges: [...visible], aliases, byKey: visible};
}

const names = new Intl.Collator(locale, {numeric: true, sensitivity: 'base'});

export function compareNodes(a, b) {
  return names.compare(a.name, b.name) || names.compare(a.kind, b.kind) || a.id.localeCompare(b.id, 'en');
}

function matchingEdge(edge, filter) {
  return (!filter.confidence || edge.confidence === filter.confidence) && (!filter.relation || edge.relation === filter.relation);
}

export function exactEdgeIndex(graph, index) {
  const groups = new Map();
  for (const edge of graph.edges) {
    if (!index.nodes.has(edge.from) || !index.nodes.has(edge.to)) continue;
    const key = edgeKey(edge);
    const previous = groups.get(key);
    if (previous) {
      for (const item of edge.evidence ?? []) previous.evidence.push(item);
    } else {
      groups.set(key, {...edge, evidence: [...(edge.evidence ?? [])]});
    }
  }
  return groups;
}

function walkMap(index, selected, includeEdge, hidden = new Set()) {
  const nodes = new Map([[selected, {node: index.nodes.get(selected), layer: 0}]]);
  const reachable = {dependents: new Set(), prerequisites: new Set()};
  // Walk each direction separately so a shared prerequisite never brings in unrelated peers.
  for (const [start, end, step] of [['to', 'from', -1], ['from', 'to', 1]]) {
    const queue = [{id: selected, layer: 0}];
    const visited = step < 0 ? reachable.dependents : reachable.prerequisites;
    visited.add(selected);
    for (const {id, layer} of queue) {
      for (const edge of index.connected.get(id) ?? []) {
        if (edge[start] !== id || visited.has(edge[end]) || hidden.has(edge[end]) || !includeEdge(edge)) continue;
        const next = edge[end];
        const nextLayer = layer + step;
        visited.add(next);
        queue.push({id: next, layer: nextLayer});
        const known = nodes.get(next);
        // A cycle can make a component reachable from both sides. Draw it once at the closest distance.
        if (!known || Math.abs(known.layer) > Math.abs(nextLayer)) {
          nodes.set(next, {node: index.nodes.get(next), layer: nextLayer});
        }
      }
    }
  }
  return {nodes, reachable};
}

export function projectMap(index, edges, selected, filter, trace, highlighted, isHidden, simulation) {
  const visible = new Map();
  const active = new Set();
  if (!index.nodes.has(selected)) {
    return {nodes: new Map(), edges: [], active, reachable: {dependents: new Set(), prerequisites: new Set()},
      hidden: new Set(), hiddenCount: 0};
  }
  const includeEdge = edge => matchingEdge(edge, filter);
  function walk(include, hidden = new Set()) {
    const result = walkMap(index, selected, include, hidden);
    for (const target of simulation?.targets ?? []) {
      if (target === selected || hidden.has(target) || !index.nodes.has(target)) continue;
      // Earlier active actions can be unrelated to the selected step. Show
      // their simulated links without traversing unrelated inventory.
      const branch = walkMap(index, target, edge => include(edge) && simulation.relationships.has(edgeKey(edge)), hidden);
      for (const [id, position] of branch.nodes) if (!result.nodes.has(id)) result.nodes.set(id, position);
    }
    return result;
  }
  const initial = walk(includeEdge);
  const path = Array.isArray(trace?.path) ? trace.path : [];
  const traceEdges = new Map();
  const activeNodes = new Set();
  for (const hop of Array.isArray(trace?.hops) ? trace.hops : []) {
    if (!hop) continue;
    const key = edgeKey(hop);
    const edge = edges.get(key);
    if (edge && includeEdge(edge)) {
      traceEdges.set(key, edge);
      activeNodes.add(edge.from);
      activeNodes.add(edge.to);
    }
  }
  if (simulation && path.length === 1 && index.nodes.has(path[0])) activeNodes.add(path[0]);

  let initialItems;
  const hidden = new Set();
  if (isHidden) {
    initialItems = new Set(initial.nodes.keys());
    for (const id of path) {
      if (activeNodes.has(id)) initialItems.add(id);
    }
    // An observed route takes precedence even when a shorter route is inferred.
    // Classify against the selected relationship filters before hiding branches.
    const observed = walk(edge => edge.confidence === 'observed' && includeEdge(edge)).nodes;
    for (const id of initialItems) {
      if (id !== selected && isHidden(index.nodes.get(id).kind, observed.has(id) ? 'observed' : 'inferred')) hidden.add(id);
    }
  }
  const {nodes, reachable} = hidden.size ? walk(includeEdge, hidden) : initial;
  const traceInterrupted = path.some(id => hidden.has(id) || initial.nodes.has(id) && !nodes.has(id));
  if (!traceInterrupted) {
    for (const [offset, id] of path.entries()) {
      if (!nodes.has(id) && activeNodes.has(id)) {
        nodes.set(id, {node: index.nodes.get(id), layer: offset - path.length + 1});
      }
    }
  }
  for (const [key, edge] of traceEdges) {
    if (nodes.has(edge.from) && nodes.has(edge.to)) active.add(key);
  }
  if (hidden.size) {
    for (const id of initialItems) {
      if (!nodes.has(id)) hidden.add(id);
    }
  }

  for (const id of nodes.keys()) {
    for (const edge of index.connected.get(id) ?? []) {
      if (edge.from !== id || !nodes.has(edge.to) || !includeEdge(edge)) continue;
      const key = edgeKey(edge);
      visible.set(key, edges.get(key));
    }
  }
  for (const key of active) {
    if (!visible.has(key)) active.delete(key);
  }

  const orderedNodes = [...nodes].sort(([, a], [, b]) =>
    Math.abs(a.layer) - Math.abs(b.layer) || a.layer - b.layer || compareNodes(a.node, b.node));
  const priority = (key, edge) => active.has(key) ? 0 : highlighted.has(key) ? 1 : edge.from === selected || edge.to === selected ? 2 : 3;
  const ranked = [...visible].sort(([a, edgeA], [b, edgeB]) => {
    return priority(a, edgeA) - priority(b, edgeB) || a.localeCompare(b);
  });
  let hiddenCount = hidden.size;
  if (filter.confidence || filter.relation) {
    for (const id of walk(() => true).nodes.keys()) {
      if (!nodes.has(id) && !hidden.has(id)) hiddenCount += 1;
    }
  }
  return {nodes: new Map(orderedNodes), edges: ranked, active, reachable, hidden, hiddenCount};
}

export function groupRelationships(projection, selected) {
  const {prerequisites, dependents} = projection.reachable;
  const groups = {
    prerequisites: {direct: [], indirect: []},
    dependents: {direct: [], indirect: []},
    other: [],
  };
  for (const entry of projection.edges) {
    const [, {from, to}] = entry;
    if (from === selected) groups.prerequisites.direct.push(entry);
    else if (to === selected) groups.dependents.direct.push(entry);
    else {
      const prerequisite = prerequisites.has(from) && prerequisites.has(to);
      const dependent = dependents.has(from) && dependents.has(to);
      // Preserve cross-links and links reachable in both directions exactly once.
      if (prerequisite === dependent) groups.other.push(entry);
      else groups[prerequisite ? 'prerequisites' : 'dependents'].indirect.push(entry);
    }
  }
  return groups;
}

export function isDirectHub(nodes, edges, selected) {
  if (nodes.size <= denseLayerSize + 1 || !nodes.has(selected)) return false;
  const neighbors = new Set();
  for (const {from, to} of edges) {
    if (from !== selected && to !== selected) return false;
    const neighbor = from === selected ? to : from;
    if (neighbor !== selected && nodes.has(neighbor)) neighbors.add(neighbor);
  }
  return neighbors.size === nodes.size - 1;
}

function kindOrder(a, b) {
  return names.compare(a.node.kind, b.node.kind) || compareNodes(a.node, b.node);
}

function measureBank(cards, horizontal) {
  const offsets = [];
  let span = 0;
  let width = minCardWidth;
  for (const [index, card] of cards.entries()) {
    if (index) {
      span += horizontal ? hubColumnGap : rowHeight - cardHeight;
      if (cards[index - 1].node.kind !== card.node.kind) span += groupGap;
    }
    offsets.push(span);
    span += horizontal ? card.width : cardHeight;
    width = Math.max(width, card.width);
  }
  return {cards, offsets, span, width};
}

function denseBounds(positions) {
  let left = Infinity;
  let right = -Infinity;
  let top = Infinity;
  let bottom = -Infinity;
  for (const {x, y, width} of positions.values()) {
    left = Math.min(left, x);
    right = Math.max(right, x + width);
    top = Math.min(top, y - cardHeight / 2);
    bottom = Math.max(bottom, y + cardHeight / 2);
  }
  return {positions, dense: true, left: left - layoutPadding, top: top - layoutPadding,
    width: right - left + layoutPadding * 2, height: bottom - top + layoutPadding * 2};
}

function fitSize({width, height}) {
  return Math.max(height, width / layoutAspectRatio);
}

function layoutHub(anchor, cards) {
  cards.sort(kindOrder);
  const crossCounts = new Set([1, 2, ...[0.1, 0.125, 0.15, 0.175, 0.2, 0.225, 0.25].map(share => Math.round(cards.length * share))]);
  let best;
  for (const topCount of crossCounts) {
    const leftCount = Math.floor((cards.length - topCount * 2) / 2);
    const rightStart = leftCount + topCount;
    // Walk around the anchor so any type that spans banks stays together.
    const left = measureBank(cards.slice(0, leftCount).reverse(), false);
    const top = measureBank(cards.slice(leftCount, rightStart), true);
    const right = measureBank(cards.slice(rightStart, -topCount), false);
    const bottom = measureBank(cards.slice(-topCount).reverse(), true);
    const centreWidth = Math.max(anchor.width, top.span, bottom.span);
    const centreHeight = Math.max(cardHeight, left.span, right.span);
    const width = centreWidth + left.width + right.width + laneGap * 2;
    const height = centreHeight + (cardHeight + laneGap) * 2;
    const score = fitSize({width, height});
    if (!best || score < best.score) best = {left, top, right, bottom, centreWidth, centreHeight, score};
  }

  const positions = new Map([[anchor.id, {x: -anchor.width / 2, y: anchorY, width: anchor.width, layer: 0}]]);
  for (const side of ['left', 'top', 'right', 'bottom']) {
    const {cards, offsets, span} = best[side];
    const horizontal = side === 'top' || side === 'bottom';
    for (const [index, {id, layer, width}] of cards.entries()) {
      const x = horizontal ? offsets[index] - span / 2
        : side === 'left' ? -best.centreWidth / 2 - laneGap - width : best.centreWidth / 2 + laneGap;
      const y = horizontal ? anchorY + (side === 'top' ? -1 : 1) * (best.centreHeight / 2 + laneGap + cardHeight / 2)
        : anchorY + offsets[index] + (cardHeight - span) / 2;
      const port = cards.length > 1 ? 0.7 * (index / (cards.length - 1) - 0.5) : 0;
      positions.set(id, {x, y, width, layer, side, port});
    }
  }
  return denseBounds(positions);
}

function layoutDenseLayers(layers) {
  const positions = new Map();
  const widestLayer = Math.max(...[...layers.values()].map(cards => cards.length));
  const rowLimit = Math.max(5, Math.ceil(Math.sqrt(widestLayer * 1.8)));
  const center = layers.get(0) ?? [];
  const anchorWidth = center[0]?.width ?? minCardWidth;
  for (const [offset, {id, width}] of center.entries()) {
    positions.set(id, {x: -width / 2, y: anchorY + offset * rowHeight, width, layer: 0});
  }
  for (const direction of [-1, 1]) {
    const laneOrder = [...layers.keys()].filter(layer => Math.sign(layer) === direction)
      .sort((a, b) => Math.abs(a) - Math.abs(b));
    let outer = anchorWidth / 2;
    for (const layer of laneOrder) {
      const cards = layers.get(layer).sort(kindOrder);
      for (let start = 0; start < cards.length; start += rowLimit) {
        const column = measureBank(cards.slice(start, start + rowLimit), false);
        const near = outer + laneGap;
        const far = near + column.width;
        for (const [index, {id, width}] of column.cards.entries()) {
          const x = direction < 0 ? -near - width : near;
          const y = anchorY + column.offsets[index] + (cardHeight - column.span) / 2;
          positions.set(id, {x, y, width, layer});
        }
        outer = far;
      }
    }
  }
  return denseBounds(positions);
}

export function layoutMap(nodes, slots, widths, {hub = false} = {}) {
  if (nodes.size > denseLayerSize + 1) {
    const layers = new Map();
    for (const [id, {node, layer}] of nodes) {
      if (!layers.has(layer)) layers.set(layer, []);
      layers.get(layer).push({id, node, layer, width: widths.get(id)});
    }
    if (hub || [...layers.values()].some(cards => cards.length > denseLayerSize)) {
      // Prefer the shorter arrangement as long as unbroken labels still fit
      // at least as well as they would in a single column per layer.
      const stackedFit = fitSize(layoutStacked(nodes, new Map(), widths));
      if (hub && layers.get(0)?.length === 1) {
        const spread = layoutHub(layers.get(0)[0], [...layers.values()].flat().filter(card => card.layer !== 0));
        if (fitSize(spread) <= stackedFit) {
          slots.clear();
          return spread;
        }
      }
      const wrapped = layoutDenseLayers(layers);
      if (fitSize(wrapped) <= stackedFit) {
        slots.clear();
        return wrapped;
      }
    }
  }

  return layoutStacked(nodes, slots, widths);
}

function layoutStacked(nodes, slots, widths) {
  const used = new Map();
  for (const [id, {layer}] of nodes) {
    const existing = slots.get(id);
    if (!used.has(layer)) used.set(layer, new Set());
    if (existing?.layer === layer) used.get(layer).add(existing.row);
  }
  const positions = new Map();
  const laneWidths = new Map();
  const firstFree = new Map();
  let firstLayer = -1;
  let lastLayer = 1;
  let height = 266;
  for (const [id, {layer}] of nodes) {
    const taken = used.get(layer);
    let row = slots.get(id)?.layer === layer ? slots.get(id).row : firstFree.get(layer) ?? 0;
    if (slots.get(id)?.layer !== layer) {
      while (taken.has(row)) row += 1;
      taken.add(row);
      firstFree.set(layer, row + 1);
    }
    slots.set(id, {layer, row});
    const width = widths.get(id);
    const y = (layer === 0 ? anchorY : 82) + row * rowHeight;
    positions.set(id, {x: 0, y, width, layer});
    laneWidths.set(layer, Math.max(laneWidths.get(layer) ?? minCardWidth, width));
    firstLayer = Math.min(firstLayer, layer);
    lastLayer = Math.max(lastLayer, layer);
    height = Math.max(height, y + cardHeight / 2 + 22);
  }

  // Align each lane by its left edge and leave room for its widest card.
  let left = -minCardWidth / 2;
  let right = left + (laneWidths.get(0) ?? minCardWidth);
  const laneStarts = new Map([[0, left]]);
  for (let layer = -1; layer >= firstLayer; layer -= 1) {
    left -= (laneWidths.get(layer) ?? minCardWidth) + laneGap;
    laneStarts.set(layer, left);
  }
  for (let layer = 1; layer <= lastLayer; layer += 1) {
    const start = right + laneGap;
    laneStarts.set(layer, start);
    right = start + (laneWidths.get(layer) ?? minCardWidth);
  }
  for (const position of positions.values()) position.x = laneStarts.get(position.layer);

  // Reuse the positions of visible nodes and bound retained layout state.
  for (const id of slots.keys()) {
    if (!nodes.has(id)) slots.delete(id);
  }
  return {
    positions,
    left: left - laneGap / 2,
    top: 0,
    width: right - left + laneGap,
    height,
  };
}
