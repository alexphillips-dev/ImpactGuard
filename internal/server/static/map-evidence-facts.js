import {dateText} from './explorer.js';
import {locale, number, t} from './i18n.js';

const shareReasons = new Map([
  ['aggregate_share_view', t('This is the aggregate user-share mount.')],
  ['array_only_share_view', t('This path uses the array-only user-share view.')],
  ['path_missing', t('The configured share entry is missing.')],
  ['unsupported_entry_type', t('The share entry is neither a file nor a directory.')],
  ['location_missing', t('Unraid returned no storage location for this entry.')],
  ['location_unreadable', t('ImpactGuard could not read the current share location.')],
  ['multiple_locations', t('Unraid reports multiple storage locations for this entry. The map shows the candidates ImpactGuard could check.')],
  ['location_check_limit', t('ImpactGuard reached its limit for checking reported share locations.')],
  ['location_invalid', t('Unraid returned a location that could not be interpreted.')],
  ['location_unknown', t('The location is outside the known disk and pool inventory.')],
  ['backing_path_missing', t('The matching path is missing from the reported volume.')],
  ['backing_path_type_mismatch', t('The share entry and backing path have different types.')],
  ['exclusive_alias_unverified', t('ImpactGuard could not verify the exclusive share link.')],
]);

const pathReasons = new Map([
  ['invalid_path', t('The configured path could not be checked as a local path.')],
  ['outside_managed_storage', t('The path is outside managed storage.')],
  ['external_mount', t('The kernel reports a covering mount outside Unraid-managed storage. The entry and its physical ownership remain unverified.')],
  ['volume_unverified', t('ImpactGuard could not verify the disk or pool.')],
  ['mount_table_unavailable', t('Kernel mount evidence is unavailable.')],
  ['mount_not_found', t('The expected mount could not be found.')],
  ['mount_scope_uncertain', t('A covering mount could not be verified.')],
  ['mount_backing_mismatch', t('Kernel mount evidence and volume inventory differ.')],
  ['symlink', t('A symbolic link prevented verification of the path.')],
  ['path_metadata_unavailable', t('ImpactGuard could not read path metadata.')],
]);

const templateStatus = new Map([
  ['matches', t('Captured settings match')], ['different', t('Configuration differs')],
  ['installed', t('Installed match · comparison incomplete')],
  ['saved_only', t('Saved only')], ['unverified', t('Installed configuration unverified')], ['ambiguous', t('Multiple possible matches')],
]);
const comparableTemplateStatuses = new Set(['matches', 'different', 'installed']);
const templateDifference = new Map([
  ['paths', t('Paths')], ['ports', t('Ports')], ['network', t('Network')],
]);
const moverDirections = new Map([
  ['primary_to_secondary', t('Primary to secondary')], ['secondary_to_primary', t('Secondary to primary')], ['none', t('None')],
]);
const storageMountKinds = new Map([
  ['smb', t('SMB mount')], ['nfs', t('NFS mount')], ['local', t('Local unmanaged mount')],
]);
const sourceMountTypes = new Map([
  ['bind', t('Bind mount')], ['volume', t('Docker volume')], ['block', t('Block device')],
]);
const engineStates = new Map([
  ['configured', t('Configured backing')], ['active', t('Active backing verified')], ['disabled', t('Docker disabled')],
]);
const engineStorageTypes = new Map([
  ['image', t('Disk image')], ['directory', t('Directory')],
]);
const workloadStates = new Map([
  ['running', t('Running')], ['paused', t('Paused')], ['created', t('Created')], ['restarting', t('Restarting')],
  ['exited', t('Exited')], ['dead', t('Dead')], ['removing', t('Removing')], ['idle', t('Idle')],
  ['in shutdown', t('Shutting down')], ['shut off', t('Shut off')], ['crashed', t('Crashed')],
  ['pmsuspended', t('Suspended')], ['blocked', t('Blocked')],
]);
const autostartStates = new Map([['enable', t('Enabled')], ['disable', t('Disabled')]]);
const mountStates = new Map([
  ['mounted', t('Mounted')], ['unmounted', t('Unmounted')], ['unknown', t('Mount state unknown')],
]);
const storageHealth = new Map([
  ['healthy', t('Healthy')], ['degraded', t('Degraded')], ['unavailable', t('Unavailable')],
  ['unknown', t('Unknown')], ['standby', t('Standby')], ['warning', t('Warning')],
]);
const storageLayouts = new Map([
  ['single', t('Single device')], ['mirror', t('Mirror')], ['mixed', t('Mixed profiles')], ['unknown', t('Unknown')],
  ['raidz1', 'RAIDZ1'], ['raidz2', 'RAIDZ2'], ['raidz3', 'RAIDZ3'],
  ['raid0', 'RAID 0'], ['raid1', 'RAID 1'], ['raid1c3', 'RAID1C3'], ['raid1c4', 'RAID1C4'], ['raid10', 'RAID 10'],
  ['raid5', 'RAID 5'], ['raid6', 'RAID 6'], ['dup', t('Duplicated blocks')],
]);
const arrayAccess = new Map([['direct', t('Mounted directly')], ['emulated', t('Mounted with parity emulation')]]);
const smartStates = new Map([
  ['passed', t('Passed')], ['warning', t('Warning')], ['attributes_only', t('Attributes available')],
]);
const nativeRuntime = new Map([
  ['started', t('Started')], ['stopped', t('Stopped')], ['shutoff', t('Shut off')],
  ['shutdown', t('Shutting down')], ['nostate', t('Unknown')],
  ['new_array', t('New array')], ['recon_disk', t('Disk reconstruction')],
  ['disable_disk', t('Array disk disabled')], ['swap_dsbl', t('Disabled disk swap')],
  ['invalid_expansion', t('Invalid array expansion')], ['parity_not_biggest', t('Parity disk too small')],
  ['too_many_missing_disks', t('Too many missing disks')], ['new_disk_too_small', t('Replacement disk too small')],
  ['no_data_disks', t('No data disks')],
  ['disk_ok', t('Healthy')], ['disk_np', t('Missing')], ['disk_np_missing', t('Missing')],
  ['disk_dsbl', t('Disabled')], ['disk_np_dsbl', t('Disabled')], ['disk_dsbl_new', t('Disabled replacement')],
  ['disk_new', t('New disk')], ['disk_wrong', t('Unexpected disk')], ['disk_invalid', t('Invalid')],
]);
const networkManagers = new Map([
  ['docker', t('Docker')], ['docker-template', t('Saved Docker template')], ['libvirt', t('libvirt')],
]);
const networkTypes = new Map([['bridge', t('Bridge')], ['network', t('Virtual network')]]);
const listFormatter = new Intl.ListFormat(locale);

