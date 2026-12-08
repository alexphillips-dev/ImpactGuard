export const branchPageSize = 6;
export const maxVisibleNodes = 64;
const maxVisibleEdges = 160;
const maxBranchDepth = 5;
const laneWidth = 230;
const rowHeight = 68;
export const cardWidth = 174;
export const cardHeight = 49;

export function edgeKey(edge) {
  return JSON.stringify([edge.from, edge.to, edge.relation, edge.confidence]);
}

export function branchKey(id, direction) {
  return JSON.stringify([id, direction]);
}

const names = new Intl.Collator(undefined, {numeric: true, sensitivity: 'base'});

export function compareNodes(a, b) {
  return names.compare(a.name, b.name) || names.compare(a.kind, b.kind) || a.id.localeCompare(b.id);
}

export function matchingEdge(edge, filter) {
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

export function projectMap(index, edges, selected, filter, expansions, trace, highlighted) {
  const nodes = new Map();
  const branchChoices = new Map();
  const visible = new Map();
  const active = new Set();
  const activeNodes = new Set();

  function choices(id, direction) {
    const key = branchKey(id, direction);
    if (!branchChoices.has(key)) {
      const ids = new Set();
      for (const edge of index.connected.get(id) ?? []) {
        if (!matchingEdge(edge, filter)) continue;
        if (direction === 'dependents' && edge.to === id && edge.from !== id) ids.add(edge.from);
        if (direction === 'prerequisites' && edge.from === id && edge.to !== id) ids.add(edge.to);
      }
      branchChoices.set(key, [...ids].map(id => index.nodes.get(id)).sort(compareNodes));
    }
    return branchChoices.get(key);
  }

  function add(id, layer) {
    if (!nodes.has(id) && nodes.size < maxVisibleNodes && index.nodes.has(id)) {
      nodes.set(id, {node: index.nodes.get(id), layer});
    }
  }

  function nextLayer(id, direction) {
    const position = nodes.get(id);
    const step = direction === 'dependents' ? -1 : 1;
    if (!position || (position.layer !== 0 && Math.sign(position.layer) !== step)) return null;
    const layer = position.layer + step;
    return Math.abs(layer) <= maxBranchDepth ? layer : null;
  }

  function grow(id, direction, count) {
    const layer = nextLayer(id, direction);
    if (layer === null) return;
    for (const node of choices(id, direction).slice(0, count)) add(node.id, layer);
  }

  if (index.nodes.has(selected)) {
    add(selected, 0);
    for (const direction of ['dependents', 'prerequisites']) {
      grow(selected, direction, branchPageSize);
    }
    for (const hop of Array.isArray(trace?.hops) ? trace.hops : []) {
      if (!hop) continue;
      const key = edgeKey(hop);
      const edge = edges.get(key);
      if (edge && matchingEdge(edge, filter)) {
        active.add(key);
        activeNodes.add(hop.from);
        activeNodes.add(hop.to);
      }
    }
    const path = Array.isArray(trace?.path) ? trace.path : [];
    for (const [offset, id] of path.entries()) {
      if (activeNodes.has(id)) add(id, offset - path.length + 1);
    }
    for (const {id, direction, count} of expansions.values()) {
      grow(id, direction, count);
    }
    for (const id of nodes.keys()) {
      for (const edge of index.connected.get(id) ?? []) {
        if (edge.from !== id || !nodes.has(edge.to) || !matchingEdge(edge, filter)) continue;
        const key = edgeKey(edge);
        visible.set(key, edges.get(key));
      }
    }
  }

  const ranked = [...visible].sort(([a, edgeA], [b, edgeB]) => {
    const priority = (key, edge) => active.has(key) ? 0 : highlighted.has(key) ? 1 : edge.from === selected || edge.to === selected ? 2 : 3;
    return priority(a, edgeA) - priority(b, edgeB) || a.localeCompare(b);
  });
  return {
    nodes, edges: ranked.slice(0, maxVisibleEdges), totalEdges: ranked.length, active,
    branch(id, direction) {
      const candidates = choices(id, direction);
      return {
        remaining: candidates.filter(node => !nodes.has(node.id)).length,
        total: candidates.length,
        blocked: nextLayer(id, direction) === null || nodes.size >= maxVisibleNodes,
      };
    },
  };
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
  for (const [id, {layer}] of nodes) {
    const taken = used.get(layer);
    let row = slots.get(id)?.layer === layer ? slots.get(id).row : 0;
    if (slots.get(id)?.layer !== layer) {
      while (taken.has(row)) row += 1;
      taken.add(row);
    }
    slots.set(id, {layer, row});
    const position = {x: layer * laneWidth, y: 0, height: heights.get(id), layer};
    positions.set(id, position);
    if (!cardsByLayer.has(layer)) cardsByLayer.set(layer, []);
    cardsByLayer.get(layer).push({row, position});
  }
  for (const [layer, cards] of cardsByLayer) {
    cards.sort((a, b) => a.row - b.row);
    let nextTop = 0;
    for (const {row, position} of cards) {
      const baseline = (layer === 0 ? 128 : 82) - cardHeight / 2 + row * rowHeight;
      const top = Math.max(baseline, nextTop);
      position.y = top + position.height / 2;
      nextTop = top + position.height + (rowHeight - cardHeight);
    }
  }
  // Reuse the positions of visible nodes and bound retained layout state.
  for (const id of slots.keys()) {
    if (!nodes.has(id)) slots.delete(id);
  }
  const lanes = [...new Set([-1, 0, 1, ...[...positions.values()].map(position => position.layer)])].sort((a, b) => a - b);
  return {
    positions,
    left: lanes[0] * laneWidth - laneWidth / 2,
    width: (lanes.at(-1) - lanes[0] + 1) * laneWidth,
    height: Math.max(266, ...[...positions.values()].map(position => position.y + position.height / 2 + 22)),
  };
}
