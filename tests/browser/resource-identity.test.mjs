import assert from 'node:assert/strict';
import {test} from 'node:test';
import {componentOptionLabels, displayGraph} from '../../internal/server/static/resource-identity.js';

const live = {id: 'docker-network:present', kind: 'network', name: 'bridge', attributes: {
  namespace: 'docker', inventory_aliases: '["docker-network-name:old","docker-network-template:old"]',
}};
const container = {id: 'container:sample', kind: 'container', name: 'Example'};
const template = {id: 'template:sample', kind: 'docker_template', name: container.name, attributes: {template_status: 'different'}};
const templateLink = {from: template.id, to: live.id, relation: 'configured_for', confidence: 'observed',
  evidence: [{source: 'Unraid Docker template', detail: 'Saved Docker network assignment.'}]};

test('the display graph attaches matched saved settings to an installed component without changing the capture', () => {
  const installedLink = {...templateLink, from: container.id, relation: 'attached_to', evidence: [{source: 'docker inspect'}]};
  const raw = {nodes: [container, template, live], edges: [installedLink, templateLink]};
  const before = structuredClone(raw);
  const {graph, aliases, savedTemplates} = displayGraph(raw);
  assert.deepEqual(graph.nodes.map(node => node.id), [container.id, live.id]);
  assert.deepEqual(graph.edges, [installedLink, {...templateLink, from: container.id, savedTemplateId: template.id}]);
  assert.equal(savedTemplates.get(container.id), template);
  assert.equal(aliases.get(template.id), container.id);
  assert.equal(aliases.get('docker-network-name:old'), live.id);
  assert.deepEqual(raw, before);
});

test('ambiguous, offline-only, stale, and referenced templates keep their own component identity', () => {
  const raw = {nodes: [container, template, live], edges: [templateLink]};
  const cases = [
    {...raw, nodes: [template, live]},
    {...raw, nodes: [...raw.nodes, {...container, id: 'container:other', name: 'example'}]},
    {...raw, nodes: [...raw.nodes, {...template, id: 'template:other', attributes: {template_status: 'ambiguous'}}]},
    {...raw, nodes: [container, {...template, attributes: {template_status: 'unverified'}}, live]},
    {...raw, coverage: [{source: 'docker', stale: true}]},
    {...raw, coverage: [{source: 'docker-templates', stale: true}]},
    {...raw, edges: [...raw.edges, {...templateLink, from: container.id, to: template.id}]},
    {...raw, edges: [{...templateLink, relation: 'requires'}]},
  ];
  for (const candidate of cases) {
    const result = displayGraph(candidate);
    assert.equal(result.graph, candidate);
    assert.equal(result.savedTemplates.size, 0);
    assert.equal(result.aliases.has(template.id), false);
  }
});

test('ambiguous and malformed aliases never redirect a component', () => {
  const nodes = [live, {...live, id: 'docker-network:other', attributes: {inventory_aliases: '["docker-network-name:old","docker-network:present",42]'}},
    {...live, id: 'docker-network:invalid', attributes: {inventory_aliases: 'invalid'}}];
  const {aliases} = displayGraph({nodes, edges: []});
  assert.deepEqual([...aliases], [['docker-network-template:old', live.id]]);
});

test('same-name verified resources retain distinct, deterministic picker labels', () => {
  const nodes = [
    live, {...live, id: 'docker-network:second'},
    {...live, id: 'vm-bridge:sample', attributes: {manager: 'libvirt', network_type: 'bridge'}},
    {...live, id: 'template-network:sample', attributes: {namespace: 'docker-template'}},
  ];
  const labels = componentOptionLabels(nodes);
  assert.deepEqual([...labels.values()], ['bridge · Docker network (1)', 'bridge · Docker network (2)',
    'bridge · VM bridge', 'bridge · Saved Docker network']);
  assert.deepEqual(componentOptionLabels(nodes.reverse()), labels);
});
