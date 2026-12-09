import assert from 'node:assert/strict';
import test from 'node:test';
import {buildPDFGraph, capturePDFViewport} from '../../internal/server/static/pdf-graph.js';

test('full graph covers every filtered relationship exactly once in readable detail tiles', () => {
  const nodes = [
    {id: 'N1', kind: 'pool', label: 'pool fixture', layer: 0, ref: 'N1', target: 'evidence-N1', state: 'unavailable'},
    ...Array.from({length: 29}, (_, index) => ({
      id: 'N' + (index + 2), kind: 'storage_path', label: 'storage alias ' + (index + 1), layer: index < 17 ? -1 : 1,
    })),
  ];
  const edges = nodes.slice(1).map((node, index) => ({
    id: 'E' + (index + 1), from: index < 17 ? node.id : 'N1', to: index < 17 ? 'N1' : node.id,
    label: 'fixture relationship', confidence: index < 17 ? 'observed' : 'inferred', state: index === 0 ? 'broken' : undefined,
    ref: 'E' + (index + 1), target: 'evidence-E' + (index + 1),
  }));
  edges.push({...edges[0], id: 'E30', ref: 'E30', target: 'evidence-E30', label: 'parallel relationship'});
  edges.push({...edges[0], id: 'E31', ref: 'E31', target: 'evidence-E31', from: 'N1', to: 'N1', label: 'self relationship'});
  edges.push({id: 'excluded-edge', from: 'N1', to: 'hidden-resource'});
  const [overview, ...detail] = buildPDFGraph({nodes, edges, selected: 'N1'});
  assert.equal(overview.id, 'diagram-overview');
  assert.equal(overview.nodeIDs.size, 30);
  assert.equal(overview.edgeIDs.size, 31);
  assert.deepEqual(detail.map(page => page.edgeIDs.size), [8, 8, 8, 7]);
  assert.deepEqual(new Set(detail.flatMap(page => [...page.edgeIDs])), overview.edgeIDs);
  assert.deepEqual(new Set(detail.flatMap(page => [...page.nodeIDs])), overview.nodeIDs);
  assert.ok(detail.every(page => page.nodeIDs.has('N1')));
  assert.ok(detail.every(page => page.diagram.commands.some(cmd => cmd.type === 'text' && cmd.text.includes('pool fixture'))));
  const destinations = new Set(detail.map(page => page.id));
  for (const page of [overview, ...detail]) {
    assert.ok(page.diagram.width <= 1050 && page.diagram.height <= 580);
    for (const link of page.diagram.marks.filter(link => link.target.startsWith('diagram-detail-'))) {
      assert.ok(destinations.has(link.target));
      assert.ok(link.x >= 0 && link.y >= 0 && link.x + link.width <= page.diagram.width + 0.001
        && link.y + link.height <= page.diagram.height + 0.001);
    }
  }
  assert.ok(detail[1].diagram.marks.some(link => link.target === detail[0].id));
  assert.ok(detail[0].diagram.commands.some(cmd => cmd.type === 'line' && cmd.stroke === '#9b332c'));
  assert.ok(detail.at(-1).diagram.commands.some(cmd => cmd.type === 'path' && cmd.dash?.length));
  assert.ok(detail.at(-1).diagram.marks.some(link => link.target === 'evidence-E31'));
});

test('small graphs fit on one page and connect evidence references', () => {
  const result = buildPDFGraph({
    nodes: [{id: 'N1', label: 'disk', kind: 'disk', layer: -1}, {id: 'N2', label: 'pool', kind: 'pool', layer: 0}],
    edges: [{id: 'E1', from: 'N2', to: 'N1', label: 'uses', confidence: 'observed', ref: 'E1', target: 'evidence-E1'}],
    selected: 'N2',
  });
  assert.equal(result.length, 1);
  assert.ok(result[0].diagram.marks.some(mark => mark.target === 'evidence-E1'));
  assert.ok(result[0].diagram.commands.some(cmd => cmd.type === 'text' && cmd.text === 'E1'));
});

