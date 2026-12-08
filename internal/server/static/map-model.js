import {locale} from './i18n.js';

const laneGap = 56;
const rowHeight = 68;
export const minCardWidth = 174;
export const cardHeight = 49;

export function edgeKey(edge) {
  return JSON.stringify([edge.from, edge.to, edge.relation, edge.confidence]);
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

export function projectMap(index, edges, selected, filter, trace, highlighted, isHidden) {
  const visible = new Map();
  const active = new Set();
  if (!index.nodes.has(selected)) {
    return {nodes: new Map(), edges: [], active, reachable: {dependents: new Set(), prerequisites: new Set()}, hidden: new Set()};
  }
  const includeEdge = edge => matchingEdge(edge, filter);
  const initial = walkMap(index, selected, includeEdge);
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

  let initialItems;
  const hidden = new Set();
  if (isHidden) {
    initialItems = new Set(initial.nodes.keys());
    for (const id of path) {
      if (activeNodes.has(id)) initialItems.add(id);
    }
    // An observed route takes precedence even when a shorter route is inferred.
    // Classify against the selected relationship filters before hiding branches.
    const observed = walkMap(index, selected, edge => edge.confidence === 'observed' && includeEdge(edge)).nodes;
    for (const id of initialItems) {
      if (id !== selected && isHidden(index.nodes.get(id).kind, observed.has(id) ? 'observed' : 'inferred')) hidden.add(id);
    }
  }
  const {nodes, reachable} = hidden.size ? walkMap(index, selected, includeEdge, hidden) : initial;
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
  return {nodes: new Map(orderedNodes), edges: ranked, active, reachable, hidden};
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

export function layoutMap(nodes, slots, widths) {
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
    const y = (layer === 0 ? 128 : 82) + row * rowHeight;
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
    width: right - left + laneGap,
    height,
  };
}