export function isComparableDockerTemplate(status) {
  return comparableTemplateStatuses.has(status);
}

export function dockerTemplateStatusLabel(status) {
  return templateStatus.get(status);
}

function storageDestination(kind, name) {
  if (kind === 'array') return t('Array');
  if (kind === 'none') return t('None');
  if (kind === 'pool') return name;
}

function formatPortBindings(raw) {
  if (typeof raw !== 'string' || !raw.length) return '';
  let ports;
  try {
    ports = JSON.parse(raw);
  } catch {
    return '';
  }
  if (!ports || typeof ports !== 'object' || Array.isArray(ports)) return '';
  const bindings = [];
  for (const [target, mappings] of Object.entries(ports)) {
    if (!/^\d{1,5}\/(?:tcp|udp|sctp)$/.test(target) || !Array.isArray(mappings)) continue;
    for (const mapping of mappings) {
      if (typeof mapping?.HostPort !== 'string' || !/^\d{1,5}$/.test(mapping.HostPort)) continue;
      const address = typeof mapping.HostIP === 'string' ? mapping.HostIP : '';
      if (address && !/^[a-f0-9:.]+$/i.test(address)) continue;
      const host = address.includes(':') ? `[${address}]:${mapping.HostPort}` : address ? `${address}:${mapping.HostPort}` : mapping.HostPort;
      bindings.push(t('{from} → {to}', {from: host, to: target}));
    }
  }
  return listFormatter.format(bindings);
}

function storagePathFacts(node, attributes, connectedEdges, staleStorage) {
  const observed = attributes.storage_resolution === 'verified';
  const virtual = attributes.storage_resolution === 'virtual_share';
  const possible = virtual && connectedEdges.some(edge =>
    edge?.from === node.id && edge.relation === 'hosted_on' && edge.confidence === 'inferred');
  const badge = observed && !staleStorage ? t('Physically verified') : possible ? t('Share-level · possible backing') : virtual ? t('Share-level')
    : attributes.storage_resolution === 'missing' ? t('Path missing') : t('Physical backing unknown');
  const code = virtual ? attributes.storage_share_backing_reason : attributes.storage_unresolved_reason;
  const reason = (virtual ? shareReasons.get(code) : undefined) ?? pathReasons.get(code);
  const notes = [];
  if (reason) notes.push(reason);
  else if (virtual && !possible) notes.push(t('This snapshot has no recorded backing reason for this path.'));
  const {storage_backing_candidates: candidateCount, storage_backing_reported: reportCount} = attributes;
  if (virtual && /^\d+$/.test(candidateCount) && /^\d+$/.test(reportCount)) {
    const candidates = Number(candidateCount);
    const reported = Number(reportCount);
    if (Number.isSafeInteger(reported) && reported > 0 && candidates <= reported) {
      notes.push(t('{checked} of {reported} reported locations matched', {checked: number(candidates), reported: number(reported)}));
    }
  }
  return {badge, notes, fields: [
    [t('Mount type'), storageMountKinds.get(attributes.storage_mount_kind) ?? sourceMountTypes.get(attributes.mount_type)],
    [t('Mount point'), attributes.storage_mount_point],
    [t('Resolved path'), attributes.storage_resolved_path],
    [t('Deepest verified parent'), attributes.storage_existing_parent],
    [t('Missing portion'), attributes.storage_missing_suffix],
  ]};
}

