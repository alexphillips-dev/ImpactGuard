import {direction, t} from './i18n.js';
import {isDirectHub, layoutMap} from './map-model.js';
import {kindLabel} from './presentation.js';
import {cropViewport, includeContent, kindColors, networkConnectorStyles, overlapsViewport, printColors, simulationColors} from './pdf-diagram.js';

const cardWidth = 220;
const cardHeight = 48;
const padding = 18;
const laneWidth = cardWidth + 78;
const rowHeight = 72;
const detailWidth = 852;
const detailRows = 8;
const connectionLength = 12;
const detailNote = t('Follow labeled connectors between the cards. Continuation cards link to the detail page for that component.');
const glyphsWithText = {uncertain: '?', affected: '!'};
const dashPatterns = {inferred: [5, 4], unknown: [2, 3]};

function rect(scene, x, y, width, height, fill, stroke, lineWidth, dash) {
  scene.commands.push({type: 'rect', x, y, width, height, fill, stroke, lineWidth, dash});
}

function line(scene, x1, y1, x2, y2, stroke, lineWidth) {
  scene.commands.push({type: 'line', x1, y1, x2, y2, stroke, lineWidth});
}

function circle(scene, x, y, radius, fill, stroke, lineWidth) {
  scene.commands.push({type: 'circle', x, y, radius, fill, stroke, lineWidth});
}

function path(scene, points, {fill, stroke, lineWidth, dash}) {
  scene.commands.push({type: 'path', points, fill, stroke, lineWidth, dash});
}

function label(scene, x, y, text, {size = 12, color = printColors.ink, bold = false, width, align = 'left', rtl = direction === 'rtl'} = {}) {
  if (!text) return;
  scene.commands.push({type: 'text', x, y, text: String(text), size, color, bold, width, align, rtl});
}

function newScene(width, height) {
  const scene = {width, height, commands: [], marks: []};
  rect(scene, 0, 0, width, height, printColors.paper);
  return scene;
}

function mark(scene, x, y, width, height, target) {
  if (!target) return;
  const left = Math.max(0, x);
  const top = Math.max(0, y);
  const clippedWidth = Math.min(scene.width, x + width) - left;
  const clippedHeight = Math.min(scene.height, y + height) - top;
  if (clippedWidth > 0 && clippedHeight > 0) scene.marks.push({x: left, y: top, width: clippedWidth, height: clippedHeight, target});
}

function titleText(value) {
  return String(value ?? '').replaceAll('\n', ' ').replaceAll('\r', ' ');
}

function rtlText(value) {
  const firstLetter = String(value ?? '').match(/\p{L}/u)?.[0];
  return Boolean(firstLetter && /[\p{Script=Arabic}\p{Script=Hebrew}]/u.test(firstLetter));
}

function kindText(node) {
  const kind = node.kindLabel ?? kindLabel(node.kind);
  return node.stale ? t('{kind} · stale', {kind}) : kind;
}

function cardStyle(node, focus, scale = 1) {
  const outcome = simulationColors.get(node.state);
  const inactive = node.state === 'removed' || node.state === 'unavailable';
  return {
    fill: inactive ? printColors.inactiveCard : focus ? printColors.selection : printColors.card,
    stroke: outcome ?? (focus ? printColors.highlight : printColors.border),
    lineWidth: (focus ? 2.3 : outcome ? 2.2 : 1.25) * scale,
    dash: inactive ? [5 * scale, 3 * scale] : undefined,
  };
}

function connectorStyle(edge, focus, scale = 1) {
  const outcome = simulationColors.get(edge.state);
  const networkStyle = networkConnectorStyles.get(edge.networkRole);
  const confidenceColor = edge.confidence === 'inferred' ? printColors.warning : focus ? printColors.highlight : printColors.quiet;
  const dash = edge.state === 'uncertain' ? [4, 4] : networkStyle && !outcome ? networkStyle.dash : dashPatterns[edge.confidence];
  return {
    stroke: outcome ?? networkStyle?.stroke ?? confidenceColor,
    lineWidth: (focus ? 3.5 : outcome ? 2.6 : 1.8) * scale,
    dash: dash?.map(value => value * scale),
  };
}

