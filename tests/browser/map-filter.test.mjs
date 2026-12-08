import assert from 'node:assert/strict';
import {test} from 'node:test';
import {indexGraph} from '../../internal/server/static/explorer.js';
import {edgeKey, exactEdgeIndex, groupRelationships, projectMap} from '../../internal/server/static/map-model.js';

function node(id, kind) {
  return {id, name: id, kind};
}

function edge(from, to, confidence = 'observed', relation = 'mounts') {
  return {from, to, confidence, relation};
}

function project(graph, {anchor = 'app', filter = {}, trace, hide} = {}) {
  const index = indexGraph(graph);
  return projectMap(index, exactEdgeIndex(graph, index), anchor, filter, trace, new Set(), hide);
}

const hideInferredDisks = (kind, confidence) => kind === 'disk' && confidence === 'inferred';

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
