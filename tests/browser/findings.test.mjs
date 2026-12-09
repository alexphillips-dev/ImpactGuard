import assert from 'node:assert/strict';
import {test} from 'node:test';
import {currentSnapshotFacts, indexGraph, snapshotFacts} from '../../internal/server/static/explorer.js';
import {createFindings, projectFindings} from '../../internal/server/static/findings.js';

const capturedAt = '2026-12-09T14:00:00Z';
const early = '2026-12-09T13:58:00Z';
const observedAt = '2026-12-09T14:01:00Z';
const now = Date.parse('2026-12-09T14:02:00Z');
const networkID = character => 'docker-network:' + character.repeat(64);
const resource = (id, name, kind, attrs = {}) => ({id, name, kind, attributes: attrs});
const evidence = (source, time = observedAt, detail = '') => ({source, observed_at: time, detail});
const link = (from, to, relation, ...facts) => ({from, to, relation, confidence: 'observed', evidence: facts});
const coverage = (source, overrides = {}) => ({source, status: 'complete', observed_at: capturedAt, ...overrides});

function fixture() {
  const network = (character, name, inventory) => resource(networkID(character), name, 'network', {
    namespace: 'docker', docker_network_inventory: inventory, docker_network_observed_at: observedAt,
  });
  const untrusted = '<img src=/fixture onerror=alert(1)>';
  return {
    origin: 'unraid-host',
    collected_at: capturedAt,
    nodes: [
      resource('one', 'Radarr', 'container', {state: 'running'}),
      resource('two', untrusted, 'container', {state: 'running'}),
      resource('stop', 'Stopped', 'container', {state: 'exited'}),
      resource('vm', 'Active VM', 'vm', {state: 'running'}),
      resource('saved', 'Saved', 'docker_template'),
      resource('path', '/mnt/cache/appdata/' + untrusted, 'storage_path', {storage_resolution: 'missing'}),
      resource('missing-entry', '/mnt/user/appdata/absent', 'storage_path', {
        storage_resolution: 'virtual_share', storage_share_backing_reason: 'path_missing',
      }),
      resource('placement', '/mnt/user/media', 'storage_path', {
        storage_resolution: 'virtual_share', storage_share_backing_reason: 'multiple_locations',
      }),
      network('a', 'custom-missing', 'missing'),
      network('b', 'bridge', 'missing'),
      network('c', 'same-name-replacement', 'present'),
      network('d', 'census-unavailable', ''),
    ],
    edges: [
      link('one', 'path', 'mounts', evidence('docker inspect')),
      link('one', 'path', 'mounts', evidence('docker inspect', capturedAt)),
      link('two', 'path', 'mounts', evidence('docker inspect')),
      link('stop', 'path', 'mounts', evidence('docker inspect')),
      link('saved', 'path', 'configured_for', evidence('Unraid Docker template')),
      link('vm', 'path', 'disk_on', evidence('libvirt domain XML', observedAt, 'Local file disk source in the current definition.')),
      link('vm', 'missing-entry', 'configured_for', evidence('libvirt domain XML', observedAt, 'Local file disk source in the saved definition.')),
      link('one', 'missing-entry', 'mounts', evidence('docker inspect')),
      link('one', 'placement', 'mounts', evidence('docker inspect')),
      link('one', networkID('a'), 'configured_for', evidence('docker inspect')),
      link('stop', networkID('a'), 'configured_for', evidence('docker inspect')),
      link('saved', networkID('a'), 'configured_for', evidence('Unraid Docker template')),
      link('one', networkID('b'), 'configured_for', evidence('docker inspect')),
      link('one', networkID('c'), 'configured_for', evidence('docker inspect'), evidence('Docker unresolved network reference')),
      link('one', networkID('d'), 'configured_for', evidence('docker inspect')),
    ],
    coverage: [coverage('docker'), coverage('libvirt'), coverage('storage-path-resolution'), coverage('unraid-api', {status: 'unavailable'})],
  };
}

function projection(graph, {mover = false, at = now, relativeAge} = {}) {
  const status = relativeAge === undefined ? null : {age_seconds: relativeAge, capture_freshness: 'fresh'};
  const facts = currentSnapshotFacts(snapshotFacts(graph, status, at), mover, at);
  return projectFindings(graph, indexGraph(graph), facts, at);
}

test('groups positive current observations and ignores template-only, stopped-path, and ordinary share placement', () => {
  const result = projection(fixture());
  assert.equal(result.storage.state, 'complete');
  assert.equal(result.network.state, 'complete');
  assert.deepEqual(result.storage.rows.map(row => row.target.id), ['path', 'missing-entry']);
  const [path] = result.storage.rows;
  assert.deepEqual(path.workloads.map(({node}) => node.id).sort(), ['one', 'two', 'vm']);
  assert.equal(path.workloads.find(({node}) => node.id === 'one').evidence.observed_at, observedAt);
  assert.equal(path.observedAt, capturedAt);
  assert.deepEqual(result.network.rows.map(row => row.target.id), [networkID('a'), networkID('c')]);
  assert.deepEqual(result.network.rows[0].workloads.map(({node}) => node.id), ['one', 'stop']);
  assert.equal(result.network.rows[0].observedAt, observedAt);
});

