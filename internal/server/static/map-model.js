const laneWidth = 230;
const rowHeight = 68;
export const cardWidth = 174;
export const cardHeight = 49;

export function edgeKey(edge) {
  return JSON.stringify([edge.from, edge.to, edge.relation, edge.confidence]);
}

const names = new Intl.Collator(undefined, {numeric: true, sensitivity: 'base'});

export function compareNodes(a, b) {
  return names.compare(a.name, b.name) || names.compare(a.kind, b.kind) || a.id.localeCompare(b.id);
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

export function projectMap(index, edges, selected, filter, trace, highlighted) {
  const nodes = new Map();
  const visible = new Map();
  const active = new Set();
  if (!index.nodes.has(selected)) return {nodes, edges: [], active};

  nodes.set(selected, {node: index.nodes.get(selected), layer: 0});
  // Walk each direction separately so a shared prerequisite never brings in unrelated peers.
  for (const [start, end, step] of [['to', 'from', -1], ['from', 'to', 1]]) {
    const queue = [{id: selected, layer: 0}];
    const visited = new Set([selected]);
    for (const {id, layer} of queue) {
      for (const edge of index.connected.get(id) ?? []) {
        if (edge[start] !== id || visited.has(edge[end]) || !matchingEdge(edge, filter)) continue;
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

  const activeNodes = new Set();
  for (const hop of Array.isArray(trace?.hops) ? trace.hops : []) {
    if (!hop) continue;
    const key = edgeKey(hop);
    const edge = edges.get(key);
    if (edge && matchingEdge(edge, filter)) {
      active.add(key);
      activeNodes.add(edge.from);
      activeNodes.add(edge.to);
    }
  }
  const path = Array.isArray(trace?.path) ? trace.path : [];
  for (const [offset, id] of path.entries()) {
    if (!nodes.has(id) && activeNodes.has(id)) {
      nodes.set(id, {node: index.nodes.get(id), layer: offset - path.length + 1});
    }
  }

  for (const id of nodes.keys()) {
    for (const edge of index.connected.get(id) ?? []) {
      if (edge.from !== id || !nodes.has(edge.to) || !matchingEdge(edge, filter)) continue;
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
  return {nodes: new Map(orderedNodes), edges: ranked, active};
}

export function layoutMap(nodes, slots, heights) {
  const used = new Map();
  for (const [id, {layer}] of nodes) {
    const existing = slots.get(id);
    if (!used.has(layer)) used.set(layer, new Set());
    if (existing?.layer === layer) used.get(layer).add(existing.row);
  }
  const positions = new Map();
  const cardsByLayer = new Map();
  const firstFree = new Map();
  for (const [id, {layer}] of nodes) {
    const taken = used.get(layer);
    let row = slots.get(id)?.layer === layer ? slots.get(id).row : firstFree.get(layer) ?? 0;
    if (slots.get(id)?.layer !== layer) {
      while (taken.has(row)) row += 1;
      taken.add(row);
      firstFree.set(layer, row + 1);
    }
    slots.set(id, {layer, row});
    const position = {x: layer * laneWidth, y: 0, height: heights.get(id), layer};
    positions.set(id, position);
    if (!cardsByLayer.has(layer)) cardsByLayer.set(layer, []);
    cardsByLayer.get(layer).push({row, position});
  }
  let firstLayer = -1;
  let lastLayer = 1;
  let height = 266;
  for (const [layer, cards] of cardsByLayer) {
    firstLayer = Math.min(firstLayer, layer);
    lastLayer = Math.max(lastLayer, layer);
    cards.sort((a, b) => a.row - b.row);
    let nextTop = 0;
    for (const {row, position} of cards) {
      const baseline = (layer === 0 ? 128 : 82) - cardHeight / 2 + row * rowHeight;
      const top = Math.max(baseline, nextTop);
      position.y = top + position.height / 2;
      nextTop = top + position.height + (rowHeight - cardHeight);
      height = Math.max(height, top + position.height + 22);
    }
  }
  // Reuse the positions of visible nodes and bound retained layout state.
  for (const id of slots.keys()) {
    if (!nodes.has(id)) slots.delete(id);
  }
  return {
    positions,
    left: firstLayer * laneWidth - laneWidth / 2,
    width: (lastLayer - firstLayer + 1) * laneWidth,
    height,
  };
}