function simulationMark(scene, x, y, r, state) {
  const color = simulationColors.get(state);
  if (!color || r <= 0) return;
  circle(scene, x, y, r, printColors.card, color, r / 6);
  const a = r * 0.4;
  if (state === 'broken') {
    line(scene, x - a, y - a, x + a, y + a, color, r / 4);
    line(scene, x - a, y + a, x + a, y - a, color, r / 4);
  } else if (state === 'keeps_access') {
    path(scene, [['M', x - a, y], ['L', x - a / 3, y + a], ['L', x + a, y - a]], {stroke: color, lineWidth: r / 4});
  } else if (state === 'partial') {
    path(scene, [['M', x, y - a], ['C', x + 1.33 * a, y - a, x + 1.33 * a, y + a, x, y + a], ['Z']], {fill: color});
  } else if (state === 'removed' || state === 'unavailable') {
    line(scene, x - a, y + a, x + a, y - a, color, r / 4);
  } else {
    label(scene, x, y + r * 0.4, glyphsWithText[state], {align: 'center', size: r * 1.4, color, bold: true});
  }
}

function containerGlyph(scene, x, y, scale, stroke, source) {
  const coord = (command, px, py) => [command, x + px * scale, y + py * scale];
  const points = [
    coord('M', 10, 2), coord('L', 18, 6.5), coord('L', 18, 15), coord('L', 10, 19.5),
    coord('L', 2, 15), coord('L', 2, 6.5), ['Z'],
    coord('M', 2, 6.5), coord('L', 10, 11), coord('L', 18, 6.5), coord('M', 10, 11), coord('L', 10, 19.5),
  ];
  const fallback = {type: 'path', points, stroke, lineWidth: 1.5 * scale};
  scene.commands.push(source ? {type: 'artwork', source, x, y, width: 20 * scale, height: 20 * scale, fallback} : fallback);
}

function arrowVertices([baseX, baseY], [tipX, tipY]) {
  const sideX = (tipY - baseY) / 2;
  const sideY = (baseX - tipX) / 2;
  return [[baseX + sideX, baseY + sideY], [tipX, tipY], [baseX - sideX, baseY - sideY]];
}

function endArrow(scene, base, tip, color) {
  const [first, second, third] = arrowVertices(base, tip);
  path(scene, [['M', ...first], ['L', ...second], ['L', ...third], ['Z']], {fill: color});
}

function detailDestination(index) {
  return 'diagram-detail-' + (index + 1);
}

function reference(scene, x, y, text, {target, scale = 1, size = 10, width, align = 'left'} = {}) {
  if (!text) return;
  label(scene, x, y, text, {align, width, size: size * scale, bold: true, color: target ? printColors.highlight : printColors.quiet});
  if (width) mark(scene, align === 'right' ? x - width : align === 'center' ? x - width / 2 : x, y - 11 * scale, width, 15 * scale, target);
}

function graphCard(scene, node, x, y, width, height, {selected, continuation, scale = 1, overview = false} = {}) {
  const style = cardStyle(node, node.id === selected, scale);
  rect(scene, x, y, width, height, style.fill, style.stroke, style.lineWidth, style.dash);
  const accent = kindColors.get(node.kind) ?? printColors.quiet;
  const gutter = 11 * scale;
  if (node.kind === 'container') containerGlyph(scene, x + 6 * scale, y + height * 0.19, scale, accent, node.artwork);
  else circle(scene, x + gutter, y + 12 * scale, 2.5 * scale, accent);
  const nameLeft = node.kind === 'container' ? 31 * scale : gutter;
  const kindLeft = node.kind === 'container' ? nameLeft : 19 * scale;
  const rtl = rtlText(node.label);
  label(scene, direction === 'rtl' ? x + width - gutter : x + kindLeft, y + 16 * scale, kindText(node), {
    size: 10 * scale, bold: true, color: accent, width: width - kindLeft - gutter, align: direction === 'rtl' ? 'right' : 'left',
  });
  const name = titleText(node.label);
  label(scene, rtl ? x + width - gutter : x + nameLeft, y + (overview ? 36 : 33) * scale, name, {
    size: 13 * scale, bold: true, width: width - nameLeft - gutter, rtl, align: rtl ? 'right' : 'left',
  });
  if (!overview && (node.ref || continuation)) {
    const details = continuation && t('Detail {number}', {number: continuation.index + 1});
    reference(scene, x + nameLeft, y + 47 * scale, node.ref, {scale, width: 52 * scale});
    reference(scene, x + width - gutter, y + 47 * scale, details, {
      align: 'right', scale, width: Math.min(width / 2, 120 * scale), target: continuation?.target,
    });
    mark(scene, x, y, width, 36 * scale, node.target);
  } else {
    mark(scene, x, y, width, height, continuation?.target ?? node.target);
  }
  simulationMark(scene, x + width - scale, y + scale, 7 * scale, node.state);
}