test('dense hub overview fits connected resources on four sides and keeps the detail destinations', () => {
  const selected = {id: 'N1', kind: 'pool', label: 'Pool alias', layer: 0};
  const nodes = [selected, ...Array.from({length: 48}, (_, index) => ({
    id: `N${index + 2}`, kind: index < 40 ? 'storage_path' : 'share',
    label: `Resource alias ${index + 1}`, layer: -1,
  }))];
  const edges = nodes.slice(1).map((node, index) => ({
    id: `E${index + 1}`, from: node.id, to: selected.id,
    confidence: index < 40 ? 'observed' : 'inferred', ref: `E${index + 1}`,
    target: `evidence-E${index + 1}`, state: index === 0 ? 'broken' : undefined,
  }));
  const [overview, ...detail] = buildPDFGraph({nodes, edges, selected: selected.id});
  assert.equal(overview.nodeIDs.size, nodes.length);
  assert.equal(overview.edgeIDs.size, edges.length);
  assert.deepEqual(detail.flatMap(page => [...page.edgeIDs]), edges.map(edge => edge.id));
  const {commands, width, height, marks} = overview.diagram;
  const cards = commands.filter(command => command.type === 'rect' && command.stroke);
  const [anchor] = cards;
  assert.equal(cards.length, nodes.length);
  for (const card of cards) {
    assert.ok(card.x >= 0 && card.y >= 0 && card.x + card.width <= width && card.y + card.height <= height);
  }

  const destinations = new Set(detail.map(page => page.id));
  assert.equal(marks.length, cards.length);
  assert.ok(marks.every(mark => destinations.has(mark.target)));
  const arrowheads = commands.filter(command => command.type === 'path' && command.fill
    && command.points.map(point => point[0]).join('') === 'MLLZ');
  assert.equal(arrowheads.length, edges.length);
  const sides = new Map();
  for (const {points: [[, baseX, baseY], [, tipX, tipY]]} of arrowheads) {
    const horizontal = tipY > anchor.y && tipY < anchor.y + anchor.height;
    const side = horizontal ? tipX < anchor.x ? 'left' : 'right' : tipY < anchor.y ? 'top' : 'bottom';
    if (horizontal) {
      assert.ok(Math.abs(tipX - (side === 'left' ? anchor.x : anchor.x + anchor.width)) < 3.01);
      assert.equal(Math.sign(tipX - baseX), side === 'left' ? 1 : -1);
    } else {
      assert.ok(tipX > anchor.x && tipX < anchor.x + anchor.width);
      assert.ok(Math.abs(tipY - (side === 'top' ? anchor.y : anchor.y + anchor.height)) < 3.01);
      assert.equal(Math.sign(tipY - baseY), side === 'top' ? 1 : -1);
    }
    const ports = sides.get(side) ?? new Set();
    ports.add(horizontal ? tipY : tipX);
    sides.set(side, ports);
  }
  assert.deepEqual([...sides.keys()].sort(), ['bottom', 'left', 'right', 'top']);
  assert.ok([...sides.values()].every(ports => ports.size > 1));
  assert.equal(commands.filter(command => command.type === 'line' && command.stroke === '#9b332c').length, 2);
});

test('PDF overview and detail tiles distinguish grouped network roles and link to their evidence', () => {
  const nodes = [{id: 'N1', kind: 'network', label: 'Network alias', layer: 0}];
  const cases = [
    ['live', ['live', 'configured'], 'Live attachment · Configured connection', '#24693f', undefined],
    ['configured', ['configured'], 'Configured connection', '#0f655a', [10, 4]],
    ['template', ['template'], 'Saved template connection', '#58635e', [2, 4]],
    ['unconfirmed', ['unconfirmed'], 'Unconfirmed reference', '#915215', [2, 5]],
  ];
  const edges = cases.map(([networkRole, networkRoles, label], index) => {
    const id = `N${index + 2}`;
    const ref = `E${index + 1}`;
    nodes.push({id, kind: 'container', label: `Container alias ${index + 1}`, layer: index + 1});
    return {id: ref, from: id, to: 'N1', networkRole, networkRoles, label, ref, target: `evidence-${ref}`,
      confidence: networkRole === 'live' ? 'observed' : 'inferred'};
  });
  const [overview, detail] = buildPDFGraph({nodes, edges, selected: 'N1'});
  assert.equal(overview.edgeIDs.size, edges.length);
  assert.deepEqual(detail.edgeIDs, overview.edgeIDs);
  const overviewPaths = overview.diagram.commands.filter(cmd => cmd.type === 'path' && cmd.stroke && !cmd.points.some(point => point[0] === 'Z'));
  const detailPaths = detail.diagram.commands.filter(cmd => cmd.type === 'path' && cmd.stroke && !cmd.points.some(point => point[0] === 'Z'));
  assert.equal(overviewPaths.length, cases.length);
  assert.equal(detailPaths.length, cases.length);
  cases.forEach(([, , caption, stroke, dash], index) => {
    assert.equal(overviewPaths[index].stroke, stroke);
    assert.equal(Boolean(overviewPaths[index].dash), Boolean(dash));
    assert.equal(detailPaths[index].stroke, stroke);
    assert.deepEqual(detailPaths[index].dash, dash);
    assert.ok(detail.diagram.commands.some(cmd => cmd.type === 'text' && cmd.text === `E${index + 1} · ${caption}`));
    assert.equal(detail.diagram.marks.filter(mark => mark.target === `evidence-E${index + 1}`).length, 1);
  });
  assert.ok([overview, detail].every(page => page.diagram.commands.filter(cmd => cmd.type === 'text' && cmd.text === '?').length === 1));
});

