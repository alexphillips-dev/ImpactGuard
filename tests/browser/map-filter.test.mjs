import assert from 'node:assert/strict';
import {test} from 'node:test';
import {indexGraph} from '../../internal/server/static/explorer.js';
import {cardHeight, edgeKey, exactEdgeIndex, groupConnections, groupRelationships, isDirectHub, layoutMap,
  networkLinkRoles, projectMap} from '../../internal/server/static/map-model.js';
import {displayGraph} from '../../internal/server/static/resource-identity.js';

function node(id, kind) {
  return {id, name: id, kind};
}

function edge(from, to, confidence = 'observed', relation = 'mounts') {
  return {from, to, confidence, relation};
}

function project(graph, {anchor = 'app', filter = {}, trace, hide, simulation} = {}) {
  const index = indexGraph(graph);
  return projectMap(index, exactEdgeIndex(graph, index), anchor, filter, trace, new Set(), hide, simulation);
}

test('cumulative Planner targets bring disconnected simulated branches into diagram and relationship scope', () => {
  const simulated = edge('consumer', 'other-pool', 'inferred', 'hosted_on');
  const graph = {nodes: [
    node('pool', 'pool'), node('other-pool', 'pool'), node('consumer', 'storage_path'),
    node('isolated', 'container'), node('unaffected', 'storage_path'),
  ], edges: [simulated, edge('unaffected', 'other-pool', 'observed', 'hosted_on')]};
  const simulation = {targets: ['isolated', 'other-pool'], relationships: new Set([edgeKey(simulated)])};
  const all = project(graph, {anchor: 'pool', simulation});
  assert.deepEqual(new Set(all.nodes.keys()), new Set(['pool', 'other-pool', 'consumer', 'isolated']));
  assert.deepEqual(all.edges.map(([key]) => key), [edgeKey(simulated)]);
  assert.deepEqual(groupRelationships(all, 'pool').other.map(([key]) => key), [edgeKey(simulated)]);
  const filtered = project(graph, {anchor: 'pool', simulation, filter: {confidence: 'observed'}});
  assert.deepEqual(new Set(filtered.nodes.keys()), new Set(['pool', 'other-pool', 'isolated']));
  assert.deepEqual(filtered.edges, []);
});

const hideInferredDisks = (kind, confidence) => kind === 'disk' && confidence === 'inferred';

test('dense hub placement is deterministic, groups by type and fits every full-width card', () => {
  const anchor = node('pool', 'pool');
  const members = Array.from({length: 54}, (_, i) => node(`node-${i}`, ['disk', 'share', 'storage_path'][i % 3]));
  const graph = {nodes: [anchor, ...members], edges: members.map(member => edge(member.id, anchor.id))};
  const projection = project(graph, {anchor: anchor.id});
  const {nodes} = projection;
  const widths = new Map(graph.nodes.map((node, i) => [node.id, i % 9 === 0 ? 350 : 174]));
  assert.equal(isDirectHub(nodes, graph.edges, anchor.id), true);
  assert.equal(isDirectHub(nodes, graph.edges.slice(1), anchor.id), false);
  assert.equal(isDirectHub(nodes, [...graph.edges, edge(members[0].id, members[1].id)], anchor.id), false);
  const layout = layoutMap(nodes, new Map(), widths, {hub: true});
  const reordered = layoutMap(new Map([...nodes].reverse()), new Map(), widths, {hub: true});
  assert.deepEqual(reordered, layout);
  assert.ok(layout.dense && layout.positions.size === nodes.size);
  assert.deepEqual(new Set(members.map(member => layout.positions.get(member.id).side)), new Set(['left', 'right', 'top', 'bottom']));
  const ordered = [...layout.positions].slice(1).flatMap(([id, position]) => [[nodes.get(id).node.kind, position]]);
  for (let i = 0; i < ordered.length; i++) {
    const [kind, a] = ordered[i];
    if (i && a.side === ordered[i - 1][1].side && kind !== ordered[i - 1][0]) {
      const b = ordered[i - 1][1];
      const separatingGap = a.side === 'top' || a.side === 'bottom' ? a.x - (b.x + b.width) : a.y - b.y - cardHeight;
      assert.ok(separatingGap >= 30);
    }
    assert.ok(a.x >= layout.left && a.x + a.width <= layout.left + layout.width);
    assert.ok(a.y - cardHeight / 2 >= layout.top && a.y + cardHeight / 2 <= layout.top + layout.height);
    for (const b of layout.positions.values()) {
      if (a === b) continue;
      assert.ok(a.x + a.width <= b.x || b.x + b.width <= a.x || Math.abs(a.y - b.y) >= cardHeight);
    }
  }
  assert.ok(layout.height < 0.6 * members.length * 68);
});

