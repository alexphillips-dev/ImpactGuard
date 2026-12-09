import assert from 'node:assert/strict';
import test from 'node:test';
import {createPDFPrivacy} from '../../internal/server/static/pdf-privacy.js';

const capturedAt = '2026-12-09T15:20:00Z';
const observedAt = '2026-12-09T15:10:00Z';
const nodes = [
  {id: 'private-container-id', kind: 'container', name: 'local-test-container', attributes: {token: 'private-token'}},
  {id: '/mnt/user/sensitive', kind: 'storage_path', name: '/mnt/user/sensitive'},
  {id: 'another-private-container-id', kind: 'container', name: 'second-test-container'},
  {id: 'custom-private-id', kind: 'private-device-kind', name: 'private-device-name'},
];
const unknownSource = 'https://user:secret@192.0.2.1/private-source';
const edge = {
  from: nodes[0].id, to: nodes[1].id, relation: 'mounts', confidence: 'observed',
  evidence: [
    {source: 'docker inspect', detail: '/mnt/user/sensitive has a bind mount', observed_at: observedAt, context: 'private-context'},
    {source: unknownSource, detail: 'connection to private-host', observed_at: 'unavailable'},
  ],
};

test('shared PDF aliases repeat across relationships and omit local names and identifiers', () => {
  const privacy = createPDFPrivacy(new Map(nodes.map(node => [node.id, node])), {shared: true});
  assert.deepEqual(nodes.map(node => privacy.alias(node.id)), ['container 1', 'storage path 1', 'container 2', 'Resource 1']);
  assert.equal(privacy.alias(edge.from), 'container 1');
  assert.equal(privacy.alias(edge.to), 'storage path 1');
  assert.equal(privacy.alias('arbitrary-secret-id'), 'Unknown component');
  assert.equal(privacy.kind(nodes[3].kind), 'unknown');
  assert.equal(privacy.kindCode(nodes[3].kind), 'unknown');
  assert.equal(privacy.kindCode('network'), 'network');
  assert.equal(privacy.relation('mounts'), 'mounts');
  assert.equal(privacy.relation('/mnt/user/sensitive'), 'unknown');
  assert.equal(privacy.confidence('inferred'), 'inferred');
  assert.equal(privacy.confidence('arbitrary description'), 'unknown');
  assert.equal(privacy.captureState('arbitrary description'), 'Capture freshness unknown');
  assert.equal(privacy.captureState('stale'), 'Stale capture');
  assert.equal(privacy.time(capturedAt), '');
  assert.equal(createPDFPrivacy({nodes: []}, {shared: true}).alias(nodes[0].id), 'Unknown component');
});

test('shared PDF evidence comes from observed relationships with fixed source and relative age', () => {
  const privacy = createPDFPrivacy(nodes, {shared: true});
  assert.deepEqual(privacy.evidence(edge, capturedAt), [
    {source: 'Docker', detail: '', timing: '1 to 15 minutes'},
    {source: 'Unknown source', detail: '', timing: 'Observation time unavailable'},
  ]);
  assert.deepEqual(privacy.evidence({...edge, confidence: 'inferred'}, capturedAt), []);
  assert.deepEqual(privacy.evidence({...edge, confidence: 'custom confidence'}, capturedAt), []);
  assert.deepEqual(privacy.evidence({...edge, evidence: [null, 'raw evidence', {detail: 'raw description'}]}, capturedAt), []);
  assert.equal(privacy.evidence(edge, null)[0].timing, 'Observation time unavailable');
  assert.equal(privacy.evidence(edge, '2026-12-09T15:00:00Z')[0].timing, 'After capture');
  assert.deepEqual(privacy.evidence({...edge, relation: 'configured_for', evidence: [
    {source: 'Docker unresolved network reference', detail: 'private old network identity', observed_at: observedAt},
  ]}, capturedAt), [{source: 'Docker dependencies', detail: '', timing: '1 to 15 minutes'}]);
  const encoded = JSON.stringify(privacy.evidence(edge, capturedAt));
  for (const secret of [nodes[0].id, nodes[0].name, nodes[0].attributes.token, nodes[1].name, observedAt, capturedAt, 'private-context', 'secret', 'private-host']) {
    assert.ok(!encoded.includes(secret), `found identifying value ${secret}`);
  }
});

test('named PDF keeps its local labels, observation times and qualitative evidence', () => {
  const privacy = createPDFPrivacy(nodes);
  assert.equal(privacy.shared, false);
  assert.equal(privacy.alias(nodes[0].id), 'local-test-container');
  assert.equal(privacy.alias(nodes[1].id), '/mnt/user/sensitive');
  assert.equal(privacy.kind(nodes[3].kind), 'private-device-kind');
  assert.ok(privacy.time(capturedAt));
  const [first, second] = privacy.evidence({...edge, confidence: 'inferred'}, capturedAt);
  assert.equal(first.detail, edge.evidence[0].detail);
  assert.equal(first.timing, privacy.time(observedAt));
  assert.equal(second.source, unknownSource);
  assert.equal(second.timing, 'Observation time unavailable');
});