function bounds(left, top, width, height) {
  return {left, top, width, height, right: left + width, bottom: top + height};
}

function element(attributes, {left = 0, top = 0, scale = 1, rect, children = {}, className, dataset = {}, branch = []} = {}) {
  return {
    dataset,
    classList: {contains: name => name === className},
    getAttribute: key => attributes[key] ?? null,
    hasAttribute: key => Object.hasOwn(attributes, key),
    getBoundingClientRect: () => rect,
    getScreenCTM: () => ({a: scale, b: 0, c: 0, d: scale, e: left, f: top}),
    querySelector: selector => children[selector],
    querySelectorAll: selector => selector === '.edge-line' || selector === '.map-edge, .map-node' ? branch : [],
    getPointAtLength: () => ({x: 45, y: 10}),
    getTotalLength: () => 100,
    get textContent() { throw new Error('Viewport capture must use projected labels'); },
  };
}

test('viewport uses live positions and zoom, clips links, and emits only mapped visible records', () => {
  const viewport = bounds(50, 40, 500, 220);
  const left = 104;
  const top = 125;
  const scale = 1.5;
  const geometry = {left, top, scale};
  const card = element({width: 160, height: 49}, {...geometry, rect: bounds(left, top, 160 * scale, 49 * scale)});
  const node = element({}, {
    className: 'map-node', dataset: {nodeId: 'raw-fixture-node'},
    children: {'.map-node-box': card, '.map-node-kind': element({x: 21, y: 17}), foreignObject: element({x: 11, y: 22, width: 139})},
  });
  const outsideBox = element({width: 160, height: 49}, {left: 630, top: 50, scale, rect: bounds(630, 50, 240, 74)});
  const outside = element({}, {
    className: 'map-node', dataset: {nodeId: 'raw-offscreen-node'}, children: {'.map-node-box': outsideBox},
  });
  const line = element({d: 'M 248 64 C 200 64, 160 64, 160 64', 'marker-start': 'url(#irrelevant)'}, geometry);
  const tail = element({d: 'M 155 64 C 130 64, 100 64, 90 82'}, geometry);
  const badge = element({r: 8}, {left: 340, top: 220, scale});
  const edge = element({}, {
    className: 'map-edge', dataset: {edgeKey: 'raw-fixture-edge'},
    rect: bounds(237, 217, 414, 31), branch: [line, tail], children: {'.map-simulation-glyph circle': badge},
  });
  const roleGeometry = {left: 275, top: 75, scale};
  const roleLine = element({d: 'M 190 10 L 0 10', 'marker-start': 'url(#irrelevant)'}, roleGeometry);
  const role = element({}, {
    className: 'map-edge', dataset: {edgeKey: 'raw-fixture-network', networkRole: 'ignored DOM role'},
    rect: bounds(275, 85, 285, 10), branch: [roleLine],
    children: {'.map-network-role-glyph circle': element({cx: 45, cy: 10, r: 8}, roleGeometry)},
  });
  const svg = element({}, {rect: viewport, branch: [edge, role, node, outside], children: {':scope > g': card}});
  const scene = capturePDFViewport(svg, {
    nodes: [
      {id: 'N1', kind: 'disk', kindLabel: 'Disk alias', label: 'Anonymous disk', ref: 'N1', target: 'evidence-N1'},
      {id: 'N2', kind: 'pool', label: 'Outside viewport'},
    ],
    edges: [
      {id: 'E1', ref: 'E1', target: 'evidence-E1', state: 'broken', confidence: 'observed', networkRole: 'live'},
      {id: 'E2', ref: 'E2', target: 'evidence-E2', confidence: 'observed', networkRole: 'unconfirmed'},
    ],
    viewportNodeID: id => id === 'raw-fixture-node' ? 'N1' : 'N2',
    viewportEdgeID: id => ({'raw-fixture-edge': 'E1', 'raw-fixture-network': 'E2'})[id],
  });
  assert.deepEqual([...scene.visibleNodeIDs], ['N1']);
  assert.deepEqual([...scene.visibleEdgeIDs], ['E1', 'E2']);
  const activeCard = scene.commands.find(cmd => cmd.type === 'rect' && cmd.width === 240);
  assert.equal(activeCard.height, 73.5);
  const name = scene.commands.find(cmd => cmd.type === 'text' && cmd.text === 'Anonymous disk');
  assert.equal(name.x, activeCard.x + 16.5);
  assert.equal(name.y, activeCard.y + 51);
  assert.equal(name.size, 18);
  assert.equal(scene.commands.filter(cmd => cmd.type === 'path' && cmd.stroke === '#9b332c').length, 2);
  assert.equal(scene.commands.filter(cmd => cmd.type === 'line' && cmd.stroke === '#9b332c').length, 2);
  assert.deepEqual(scene.commands.find(cmd => cmd.type === 'path' && cmd.stroke === '#915215').dash, [3, 7.5]);
  assert.ok(scene.commands.some(cmd => cmd.type === 'text' && cmd.text === '?'));
  const question = scene.commands.find(cmd => cmd.type === 'circle' && cmd.stroke === '#915215');
  const roleReference = scene.commands.find(cmd => cmd.type === 'text' && cmd.text === 'E2');
  assert.ok(roleReference.y + 4 * scale < question.y - question.radius);
  assert.ok(scene.marks.some(mark => mark.target === 'evidence-N1'));
  assert.ok(scene.marks.some(mark => mark.target === 'evidence-E2'));
  assert.doesNotMatch(JSON.stringify(scene), /raw-fixture|raw-offscreen|Outside viewport|ignored DOM role/);
});