test('dense indirect layers wrap into centered columns in signed depth order', () => {
  const selected = node('pool', 'pool');
  const disk = node('disk', 'disk');
  const paths = Array.from({length: 27}, (_, i) => node(`path-${i}`, 'storage_path'));
  const clients = paths.map((_, i) => node(`client-${i}`, 'container'));
  const graph = {nodes: [selected, disk, ...paths, ...clients], edges: [edge(selected.id, disk.id),
    ...paths.flatMap((path, i) => [edge(path.id, selected.id), edge(clients[i].id, path.id)])]};
  const {nodes} = project(graph, {anchor: selected.id});
  const widths = new Map(graph.nodes.map(node => [node.id, 174]));
  const layout = layoutMap(nodes, new Map(), widths);
  const positions = items => items.map(({id}) => layout.positions.get(id));
  assert.ok(layout.dense);
  assert.equal(layout.positions.size, graph.nodes.length);
  assert.ok(new Set(positions(paths).map(({x}) => x)).size > 1);
  assert.ok(Math.max(...positions(clients).map(({x, width}) => x + width)) < Math.min(...positions(paths).map(({x}) => x)));
  assert.ok(layout.positions.get(disk.id).x > layout.positions.get(selected.id).x);
  assert.ok(positions(paths).some(({y}) => y < layout.positions.get(selected.id).y));
  assert.ok(positions(paths).some(({y}) => y > layout.positions.get(selected.id).y));
});

test('very wide labels keep their one-line widths without making Fit worse', () => {
  const anchor = node('pool', 'pool');
  const paths = Array.from({length: 48}, (_, i) => node(`path-${i}`, 'storage_path'));
  const graph = {nodes: [anchor, ...paths], edges: paths.map(path => edge(path.id, anchor.id))};
  const {nodes} = project(graph, {anchor: anchor.id});
  const widths = new Map(graph.nodes.map(node => [node.id, node === anchor ? 174 : 4200]));
  const layout = layoutMap(nodes, new Map(), widths, {hub: true});
  assert.equal(layout.positions.size, graph.nodes.length);
  assert.ok(paths.every(path => layout.positions.get(path.id).width === 4200));
  assert.ok(layout.width < 5000, 'Wide labels should share horizontal space');
});

test('inferred disks and their disconnected branches are hidden while verified routes survive', () => {
  const graph = {
    nodes: [
      node('app', 'container'), node('peer', 'container'), node('path', 'storage_path'),
      node('maybe', 'disk'), node('verified', 'disk'), node('maybe-filesystem', 'filesystem'),
      node('shared-filesystem', 'filesystem'), node('alternate-path', 'storage_path'),
    ],
    edges: [
      edge('app', 'path'), edge('peer', 'path'), edge('app', 'alternate-path'),
      edge('path', 'maybe', 'inferred'), edge('path', 'verified', 'inferred'),
      edge('alternate-path', 'verified'), edge('maybe', 'maybe-filesystem'),
      edge('maybe', 'shared-filesystem'), edge('verified', 'shared-filesystem'),
    ],
  };
  const original = project(graph);
  const filtered = project(graph, {hide: hideInferredDisks});
  assert.deepEqual([...filtered.hidden].sort(), ['maybe', 'maybe-filesystem']);
  assert.equal(filtered.nodes.has('verified'), true);
  assert.equal(filtered.nodes.has('shared-filesystem'), true);
  assert.equal(filtered.nodes.has('peer'), false);
  assert.ok(filtered.edges.every(([, link]) => !filtered.hidden.has(link.from) && !filtered.hidden.has(link.to)));
  assert.equal(original.nodes.size - filtered.nodes.size, filtered.hidden.size);
  assert.ok(groupRelationships(filtered, 'app').prerequisites.indirect.some(([, link]) => link.from === 'verified'));

  const observed = project(graph, {filter: {confidence: 'observed'}, hide: hideInferredDisks});
  assert.equal(observed.hidden.size, 0);
  assert.equal(filtered.hiddenCount, original.nodes.size - filtered.nodes.size);
  assert.equal(observed.hiddenCount, original.nodes.size - observed.nodes.size);
  assert.ok(observed.edges.every(([, link]) => link.confidence === 'observed'));
});

