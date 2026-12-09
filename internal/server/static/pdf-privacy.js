import {backendText} from './backend-text.js';
import {captureStateLabel, componentName, coverageSourceLabel, dateText, displayLabel, evidenceSourceLabel} from './explorer.js';
import {t} from './i18n.js';

const kinds = new Set([
  'backup', 'container', 'device', 'disk', 'docker_template', 'filesystem', 'host', 'network', 'pool', 'service', 'share', 'storage_path', 'vm',
]);
const relations = new Set([
  'attached_to', 'configured_for', 'disk_on', 'hosted_on', 'mounts', 'pool_member', 'protected_by', 'reads_from', 'requires', 'routes_to',
  'shares_network_namespace', 'within_share',
]);
const confidences = new Set(['observed', 'inferred']);
const sourceCategories = new Map([
  ['docker', 'docker'], ['docker inspect', 'docker'], ['docker-dependencies', 'docker-dependencies'],
  ['Docker unresolved network reference', 'docker-dependencies'],
  ['docker-engine', 'docker-engine'], ['Docker engine mount', 'docker-engine'], ['Unraid Docker configuration', 'docker-engine'],
  ['docker-templates', 'docker-templates'], ['Unraid Docker template', 'docker-templates'],
  ['libvirt', 'libvirt'], ['libvirt domain XML', 'libvirt'], ['libvirt-dependencies', 'libvirt-dependencies'],
  ['unraid', 'unraid'], ['unraid-api', 'unraid-api'],
  ['unraid-shares', 'unraid-shares'], ['Unraid user share path', 'unraid-shares'],
  ['unraid-storage', 'unraid-storage'], ['storage-topology', 'storage-topology'], ['Native filesystem topology', 'storage-topology'],
  ['storage-path-resolution', 'storage-path-resolution'],
  ['Unraid disks.ini and kernel mount table', 'storage-path-resolution'],
  ['Unraid exclusive share and kernel mount table', 'storage-path-resolution'],
  ['Unraid share entry location and kernel mount table', 'storage-path-resolution'],
  ['operator-dependencies', 'operator-dependencies'], ['Operator declaration', 'operator-dependencies'],
  ['Caddy route configuration', 'operator-dependencies'],
]);

function knownLabel(value, allowed, shared) {
  return displayLabel(typeof value === 'string' && (!shared || allowed.has(value)) ? value : 'unknown');
}

function evidenceAge(value, capturedAt) {
  const elapsed = typeof value === 'string' && typeof capturedAt === 'string' ? Date.parse(capturedAt) - Date.parse(value) : NaN;
  if (!Number.isFinite(elapsed)) return t('Observation time unavailable');
  if (elapsed < 0) return t('After capture');
  if (elapsed < 60_000) return t('Under 1 minute');
  if (elapsed < 900_000) return t('1 to 15 minutes');
  if (elapsed < 3_600_000) return t('15 minutes to 1 hour');
  if (elapsed < 86_400_000) return t('1 hour to 1 day');
  if (elapsed < 604_800_000) return t('1 to 7 days');
  return t('Over 7 days');
}

// Shared PDFs use fixed display vocabulary and report-local resource aliases.
// Keep input IDs as private lookup keys and build evidence rows explicitly.
export function createPDFPrivacy(nodes, {shared = false} = {}) {
  const aliases = new Map();
  const counters = new Map();
  const kindCode = value => kinds.has(value) ? value : 'unknown';
  const kind = value => knownLabel(value, kinds, shared);
  const records = nodes instanceof Map ? nodes.values() : Array.isArray(nodes) ? nodes : [];
  for (const node of records) {
    if (typeof node?.id !== 'string' || aliases.has(node.id)) continue;
    if (!shared) {
      aliases.set(node.id, componentName(node));
      continue;
    }
    const code = kindCode(node.kind);
    const ordinal = (counters.get(code) ?? 0) + 1;
    counters.set(code, ordinal);
    aliases.set(node.id, code === 'unknown' ? t('Resource {id}', {id: ordinal}) : t('{kind} {id}', {kind: kind(code), id: ordinal}));
  }
  const alias = id => aliases.get(id) || t('Unknown component');
  const source = value => shared ? coverageSourceLabel(sourceCategories.get(value) ?? 'unknown')
    : typeof value === 'string' && value ? evidenceSourceLabel(value) : t('Source unavailable');
  function evidence(edge, capturedAt) {
    if (!Array.isArray(edge?.evidence) || (shared && edge.confidence !== 'observed')) return [];
    return edge.evidence.filter(item => typeof item?.source === 'string' && item.source.trim()).map(item => ({
      source: source(item.source),
      detail: shared ? '' : typeof item.detail === 'string' && item.detail ? backendText(item.detail) : t('No evidence detail was recorded.'),
      timing: shared ? evidenceAge(item.observed_at, capturedAt) : dateText(item.observed_at) || t('Observation time unavailable'),
    }));
  }
  return {
    shared, alias, kind, kindCode, source, evidence, captureState: captureStateLabel,
    relation: value => knownLabel(value, relations, shared), confidence: value => knownLabel(value, confidences, shared),
    time: value => shared ? '' : dateText(value),
  };
}