test('viewport includes crossing curves, arrowheads and markers and excludes corner-only bounds', () => {
  const viewport = bounds(0, 0, 100, 100);
  const examples = [
    ['offscreen', 'M -200 20 C -150 -30 -30 -150 20 -200'],
    ['crossing', 'M -50 50 C -25 50 125 50 150 50'],
    ['highlighted', 'M -50 60 C -25 60 125 60 150 60'],
    ['arrow', 'M -5 40 L -40 40', true],
    ['marker', 'M -5 80 L -40 80', false, element({cx: -3, cy: 80, r: 5})],
    ['outside-marker', 'M -8 30 L -40 30', false, element({cx: -8, cy: 30, r: 5})],
  ];
  const groups = examples.map(([id, d, markerStart, badge]) => {
    const attributes = {d, ...(markerStart ? {'marker-start': 'url(#arrow)'} : {})};
    return element({}, {
      className: 'map-edge', dataset: {edgeKey: id, legendMatch: id === 'highlighted' ? 'true' : undefined},
      rect: bounds(-200, -200, 350, 350), branch: [element(attributes)],
      children: {'.map-stale-edge': badge},
    });
  });
  const svg = element({}, {rect: viewport, branch: groups});
  const scene = capturePDFViewport(svg, {nodes: [],
    edges: examples.map(([id]) => ({id, confidence: 'observed', ref: id, target: 'evidence-' + id}))});
  assert.deepEqual([...scene.visibleEdgeIDs], ['crossing', 'highlighted', 'arrow', 'marker']);
  assert.deepEqual(scene.commands.filter(command => command.type === 'path' && command.stroke).map(command => command.lineWidth),
    [1.8, 3.5, 1.8, 1.8]);
  assert.ok(scene.commands.some(command => command.type === 'path' && command.fill && command.points.at(-1)[0] === 'Z'));
  assert.doesNotMatch(JSON.stringify(scene), /offscreen|outside-marker/);
});