function connectorMark(scene, edge, x, y, radius) {
  if (['broken', 'partial', 'uncertain'].includes(edge.state)) simulationMark(scene, x, y, radius, edge.state);
  else if (edge.networkRole === 'unconfirmed') simulationMark(scene, x, y, radius, 'uncertain');
  else if (edge.stale) circle(scene, x, y, radius / 2, printColors.warning, printColors.paper, radius / 8);
}

function graphEdge(scene, edge, from, to, scale, showReference) {
  const style = connectorStyle(edge, false, scale);
  const bank = from.side ?? to.side;
  const horizontal = bank ? bank === 'left' || bank === 'right' : from.x !== to.x;
  const direction = Math.sign(horizontal ? to.x - from.x : to.y - from.y) || 1;
  const gap = 3 * scale;
  const arrow = connectionLength * scale;
  // Each bank card carries the connection's offset on the hub.
  const fromPort = to.port ?? 0;
  const toPort = from.port ?? 0;
  const startX = horizontal ? from.x + (direction > 0 ? from.width : 0) : from.x + from.width * (0.5 + fromPort);
  const endX = horizontal ? to.x + (direction < 0 ? to.width : 0) - direction * (gap + arrow) : to.x + to.width * (0.5 + toPort);
  const startY = horizontal ? from.y + from.height * (0.5 + fromPort) : from.y + (direction > 0 ? from.height : 0);
  const endY = horizontal ? to.y + to.height * (0.5 + toPort) : to.y + (direction < 0 ? to.height : 0) - direction * (gap + arrow);
  const middleX = (startX + endX) / 2;
  const middleY = (startY + endY) / 2;
  const start = ['M', startX, startY];
  function edgeReference(x, y) {
    if (!showReference || !edge.ref) return;
    const width = (String(edge.ref).length * 6 + 10) * scale;
    rect(scene, x - width / 2, y - 12 * scale, width, 15 * scale, printColors.paper);
    reference(scene, x, y, edge.ref, {align: 'center', scale, width, target: edge.target});
  }
  if (edge.from === edge.to) {
    // A cycle can include a relationship from a component to itself.
    const right = from.x + from.width + 23 * scale;
    const socket = from.x + from.width + arrow + gap;
    const tipY = startY + 11 * scale;
    path(scene, [start, ['C', right, startY - 28 * scale, right, tipY, socket, tipY]], style);
    endArrow(scene, [socket, tipY], [socket - arrow, tipY], style.stroke);
    connectorMark(scene, edge, right - 7 * scale, tipY - 13 * scale, 7 * scale);
    edgeReference(right + 14 * scale, tipY - 14 * scale);
    return;
  }
  const offset = 9 * scale;
  if (edge.state === 'broken') {
    // Keep the gap and cross legible independently of color.
    const gapX = horizontal ? middleX - direction * offset : middleX;
    const gapY = horizontal ? middleY : middleY - direction * offset;
    const afterX = horizontal ? middleX + direction * offset : middleX;
    const afterY = horizontal ? middleY : middleY + direction * offset;
    const first = horizontal
      ? ['C', gapX, startY, gapX, gapY, gapX, gapY]
      : ['C', startX, gapY, gapX, gapY, gapX, gapY];
    const second = horizontal
      ? ['C', afterX, afterY, afterX, endY, endX, endY]
      : ['C', afterX, afterY, endX, afterY, endX, endY];
    path(scene, [start, first], style);
    path(scene, [['M', afterX, afterY], second], style);
  } else {
    const curve = horizontal
      ? ['C', middleX, startY, middleX, endY, endX, endY]
      : ['C', startX, middleY, endX, middleY, endX, endY];
    path(scene, [start, curve], style);
  }
  endArrow(scene, [endX, endY], [endX + (horizontal ? direction * arrow : 0), endY + (horizontal ? 0 : direction * arrow)], style.stroke);
  connectorMark(scene, edge, middleX, middleY, 7 * scale);
  edgeReference(middleX + (horizontal ? 0 : 19 * scale), middleY - 11 * scale);
}

