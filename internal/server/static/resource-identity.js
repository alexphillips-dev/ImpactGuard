import {componentName} from './explorer.js';
import {number, t} from './i18n.js';
import {isComparableDockerTemplate} from './map-evidence-facts.js';
import {kindLabel} from './presentation.js';

function inventoryAliases(nodes) {
  const ids = new Set(nodes.map(node => node.id));
  const aliases = new Map();
  const conflicts = new Set();
  for (const node of nodes) {
    let previous;
    try {
      previous = JSON.parse(node.attributes?.inventory_aliases ?? '[]');
    } catch {
      continue;
    }
    if (!Array.isArray(previous)) continue;
    for (const id of previous) {
      if (typeof id !== 'string' || !id || ids.has(id) || conflicts.has(id)) continue;
      if (aliases.has(id) && aliases.get(id) !== node.id) {
        aliases.delete(id);
        conflicts.add(id);
      } else {
        aliases.set(id, node.id);
      }
    }
  }
  return aliases;
}

// The snapshot still owns analysis and simulation. These edges expose saved settings on the installed component.
export function displayGraph(graph) {
  const aliases = inventoryAliases(graph.nodes);
  const savedTemplates = new Map();
  const templatesByID = new Map();
  const byName = new Map();
  for (const node of graph.nodes) {
    if (node.kind !== 'container' && node.kind !== 'docker_template') continue;
    const name = node.name.toLowerCase();
    const candidates = byName.get(name) ?? {containers: [], templates: []};
    candidates[node.kind === 'container' ? 'containers' : 'templates'].push(node);
    byName.set(name, candidates);
  }
  const stale = graph.coverage?.some(source => source.stale === true &&
    (source.source === 'docker' || source.source === 'docker-templates'));
  if (!stale) {
    const unsupported = new Set();
    for (const {from, to, relation} of graph.edges) {
      unsupported.add(to);
      if (relation !== 'configured_for') unsupported.add(from);
    }
    for (const {containers, templates} of byName.values()) {
      if (containers.length !== 1 || templates.length !== 1) continue;
      const [container] = containers;
      const [template] = templates;
      if (container.name !== template.name || unsupported.has(template.id)
        || !isComparableDockerTemplate(template.attributes?.template_status)) continue;
      savedTemplates.set(container.id, template);
      templatesByID.set(template.id, container.id);
      aliases.set(template.id, container.id);
    }
  }
  if (!savedTemplates.size) return {graph, aliases, savedTemplates};
  const nodes = graph.nodes.filter(node => !templatesByID.has(node.id));
  const edges = graph.edges.map(edge => {
    const container = templatesByID.get(edge.from);
    return container ? {...edge, from: container, savedTemplateId: edge.from} : edge;
  });
  return {graph: {...graph, nodes, edges}, aliases, savedTemplates};
}

export function componentKindLabel(node) {
  if (node.kind === 'network') {
    const attrs = node.attributes;
    if (attrs?.namespace === 'docker') return t('Docker network');
    if (attrs?.namespace === 'docker-template') return t('Saved Docker network');
    if (attrs?.manager === 'libvirt') return attrs.network_type === 'bridge' ? t('VM bridge') : t('VM network');
  }
  return kindLabel(node.kind);
}

export function componentOptionLabels(nodes) {
  const groups = new Map();
  for (const node of nodes) {
    const label = t('{name} · {kind}', {name: componentName(node), kind: componentKindLabel(node)});
    const ids = groups.get(label) ?? [];
    ids.push(node.id);
    groups.set(label, ids);
  }
  const labels = new Map();
  const used = new Set(groups.keys());
  for (const [label, ids] of groups) {
    if (ids.length === 1) {
      labels.set(ids[0], label);
      continue;
    }
    let sequence = 1;
    for (const id of ids.sort()) {
      let unique;
      do {
        const ordinal = number(sequence++);
        const translated = t('{label} ({number})', {label, number: ordinal});
        unique = translated.includes(ordinal) ? translated : `${label} (${ordinal})`;
      } while (used.has(unique));
      used.add(unique);
      labels.set(id, unique);
    }
  }
  return labels;
}