test('observation of a longer route wins and the selected anchor can never be excluded', () => {
  const graph = {
    nodes: [node('app', 'disk'), node('path', 'storage_path'), node('disk', 'disk')],
    edges: [
      edge('app', 'disk', 'inferred'),
      edge('app', 'path', 'observed', 'hosts'),
      edge('path', 'disk', 'observed', 'hosts'),
      edge('disk', 'app', 'inferred'),
    ],
  };
  assert.equal(project(graph, {hide: hideInferredDisks}).nodes.has('disk'), true);

  const filtered = project(graph, {hide: kind => kind === 'disk'});
  assert.equal(filtered.nodes.has('app'), true);
  assert.equal(filtered.nodes.has('path'), true);
  assert.deepEqual([...filtered.hidden], ['disk']);
});

test('an exact trace does not reinsert hidden resources or disconnected trace hops', () => {
  const fromDisk = edge('disk', 'app', 'inferred');
  const toDisk = edge('upstream', 'disk');
  const orphaned = edge('consumer', 'upstream');
  const alternate = edge('independent', 'app');
  const trace = {path: ['consumer', 'upstream', 'disk', 'app'], hops: [orphaned, toDisk, fromDisk]};
  const graph = {
    nodes: [
      node('app', 'container'), node('disk', 'disk'), node('upstream', 'container'), node('consumer', 'container'),
      node('independent', 'container'),
    ],
    edges: [fromDisk, toDisk, orphaned, alternate],
  };
  const filtered = project(graph, {trace, hide: hideInferredDisks});
  assert.deepEqual([...filtered.nodes.keys()], ['app', 'independent']);
  assert.deepEqual([...filtered.hidden].sort(), ['consumer', 'disk', 'upstream']);
  assert.equal(filtered.active.size, 0);

  // The confidence select alone historically preserves trace links on the far side of a filtered hop.
  const observed = project(graph, {trace, filter: {confidence: 'observed'}});
  assert.deepEqual(observed.active, new Set([edgeKey(orphaned), edgeKey(toDisk)]));
  const observedHidden = project(graph, {trace, filter: {confidence: 'observed'}, hide: hideInferredDisks});
  assert.deepEqual([...observedHidden.hidden].sort(), ['consumer', 'disk', 'upstream']);
  assert.equal(observedHidden.active.size, 0);
});

test('network connection grouping preserves exact traces and filters out underlying records independently', () => {
  const network = {...node('docker-network:bridge', 'network'), attributes: {namespace: 'docker'}};
  const installed = edge('app', network.id, 'observed', 'configured_for');
  const live = {...edge('app', network.id, 'observed', 'attached_to'), evidence: [{source: 'docker inspect'}]};
  const template = {...installed, savedTemplateId: 'template:app', evidence: [{source: 'Unraid Docker template'}]};
  const inferred = {...installed, confidence: 'inferred'};
  const graph = {nodes: [node('app', 'container'), network], edges: [installed, live, template, inferred]};
  const index = indexGraph(graph);
  const liveNetworks = new Set([network.id]);
  const trace = {path: ['app', network.id], hops: [live]};
  const unfiltered = project(graph, {anchor: network.id, trace});
  const grouped = groupConnections(unfiltered.edges, index.nodes, liveNetworks);
  assert.deepEqual(unfiltered.active, new Set([edgeKey(live)]));
  assert.equal(grouped.edges.length, 1);
  const [[key, connection]] = grouped.edges;
  assert.deepEqual(connection.networkRoles, ['live', 'configured', 'template', 'unconfirmed']);
  assert.deepEqual(connection.evidence.map(item => item.source).sort(), ['Unraid Docker template', 'docker inspect']);
  assert.equal(connection.members.length, 4);
  assert.ok(connection.members.every(member => grouped.aliases.get(member.key) === key));
  assert.notEqual(edgeKey(template), edgeKey(installed));

  const onlyConfigured = project(graph, {anchor: network.id, trace, filter: {confidence: 'observed', relation: 'configured_for'}});
  const [[filteredKey, filtered]] = groupConnections(onlyConfigured.edges, index.nodes, liveNetworks).edges;
  assert.equal(filteredKey, key);
  assert.equal(onlyConfigured.active.size, 0);
  assert.deepEqual(filtered.networkRoles, ['configured', 'template']);
  assert.deepEqual(filtered.evidence.map(item => item.source), ['Unraid Docker template']);
});