function overviewPositions(nodes, edges, selected) {
  const resources = new Map([...nodes].map(([id, node]) => [id, {
    node: {id, kind: node.kind, name: node.label}, layer: node.layer ?? 0,
  }]));
  const widths = new Map([...nodes.keys()].map(id => [id, cardWidth]));
  const layout = layoutMap(resources, new Map(), widths, {hub: isDirectHub(resources, edges, selected)});
  if (layout.dense) {
    const {left, top, width, height} = layout;
    const positions = new Map([...layout.positions].map(([id, box]) => [id, {
      x: box.x - left, y: box.y - top - cardHeight / 2, width: box.width, height: cardHeight, side: box.side, port: box.port,
    }]));
    return {positions, width, height};
  }

  const grouped = new Map();
  const rowsPerColumn = Math.max(6, Math.ceil(Math.sqrt(nodes.size * 0.65)));
  for (const node of nodes.values()) {
    const layer = node.layer ?? 0;
    if (!grouped.has(layer)) grouped.set(layer, []);
    grouped.get(layer).push(node);
  }
  const positions = new Map();
  let columns = 0;
  let rows = 0;
  for (const layer of [...grouped.keys()].sort((a, b) => a - b)) {
    const group = grouped.get(layer);
    group.forEach((node, index) => {
      const row = index % rowsPerColumn;
      const column = columns + Math.floor(index / rowsPerColumn);
      rows = Math.max(rows, row + 1);
      positions.set(node.id, {x: padding + column * laneWidth, y: padding + row * rowHeight, width: cardWidth, height: cardHeight});
    });
    columns += Math.ceil(group.length / rowsPerColumn);
  }
  return {
    positions,
    width: padding * 2 + Math.max(1, columns) * laneWidth - (laneWidth - cardWidth) / 2,
    height: padding * 2 + Math.max(1, rows) * rowHeight,
  };
}

function overviewDiagram(nodes, edges, selected, layout, home, needsDetails) {
  const scale = Math.min(1, 1050 / layout.width, 580 / layout.height);
  const diagram = newScene(layout.width * scale, layout.height * scale);
  const positions = new Map([...layout.positions].map(([id, box]) => [id, {
    x: box.x * scale, y: box.y * scale, width: box.width * scale, height: box.height * scale, side: box.side, port: box.port,
  }]));
  for (const edge of edges) graphEdge(diagram, edge, positions.get(edge.from), positions.get(edge.to), scale, !needsDetails);
  for (const node of nodes.values()) {
    const {x, y, width, height} = positions.get(node.id);
    const index = home.get(node.id);
    graphCard(diagram, node, x, y, width, height, {
      selected, scale, overview: true,
      continuation: needsDetails && {target: detailDestination(index)},
    });
  }
  return {
    id: 'diagram-overview', title: t('Filtered map overview'), diagram,
    note: needsDetails
      ? t('This overview shows the whole filtered network. Select a component to open its detail page.')
      : t('This diagram shows all components and relationships included by the active filters.'),
    nodeIDs: new Set(nodes.keys()), edgeIDs: new Set(edges.map(edge => edge.id)),
  };
}

function detailTiles(nodes, edges, selected) {
  const groups = new Map();
  const used = new Set();
  const order = new Map([...nodes.keys()].map((id, index) => [id, index]));
  for (const edge of edges) {
    const branch = edge.from === selected || edge.to === selected
      ? selected : order.get(edge.from) < order.get(edge.to) ? edge.from : edge.to;
    const side = branch === edge.from ? 'from' : 'to';
    if (!groups.has(branch)) groups.set(branch, {from: [], to: []});
    groups.get(branch)[side].push({edge, branch, side});
    used.add(edge.from);
    used.add(edge.to);
  }
  const sorted = [...nodes.keys()];
  if (nodes.has(selected)) sorted.unshift(...sorted.splice(order.get(selected), 1));
  const rows = [];
  for (const id of sorted) {
    const group = groups.get(id);
    if (group) {
      for (const item of group.to) rows.push(item);
      for (const item of group.from) rows.push(item);
    }
    if (!used.has(id)) rows.push({branch: id});
  }

  const tiles = [];
  const home = new Map();
  const fallbackHome = new Map();
  for (let start = 0; start < rows.length; start += detailRows) {
    const tile = rows.slice(start, start + detailRows);
    for (const {branch, edge} of tile) {
      if (!home.has(branch)) home.set(branch, tiles.length);
      for (const id of edge ? [edge.from, edge.to] : []) {
        if (!fallbackHome.has(id)) fallbackHome.set(id, tiles.length);
      }
    }
    tiles.push(tile);
  }
  for (const [id, index] of fallbackHome) if (!home.has(id)) home.set(id, index);
  return {tiles, home};
}