// Show fields from the recorded graph schema. This presentation layer never enumerates raw attributes.
export function componentEvidenceFacts(node, connectedEdges = [], staleStorage = false) {
  const attributes = node?.attributes ?? {};
  let badge;
  let fields = [];
  let notes = [];
  switch (node?.kind) {
  case 'storage_path':
    ({badge, fields, notes} = storagePathFacts(node, attributes, Array.isArray(connectedEdges) ? connectedEdges : [], staleStorage));
    break;
  case 'share':
    fields = [
      [t('Primary storage'), storageDestination(attributes.storage_primary_kind, attributes.storage_primary)],
      [t('Secondary storage'), storageDestination(attributes.storage_secondary_kind, attributes.storage_secondary)],
      [t('Mover direction'), moverDirections.get(attributes.storage_mover)],
      [t('Exclusive access'), attributes.exclusive === 'yes' ? t('Enabled') : ''],
    ];
    break;
  case 'docker_template': {
    badge = dockerTemplateStatusLabel(attributes.template_status);
    const differences = typeof attributes.template_differences === 'string'
      ? attributes.template_differences.split(',').map(item => templateDifference.get(item)).filter(Boolean) : [];
    fields = [
      [t('Differences'), listFormatter.format(differences)],
      [t('Saved network mode'), attributes.network_mode],
      [t('Saved port mappings'), formatPortBindings(attributes.ports_configured)],
    ];
    break;
  }
  case 'container':
    badge = workloadStates.get(attributes.state);
    fields = [
      [t('Container image'), attributes.image],
      [t('Network mode'), attributes.network_mode],
      [t('Configured port mappings'), formatPortBindings(attributes.ports_configured)],
      [t('Published ports at capture'), formatPortBindings(attributes.ports_live)],
    ];
    break;
  case 'vm':
    badge = workloadStates.get(attributes.state);
    fields = [[t('Autostart'), autostartStates.get(attributes.autostart)]];
    break;
  case 'pool':
  case 'disk':
    badge = mountStates.get(attributes.mount_state);
    fields = [
      [t('Filesystem'), attributes.filesystem],
      [t('Expected mount point'), attributes.mount_point],
      [t('Storage health'), storageHealth.get(attributes.storage_health)],
      [t('Redundancy profile'), storageLayouts.get(attributes.storage_redundancy)],
      [t('Pool members'), /^\d{1,3}$/.test(attributes.storage_members) ? number(Number(attributes.storage_members)) : ''],
      [t('Array slot access'), arrayAccess.get(attributes.storage_array_access)],
      [t('Cached SMART status'), smartStates.get(attributes.storage_smart)],
      [t('SMART observed at'), dateText(attributes.storage_smart_observed_at)],
    ];
    break;
  case 'network':
    fields = [
      [t('Network manager'), networkManagers.get(attributes.manager || attributes.namespace)],
      [t('Network type'), networkTypes.get(attributes.network_type)],
    ];
    break;
  case 'service':
    if (node.id === 'service:docker-engine') {
      badge = engineStates.get(attributes.docker_engine_state);
      fields = [[t('Saved storage format'), engineStorageTypes.get(attributes.docker_engine_storage)]];
    }
    break;
  }
  const apiState = attributes.unraid_api_docker_state || attributes.unraid_api_vm_state;
  fields.push(
    [t('Unraid API array state'), nativeRuntime.get(attributes.unraid_api_array_state)],
    [t('Unraid API disk status'), nativeRuntime.get(attributes.unraid_api_disk_status)],
    [t('Unraid API workload state'), workloadStates.get(apiState) ?? nativeRuntime.get(apiState)],
  );
  return {badges: badge ? [badge] : [], fields: fields.filter(([, value]) => typeof value === 'string' && value.trim()), notes};
}