test('an installed mount and its saved assignment share one path connector with both evidence records', () => {
  const app = node('app', 'container');
  const template = {...node('template:app', 'docker_template'), name: app.name, attributes: {template_status: 'matches'}};
  const path = {...node('path', 'storage_path'), name: '/mnt/user/example'};
  const otherPath = {...node('alternate-path', 'storage_path'), name: path.name};
  const mounted = {...edge(app.id, path.id), evidence: [
    {source: 'docker inspect', detail: 'Bind mount /data'},
    {source: 'docker inspect', detail: 'Bind mount /cache'},
  ]};
  const configured = {...edge(template.id, path.id, 'observed', 'configured_for'), evidence: [
    {source: 'Unraid Docker template', detail: 'Saved bind mount /media'},
  ]};
  const different = {...configured, to: otherPath.id};
  const separate = edge(app.id, path.id, 'observed', 'requires');
  const graph = {nodes: [app, template, path, otherPath], edges: [configured, different, separate, mounted]};
  const original = structuredClone(graph);
  const displayed = displayGraph(graph).graph;
  const index = indexGraph(displayed);
  const trace = {path: [app.id, path.id], hops: [mounted]};
  const complete = project(displayed, {trace});
  const grouped = groupConnections(complete.edges, index.nodes, new Set());
  const key = JSON.stringify([app.id, path.id, 'storage-connection']);
  const connection = grouped.byKey.get(key);
  assert.equal(grouped.edges.length, 3, 'Other path identities and unrelated relationship types remain distinct');
  assert.equal(connection.relation, 'mounts');
  assert.deepEqual(connection.members.map(({edge}) => edge.relation), ['mounts', 'configured_for']);
  assert.deepEqual(connection.evidence, [...mounted.evidence, ...configured.evidence]);
  assert.equal(grouped.aliases.get(edgeKey(mounted)), key);
  assert.deepEqual(complete.active, new Set([edgeKey(mounted)]));
  for (const [relation, expected] of [['mounts', mounted.evidence], ['configured_for', configured.evidence]]) {
    const filtered = project(displayed, {filter: {relation}, trace});
    const groupedFiltered = groupConnections(filtered.edges, index.nodes, new Set()).byKey.get(key);
    assert.equal(groupedFiltered.relation, relation);
    assert.deepEqual(groupedFiltered.evidence, expected);
    assert.equal(filtered.active.has(edgeKey(mounted)), relation === 'mounts');
  }
  assert.deepEqual(graph, original);
});

test('unknown network targets preserve saved provenance and VM definitions remain configured', () => {
  const namespace = 'docker';
  const unknown = {...node('docker-network:stored', 'network'), attributes: {namespace}};
  const present = {...node('docker-network:current', 'network'), attributes: {namespace, docker_network_inventory: 'present'}};
  const placeholder = {...node('docker-template-network:bridge', 'network'), attributes: {namespace: 'docker-template'}};
  const {nodes} = indexGraph({nodes: [node('app', 'container'), node('vm', 'vm'), node('saved', 'docker_template'),
    node('libvirt-net', 'network'), unknown, present, placeholder], edges: []});
  const assignments = [
    [edge('app', unknown.id, 'observed', 'configured_for'), ['unconfirmed', 'configured']],
    [edge('saved', placeholder.id, 'observed', 'configured_for'), ['unconfirmed', 'template']],
    [edge('saved', present.id, 'observed', 'configured_for'), ['template']],
    [edge('vm', 'libvirt-net', 'observed', 'attached_to'), ['configured']],
  ];
  for (const [link, roles] of assignments) assert.deepEqual(networkLinkRoles(link, nodes), roles);
});

test('current and next-start VM assignments preserve separate roles and share identical endpoints', () => {
  const guest = {...node('guest', 'vm'), attributes: {state: 'running'}};
  const network = {...node('vm-network', 'network'), attributes: {manager: 'libvirt'}};
  const disk = node('vm-disk', 'storage_path');
  const observed = (to, relation, detail) => ({
    ...edge(guest.id, to, 'observed', relation), evidence: [{source: 'libvirt domain XML', detail}],
  });
  const active = observed(network.id, 'attached_to', 'Configured host bridge in the current definition.');
  const saved = observed(network.id, 'configured_for', 'Configured host bridge in the saved definition.');
  const currentDisk = observed(disk.id, 'disk_on', 'Local file disk source in the current definition.');
  const savedDisk = observed(disk.id, 'configured_for', 'Local file disk source in the saved definition.');
  const graph = {nodes: [guest, network, disk], edges: [saved, active, savedDisk, currentDisk]};
  const index = indexGraph(graph);
  const projection = project(graph, {anchor: guest.id});
  const groups = groupConnections(projection.edges, index.nodes, new Set());
  assert.equal(groups.edges.length, 2);
  const networkConnection = groups.byKey.get(groups.aliases.get(edgeKey(active)));
  assert.deepEqual(networkConnection.networkRoles, ['live', 'configured']);
  const diskConnection = groups.byKey.get(groups.aliases.get(edgeKey(currentDisk)));
  assert.deepEqual(diskConnection.members.map(member => member.edge.relation), ['disk_on', 'configured_for']);
  assert.deepEqual(networkLinkRoles({...saved, relation: 'attached_to'}, index.nodes), ['configured']);
});