function detailConnector(scene, edge, fromY, toY, rowY, fromX, toX) {
  const style = connectorStyle(edge, false);
  const center = (fromX + toX) / 2;
  const captionWidth = Math.min(toX - fromX - 32, 210);
  const straightStart = center - captionWidth / 2 - 8;
  const straightEnd = center + captionWidth / 2 + 8;
  const startBend = (fromX + straightStart) / 2;
  const endBend = (toX + straightEnd) / 2;
  const gap = edge.state === 'broken' ? 10 : 0;
  const base = toX - connectionLength - 3;
  const left = [
    ['M', fromX, fromY], ['C', startBend, fromY, startBend, rowY, straightStart, rowY], ['L', center - gap, rowY],
  ];
  const right = [['L', straightEnd, rowY], ['C', endBend, rowY, endBend, toY, base, toY]];
  if (gap) {
    path(scene, left, style);
    path(scene, [['M', center + gap, rowY], ...right], style);
  } else {
    path(scene, [...left, ...right], style);
  }
  endArrow(scene, [base, toY], [toX - 3, toY], style.stroke);
  connectorMark(scene, edge, center, rowY, 7);
  const relationY = rowY - 12;
  const caption = titleText([edge.ref, edge.label].filter(Boolean).join(' · '));
  label(scene, center, relationY, caption, {size: 12, align: 'center', width: captionWidth, bold: true, color: style.stroke});
  mark(scene, center - captionWidth / 2, relationY - 12, captionWidth, 17, edge.target);
}

function detailDiagram(nodes, rows, selected, home, index, count) {
  const rowStep = 64;
  const diagram = newScene(detailWidth, padding * 2 + rows.length * rowStep);
  const nodeIDs = new Set();
  const edgeIDs = new Set();
  const boxWidth = 264;
  const boxHeight = 54;
  const left = padding;
  const right = detailWidth - padding - boxWidth;
  const boxes = [];
  const yAt = row => padding + row * rowStep + boxHeight / 2;
  function box(id, x, centerY) {
    nodeIDs.add(id);
    const indexAtHome = home.get(id);
    const continuation = indexAtHome !== index ? {index: indexAtHome, target: detailDestination(indexAtHome)} : undefined;
    boxes.push({id, x, y: centerY - boxHeight / 2, continuation});
  }
  for (let start = 0; start < rows.length;) {
    const {branch, side, edge} = rows[start];
    if (!edge) {
      box(branch, (detailWidth - boxWidth) / 2, yAt(start));
      start += 1;
      continue;
    }
    let end = start + 1;
    while (end < rows.length && rows[end].branch === branch && rows[end].side === side) end += 1;
    const anchorY = (yAt(start) + yAt(end - 1)) / 2;
    const inbound = side === 'to';
    box(branch, inbound ? right : left, anchorY);
    for (let row = start; row < end; row += 1) {
      const {edge} = rows[row];
      const y = yAt(row);
      const offset = (row - (start + end - 1) / 2) * 4;
      box(inbound ? edge.from : edge.to, inbound ? left : right, y);
      detailConnector(diagram, edge, inbound ? y : anchorY + offset, inbound ? anchorY + offset : y, y + 4, left + boxWidth, right);
      edgeIDs.add(edge.id);
    }
    start = end;
  }
  for (const {id, x, y, continuation} of boxes) {
    graphCard(diagram, nodes.get(id), x, y, boxWidth, boxHeight, {selected, continuation});
  }
  return {
    id: detailDestination(index), title: t('Diagram detail {number} of {total}', {number: index + 1, total: count}),
    note: detailNote, diagram, nodeIDs, edgeIDs,
  };
}

export function buildPDFGraph(input) {
  const nodes = new Map(input.nodes.map(node => [node.id, node]));
  if (!nodes.size) return [];
  const edges = input.edges.filter(edge => nodes.has(edge.from) && nodes.has(edge.to));
  const layout = overviewPositions(nodes, edges, input.selected);
  const needsDetails = layout.width > 1000 || layout.height > 520 || edges.length > 12
    || new Set(edges.map(edge => JSON.stringify([edge.from, edge.to].sort()))).size !== edges.length;
  const {tiles, home} = needsDetails ? detailTiles(nodes, edges, input.selected) : {tiles: [], home: new Map()};
  return [
    overviewDiagram(nodes, edges, input.selected, layout, home, needsDetails),
    ...tiles.map((tile, index) => detailDiagram(nodes, tile, input.selected, home, index, tiles.length)),
  ];
}

function screenGeometry(element, crop) {
  const matrix = element.getScreenCTM();
  if (!matrix) return null;
  const scale = Math.max(Math.hypot(matrix.a, matrix.b), Math.hypot(matrix.c, matrix.d));
  if (!Number.isFinite(scale) || scale <= 0) return null;
  return {
    point: (x, y) => [matrix.a * x + matrix.c * y + matrix.e - crop.left, matrix.b * x + matrix.d * y + matrix.f - crop.top],
    scale,
  };
}