test('Mover withholds only storage findings and an aged or retained source cannot confirm a finding', () => {
  const graph = fixture();
  const mover = projection(graph, {mover: true});
  assert.equal(mover.storage.state, 'rechecking');
  assert.deepEqual(mover.storage.rows, []);
  assert.equal(mover.network.rows.length, 2);
  const aged = projection(graph, {at: now + 20 * 60_000});
  assert.equal(aged.storage.state, 'stale');
  assert.equal(aged.network.state, 'stale');
  assert.equal(aged.storage.rows.length + aged.network.rows.length, 0);

  graph.coverage[0] = coverage('docker', {status: 'partial', stale: true});
  let result = projection(graph);
  assert.equal(result.network.state, 'stale');
  assert.deepEqual(result.network.rows, []);
  assert.deepEqual(result.storage.rows[0].workloads.map(x => x.node.id), ['vm']);
  assert.equal(result.storage.state, 'partial');

  graph.coverage[1] = coverage('libvirt', {status: 'unavailable', reason: 'vm_manager_disabled'});
  graph.coverage[0] = coverage('docker');
  graph.coverage[2] = coverage('storage-path-resolution', {status: 'partial', stale: true});
  result = projection(graph);
  assert.equal(result.storage.state, 'stale');
  assert.deepEqual(result.storage.rows, []);
  assert.equal(result.network.rows.length, 2);
});

test('separates an unavailable network census from a completed empty check', () => {
  const graph = fixture();
  graph.edges = graph.edges.filter(edge => edge.relation === 'mounts');
  graph.nodes = graph.nodes.filter(node => node.kind !== 'network');
  const limited = projection(graph);
  assert.equal(limited.network.state, 'unavailable');
  assert.deepEqual(limited.network.rows, []);
  graph.nodes.push(resource(networkID('c'), 'present', 'network', {
    namespace: 'docker', docker_network_inventory: 'present', docker_network_observed_at: observedAt,
  }));
  graph.coverage[1] = coverage('libvirt', {status: 'unavailable', reason: 'vm_manager_disabled'});
  const complete = projection(graph);
  assert.deepEqual(complete.network, {state: 'complete', rows: []});
  assert.equal(complete.storage.state, 'complete');
});

test('qualifies storage coverage when libvirt could not establish every live disk assignment', () => {
  const graph = fixture();
  graph.edges = graph.edges.filter(edge => edge.from !== 'vm');
  graph.coverage.push(coverage('libvirt-dependencies', {status: 'partial'}));
  graph.coverage.push(coverage('docker-dependencies', {status: 'partial'}));
  const result = projection(graph);
  assert.equal(result.storage.state, 'partial');
  assert.deepEqual(result.storage.rows[0].workloads.map(({node}) => node.id).sort(), ['one', 'two']);
  assert.equal(result.network.state, 'complete');

  graph.coverage[1] = coverage('libvirt', {status: 'unavailable', reason: 'vm_manager_disabled'});
  assert.equal(projection(graph).storage.state, 'complete');
});

test('rejects untimed, inferred, historical, and saved-only observations', () => {
  const graph = fixture();
  graph.edges = [
    link('one', 'path', 'mounts', evidence('docker inspect', early)),
    link('two', 'path', 'mounts', evidence('docker inspect', '')),
    {...link('one', 'missing-entry', 'mounts', evidence('docker inspect')), confidence: 'inferred'},
    link('vm', 'path', 'disk_on', evidence('libvirt domain XML', observedAt, 'Local file disk source in the saved definition.')),
    link('one', networkID('a'), 'configured_for', evidence('docker inspect', early)),
    link('one', networkID('c'), 'configured_for', evidence('docker inspect'), evidence('Docker unresolved network reference', early)),
    link('one', networkID('d'), 'configured_for', evidence('Docker unresolved network reference')),
  ];
  const result = projection(graph);
  assert.deepEqual(result.storage.rows, []);
  assert.deepEqual(result.network.rows, []);
});

test('applies reported capture age when the browser clock differs from the server', () => {
  const result = projection(fixture(), {at: now + 6 * 60 * 60_000, relativeAge: 120});
  assert.equal(result.storage.rows.length, 2);
  assert.equal(result.network.rows.length, 2);
});

test('uses literal text for findings and links each workload and target by its captured ID', t => {
  class DOM {
    constructor(tag) {
      this.children = [];
      this.dataset = {};
      this.listeners = new Map();
      this.textContent = '';
      this.tagName = tag;
      this.value = tag === 'select' ? 'all' : '';
    }
    set innerHTML(_value) { assert.fail('Findings must not insert HTML'); }
    append(...children) { this.children.push(...children); }
    replaceChildren(...children) { this.children = children; }
    setAttribute() {}
    addEventListener(name, callback) { this.listeners.set(name, callback); }
  }
  const container = new DOM('div');
  const panel = {querySelector: selector => selector === '#findings-results' && container};
  const root = {querySelector: selector => selector === '#findings-panel' && panel};
  const saved = {document: globalThis.document, Option: globalThis.Option};
  globalThis.document = {createElement: tag => new DOM(tag), activeElement: null};
  globalThis.Option = class extends DOM {
    constructor() { super('option'); }
  };
  t.after(() => Object.assign(globalThis, saved));
  const actions = [];
  const findings = createFindings(root, {openComponent: id => actions.push(id)});
  const graph = fixture();
  const browserTime = Date.now();
  const facts = currentSnapshotFacts(snapshotFacts(graph, {age_seconds: 120, capture_freshness: 'fresh'}, browserTime), false, browserTime);
  findings.setSnapshot(graph, indexGraph(graph), facts);

  function matching(parent, className) {
    return parent.children.flatMap(child => [
      ...(child.className?.split(' ').includes(className) ? [child] : []),
      ...matching(child, className),
    ]);
  }
  const cards = matching(container, 'finding-card');
  const [path] = cards;
  assert.equal(matching(path, 'finding-name')[0].textContent, '/mnt/cache/appdata/<img src=/fixture onerror=alert(1)>');
  const workload = matching(path, 'finding-workload-link').find(control => control.children[0].textContent.startsWith('<img'));
  workload.listeners.get('click')();
  matching(path, 'finding-target-link')[0].listeners.get('click')();
  assert.deepEqual(actions, ['two', 'path']);
});
