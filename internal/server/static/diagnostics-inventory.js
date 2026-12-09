const ranges = ['none', 'one', '2_to_4', '5_to_16', '17_to_64', '65_to_256', '257_to_1024', 'over_1024', 'unknown'];
const observations = ['current', 'stale', 'future', 'coverage_unknown', 'different_observation', 'malformed', 'not_captured'];
const relationNames = ['mounts', 'disk_on', 'hosted_on', 'within_share', 'attached_to', 'configured_for',
  'shares_network_namespace', 'requires', 'routes_to', 'protected_by', 'reads_from', 'pool_member', 'other', 'unknown'];
const confidenceLevels = ['observed', 'inferred', 'unknown'];
const filePlacements = ['unique_on_pools', 'unique_elsewhere', 'multiple', 'unverified'];
const storageResolution = ['verified', 'virtual_share', 'missing', 'unresolved', 'other', 'unknown'];

const fields = {
  graph: {
    criticality: ['low', 'normal', 'high', 'other', 'unknown'],
    incoming_degree: ranges,
    outgoing_degree: ranges,
    evidence_per_link: ranges,
  },
  storage_paths: {
    share_backing_reasons: [
      'aggregate_share_view', 'array_only_share_view', 'path_missing', 'unsupported_entry_type',
      'location_missing', 'location_unreadable', 'multiple_locations', 'location_check_limit', 'location_invalid',
      'location_unknown', 'backing_path_missing', 'backing_path_type_mismatch', 'exclusive_alias_unverified',
      'symlink', 'path_metadata_unavailable', 'mount_table_unavailable', 'mount_not_found', 'mount_scope_uncertain',
      'mount_backing_mismatch', 'volume_unverified', 'other', 'unknown',
    ],
    candidate_results: ['unreported', 'malformed', 'matched_none', 'matched_all', 'matched_some'],
    path_signals: ['existing_parent', 'missing_suffix', 'resolved_alias', 'covering_mount'],
    missing_path_consumers: ['running_container', 'container_other_state', 'vm', 'stopped_container',
      'saved_template_only', 'saved_template_unverified', 'no_workload_reference'],
    backing_evidence: ['direct_mount', 'exclusive_alias', 'share_reference', 'share_entry_location', 'other'],
    file_checks: [...observations.filter(value => value !== 'current'), 'complete', 'incomplete', 'no_pool_candidate'],
    entries_per_file_check: ranges,
  },
  storage_devices: {
    pool_health: ['healthy', 'degraded', 'unavailable', 'warning', 'standby', 'other', 'unknown'],
    pool_redundancy: ['single', 'mirror', 'mixed', 'raidz1', 'raidz2', 'raidz3', 'raid0', 'raid1', 'raid1c3',
      'raid1c4', 'raid10', 'dup', 'raid5', 'raid6', 'other', 'unknown'],
    pool_member_counts: ranges,
    pool_census: observations,
    pool_member_outcomes: ['available', 'unavailable', 'other', 'unknown'],
    outcome_observation: observations,
    mount_state: ['mounted', 'unmounted', 'other', 'unknown'],
    array_access: ['direct', 'emulated', 'other', 'unknown'],
    smart_status: ['passed', 'warning', 'attributes_only', 'other', 'unknown'],
    smart_observation: ['current', 'stale', 'future', 'malformed', 'not_captured'],
  },
  workloads: {
    docker_network_mode: ['bridge', 'default', 'host', 'none', 'container_namespace', 'other', 'unknown'],
    docker_mount_links: ranges,
    docker_mount_resolution: storageResolution,
    docker_port_evidence: ['configured_and_live', 'configured_only', 'live_only', 'not_recorded'],
    docker_engine_state: ['active', 'configured', 'disabled', 'other', 'unknown'],
    docker_engine_format: ['directory', 'image', 'other', 'unknown'],
    template_drift: ['network', 'paths', 'ports', 'other', 'unknown'],
    vm_autostart: ['enable', 'disable', 'other', 'unknown'],
    vm_storage_links: ranges,
    vm_disk_resolution: storageResolution,
    vm_network_type: ['bridge', 'network', 'other', 'unknown'],
    network_evidence: ['active_endpoint', 'configured_assignment', 'shared_namespace'],
  },
  shares: {
    inventory: ['listed', 'reference_only', 'other', 'unknown'],
    exclusive: ['yes', 'other', 'unknown'],
    primary: ['pool', 'array', 'other', 'unknown'],
    secondary: ['pool', 'array', 'none', 'other', 'unknown'],
    mover: ['primary_to_secondary', 'secondary_to_primary', 'none', 'other', 'unknown'],
    placement_mode: ['yes', 'no', 'only', 'prefer', 'other', 'unknown'],
  },
  native_api: {
    array: ['started', 'stopped', 'new_array', 'recon_disk', 'disable_disk', 'swap_dsbl', 'invalid_expansion',
      'parity_not_biggest', 'too_many_missing_disks', 'new_disk_too_small', 'no_data_disks', 'other', 'unknown'],
    disks: ['disk_ok', 'disk_np', 'disk_np_missing', 'disk_invalid', 'disk_wrong', 'disk_dsbl',
      'disk_np_dsbl', 'disk_dsbl_new', 'disk_new', 'other', 'unknown'],
    docker: ['running', 'paused', 'exited', 'other', 'unknown'],
    vms: ['nostate', 'running', 'idle', 'paused', 'shutdown', 'shutoff', 'crashed', 'pmsuspended', 'other', 'unknown'],
  },
};

function isRecord(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function get(value, key) {
  return isRecord(value) && Object.hasOwn(value, key) ? value[key] : undefined;
}

function countBy(value, keys) {
  const result = {};
  for (const key of keys) {
    const count = get(value, key);
    if (Number.isSafeInteger(count) && count >= 0 && count <= 1000000) result[key] = count;
  }
  return Object.keys(result).length ? result : undefined;
}

// Treat the native diagnostic response as data, applying the same field and
// enum boundaries even if an older worker or tampered browser response differs.
export function projectInventoryDetail(value) {
  const available = get(value, 'available');
  if (typeof available !== 'boolean' || Object.keys(fields).some(key => !isRecord(get(value, key)))) return undefined;
  const result = {available};
  for (const [section, definitions] of Object.entries(fields)) {
    const projected = {};
    if (available) {
      for (const [field, categories] of Object.entries(definitions)) {
        const counts = countBy(get(value[section], field), categories);
        if (counts) projected[field] = counts;
      }
    }
    result[section] = projected;
  }
  if (!available) return result;
  const confidence = get(value.graph, 'relations_by_confidence');
  const relations = {};
  for (const level of confidenceLevels) {
    const counts = countBy(get(confidence, level), relationNames);
    if (counts) relations[level] = counts;
  }
  if (Object.keys(relations).length) result.graph.relations_by_confidence = relations;
  const placements = get(value.storage_paths, 'file_placements');
  if (filePlacements.every(field => ranges.includes(get(placements, field)))) {
    result.storage_paths.file_placements = Object.fromEntries(filePlacements.map(field => [field, placements[field]]));
  }
  return result;
}