function pathGeometry(element, point) {
  const parts = element.getAttribute('d')?.match(/[MLCZ]|[+-]?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?/giu) ?? [];
  const counts = {M: 2, L: 2, C: 6, Z: 0};
  const points = [];
  for (let index = 0; index < parts.length;) {
    const command = parts[index++];
    const size = counts[command];
    if (size === undefined || index + size > parts.length) return [];
    const values = parts.slice(index, index + size).map(Number);
    if (values.some(value => !Number.isFinite(value))) return [];
    const transformed = [command];
    for (let part = 0; part < size; part += 2) transformed.push(...point(values[part], values[part + 1]));
    points.push(transformed);
    index += size;
  }
  return points;
}

function pointInBounds([x, y], bounds) {
  return x >= bounds.left && x <= bounds.right && y >= bounds.top && y <= bounds.bottom;
}

function lineInBounds(start, end, bounds) {
  let entry = 0;
  let exit = 1;
  const ranges = [[bounds.left, bounds.right], [bounds.top, bounds.bottom]];
  for (const [axis, [lower, upper]] of ranges.entries()) {
    const origin = start[axis];
    const delta = end[axis] - origin;
    if (!delta) {
      if (origin < lower || origin > upper) return false;
      continue;
    }
    const a = (lower - origin) / delta;
    const b = (upper - origin) / delta;
    entry = Math.max(entry, Math.min(a, b));
    exit = Math.min(exit, Math.max(a, b));
    if (entry > exit) return false;
  }
  return true;
}

const midpoint = ([x1, y1], [x2, y2]) => [(x1 + x2) / 2, (y1 + y2) / 2];

function cubicInBounds(start, first, second, end, bounds, depth = 0) {
  const points = [start, first, second, end];
  const xs = points.map(point => point[0]);
  const ys = points.map(point => point[1]);
  const left = Math.min(...xs), top = Math.min(...ys), right = Math.max(...xs), bottom = Math.max(...ys);
  if (right < bounds.left || left > bounds.right || bottom < bounds.top || top > bounds.bottom) return false;
  if (pointInBounds(start, bounds) || pointInBounds(end, bounds)) return true;
  // Subdivide only at the visible border. A connector's bounding box can
  // overlap a viewport corner even when the curve itself passes outside it.
  if (depth === 16 || Math.max(right - left, bottom - top) < 0.25) return lineInBounds(start, end, bounds);
  const a = midpoint(start, first), b = midpoint(first, second), c = midpoint(second, end);
  const ab = midpoint(a, b), bc = midpoint(b, c), half = midpoint(ab, bc);
  return cubicInBounds(start, a, ab, half, bounds, depth + 1) || cubicInBounds(half, bc, c, end, bounds, depth + 1);
}

function pathInBounds(points, bounds) {
  let start;
  let previous;
  for (const [command, ...values] of points) {
    if (command === 'M') start = previous = values;
    else if (command === 'C') {
      const end = values.slice(4);
      if (cubicInBounds(previous, values.slice(0, 2), values.slice(2, 4), end, bounds)) return true;
      previous = end;
    } else {
      const end = command === 'Z' ? start : values;
      if (lineInBounds(previous, end, bounds)) return true;
      previous = end;
    }
  }
  return false;
}

function startArrow(points, scale) {
  const [, x, y] = points[0];
  const tangent = points[1].slice(1);
  for (let i = 0; i < tangent.length; i += 2) {
    const dx = x - tangent[i];
    const dy = y - tangent[i + 1];
    const length = Math.hypot(dx, dy);
    if (length) return [[x, y], [x + dx * connectionLength * scale / length, y + dy * connectionLength * scale / length]];
  }
}

function triangleInBounds(vertices, bounds) {
  if (vertices.some((point, i) => lineInBounds(point, vertices[(i + 1) % 3], bounds))) return true;
  // If the marker surrounds the viewport, its sides need not intersect it.
  const turns = vertices.map(([x, y], i) => {
    const [nextX, nextY] = vertices[(i + 1) % 3];
    return (nextX - x) * (bounds.top - y) - (nextY - y) * (bounds.left - x);
  });
  return turns.every(turn => turn >= 0) || turns.every(turn => turn <= 0);
}

function attribute(element, name) {
  return Number(element.getAttribute(name));
}

function svgCircle(scene, element, crop, draw) {
  if (!element) return;
  const geometry = screenGeometry(element, crop);
  if (!geometry) return;
  const position = geometry.point(attribute(element, 'cx'), attribute(element, 'cy'));
  draw(...position, attribute(element, 'r') * geometry.scale);
}

function edgeMarker(group) {
  return group.querySelector('.map-simulation-glyph circle') ?? group.querySelector('.map-network-role-glyph circle')
    ?? group.querySelector('.map-stale-edge');
}

function highlighted(group) {
  return group.dataset.highlighted === 'true' || group.dataset.activePath === 'true'
    || group.getAttribute('aria-pressed') === 'true';
}

function viewportConnectorStyle(group, edge, scale) {
  return connectorStyle(edge, highlighted(group) || group.dataset.legendMatch === 'true', scale);
}

function edgeInViewport(group, edge, viewport) {
  const bounds = {left: 0, top: 0, right: viewport.width, bottom: viewport.height};
  for (const branch of group.querySelectorAll('.edge-line')) {
    const geometry = screenGeometry(branch, viewport);
    if (!geometry) continue;
    const points = pathGeometry(branch, geometry.point);
    if (points.length < 2 || points[0][0] !== 'M') continue;
    const stroke = viewportConnectorStyle(group, edge, geometry.scale).lineWidth / 2;
    if (pathInBounds(points, {left: -stroke, top: -stroke, right: bounds.right + stroke, bottom: bounds.bottom + stroke})) return true;
    const arrow = branch.hasAttribute('marker-start') && startArrow(points, geometry.scale);
    if (arrow && triangleInBounds(arrowVertices(...arrow), bounds)) return true;
  }
  let markerVisible = false;
  svgCircle(null, edgeMarker(group), viewport, (x, y, r) => {
    const dx = Math.max(0, -x, x - bounds.right);
    const dy = Math.max(0, -y, y - bounds.bottom);
    markerVisible = Math.hypot(dx, dy) <= r;
  });
  return markerVisible;
}

function viewportNode(scene, group, card, node, crop, selected) {
  const geometry = screenGeometry(card, crop);
  if (!geometry) return;
  const {point, scale} = geometry;
  const [x, y] = point(0, 0);
  const width = attribute(card, 'width') * scale;
  const height = attribute(card, 'height') * scale;
  const picked = node.id === selected || highlighted(group);
  const style = cardStyle(node, picked, scale);
  if (group.dataset.legendMatch === 'true') style.lineWidth = 3.5 * scale;
  rect(scene, x, y, width, height, style.fill, style.stroke, style.lineWidth, style.dash);
  const accent = kindColors.get(node.kind) ?? printColors.quiet;
  const [iconX, iconY] = point(10, 14);
  if (node.kind === 'container') {
    const shown = node.artwork && group.querySelector('.map-node-icon-fallback')?.getAttribute('visibility') === 'hidden';
    containerGlyph(scene, iconX, iconY, scale, accent, shown ? node.artwork : undefined);
  }
  else svgCircle(scene, group.querySelector('.map-kind-dot'), crop, (cx, cy, r) => circle(scene, cx, cy, r, accent));

  const kind = group.querySelector('.map-node-kind');
  if (kind) {
    const kindX = attribute(kind, 'x');
    const [labelX, labelY] = point(kindX, attribute(kind, 'y'));
    const rtl = kind.getAttribute('direction') === 'rtl';
    label(scene, labelX, labelY, kindText(node), {
      size: 10 * scale, width: Math.max(1, rtl ? labelX - x - 10 * scale : x + width - labelX - 10 * scale),
      color: accent, bold: true, rtl, align: rtl ? 'right' : 'left',
    });
  }
  const foreign = group.querySelector('foreignObject');
  if (foreign) {
    // Text comes only from the report input. Location comes from the live card.
    const labelWidth = attribute(foreign, 'width');
    const rtl = rtlText(node.label);
    const [labelX, labelY] = point(attribute(foreign, 'x') + (rtl ? labelWidth : 0), attribute(foreign, 'y') + 12);
    label(scene, labelX, labelY, titleText(node.label), {
      size: 12 * scale, width: labelWidth * scale, bold: true, rtl, align: rtl ? 'right' : 'left',
    });
  }
  reference(scene, x + width - 7 * scale, y + height - 2 * scale, node.ref, {
    scale, size: 8, align: 'right', width: Math.min(width / 2, 42 * scale),
  });
  mark(scene, x, y, width, height, node.target);
  svgCircle(scene, group.querySelector('.map-simulation-glyph circle'), crop, (cx, cy, r) => simulationMark(scene, cx, cy, r, node.state));
}

function viewportEdge(scene, group, edge, crop) {
  let referencePoint;
  for (const branch of group.querySelectorAll('.edge-line')) {
    const geometry = screenGeometry(branch, crop);
    if (!geometry) continue;
    const points = pathGeometry(branch, geometry.point);
    if (points.length < 2 || points[0][0] !== 'M') continue;
    const style = viewportConnectorStyle(group, edge, geometry.scale);
    path(scene, points, style);
    if (branch.hasAttribute('marker-start')) {
      const arrow = startArrow(points, geometry.scale);
      if (arrow) endArrow(scene, ...arrow, style.stroke);
      const point = branch.getPointAtLength(branch.getTotalLength() / 2);
      referencePoint = [...geometry.point(point.x, point.y), geometry.scale];
    }
  }
  const staleBadge = group.querySelector('.map-stale-edge');
  const marker = edgeMarker(group);
  let badgePosition;
  const drawMarker = (x, y, r) => {
    connectorMark(scene, edge, x, y, r);
    badgePosition = {x, y, r};
  };
  if (marker) {
    svgCircle(scene, marker, crop, (x, y, r) => drawMarker(x, y, marker === staleBadge ? r * 2 : r));
  } else if (referencePoint && edge.networkRole === 'unconfirmed') {
    const [x, y, scale] = referencePoint;
    drawMarker(x, y, 7 * scale);
  }
  if (referencePoint && edge.ref) {
    const [x, centerY, scale] = referencePoint;
    const width = (String(edge.ref).length * 5 + 10) * scale;
    const overlapsBadge = badgePosition && Math.abs(x - badgePosition.x) < badgePosition.r + width / 2
      && centerY + 4 * scale > badgePosition.y - badgePosition.r && centerY - 11 * scale < badgePosition.y + badgePosition.r;
    let y = centerY;
    if (overlapsBadge) {
      const above = badgePosition.y - badgePosition.r - 5 * scale;
      y = above >= 12 * scale ? above : badgePosition.y + badgePosition.r + 12 * scale;
    }
    rect(scene, x - width / 2, y - 11 * scale, width, 15 * scale, printColors.paper);
    reference(scene, x, y, edge.ref, {align: 'center', scale, size: 8, width, target: edge.target});
  }
}

export function capturePDFViewport(svg, input) {
  const viewport = svg?.getBoundingClientRect();
  if (!viewport?.width || !viewport.height) return null;
  const nodes = new Map(input.nodes.map(node => [node.id, node]));
  const edges = new Map(input.edges.map(edge => [edge.id, edge]));
  const content = {left: Infinity, top: Infinity, right: -Infinity, bottom: -Infinity};
  const plotGeometry = screenGeometry(svg.querySelector(':scope > g') ?? svg, viewport);
  const scale = plotGeometry?.scale ?? 1;
  const rendered = [];
  const visibleNodeIDs = new Set();
  const visibleEdgeIDs = new Set();
  for (const group of svg.querySelectorAll('.map-edge, .map-node')) {
    const isNode = group.classList.contains('map-node');
    const card = isNode && group.querySelector('.map-node-box');
    let item;
    if (isNode) {
      const liveID = group.dataset.nodeId;
      const id = input.viewportNodeID ? input.viewportNodeID(liveID) : liveID;
      item = nodes.get(id);
    } else {
      const {edgeKey, edgeFrom, edgeTo, edgeRelation, confidence} = group.dataset;
      const liveID = edgeKey ?? JSON.stringify([edgeFrom, edgeTo, edgeRelation, confidence]);
      const id = input.viewportEdgeID ? input.viewportEdgeID(liveID) : liveID;
      item = edges.get(id);
    }
    if (!item || (isNode && !card)) continue;
    const bounds = (isNode ? card : group).getBoundingClientRect();
    const bleed = (isNode ? 8 : 14) * scale;
    if (!overlapsViewport(bounds, viewport, isNode ? 0 : bleed)) continue;
    if (!isNode && !edgeInViewport(group, item, viewport)) continue;
    includeContent(content, bounds, viewport, bleed);
    if (isNode) visibleNodeIDs.add(item.id);
    else visibleEdgeIDs.add(item.id);
    rendered.push({group, card, item});
  }
  const crop = cropViewport(viewport, content);
  const cropBounds = {left: viewport.left + crop.x, top: viewport.top + crop.y};
  const scene = newScene(crop.width, crop.height);
  for (const {group, card, item} of rendered) {
    if (card) viewportNode(scene, group, card, item, cropBounds, input.selected);
    else viewportEdge(scene, group, item, cropBounds);
  }
  return {...scene, trimmed: crop.trimmed, visibleNodeIDs, visibleEdgeIDs};
}
