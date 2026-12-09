import {p, t, msg} from './i18n.js';

// Stable prose emitted by the read-only collectors and analyzer. Keep API and
// snapshot fields in their original format and translate them at presentation.
const backendMessages = new Set([
  msg('Collector unavailable. Check component state and permissions.'),
  msg('Latest collection was incomplete. Showing the last complete observation.'),
  msg('Local active and inactive VM definitions were enumerated.'),
  msg('Some VM disk backing or network types cannot be resolved from the supported metadata.'),
  msg('VM Manager is disabled in Unraid settings.'),
  msg('The local libvirt service could not be reached.'),
  msg('The local libvirt inventory timed out.'),
  msg('The local libvirt inventory exceeded the collection limit.'),
  msg('The local libvirt client is unavailable.'),
  msg('Access to the local libvirt inventory was denied.'),
  msg('The local read-only libvirt inventory could not be read.'),
  msg('Libvirt reported no active or inactive VM definitions.'),
  msg('Some VM definitions or status fields were unavailable or could not be validated.'),
  msg('Container runtime, mounts, and observed network assignments; Unraid templates are outside this source.'),
  msg('Some explicit Docker network namespace references could not be resolved from the captured inventory.'),
  msg('Saved Unraid Docker paths, published port settings, and network assignments.'),
  msg('Saved Docker templates could not be read.'),
  msg('Some saved Docker templates or settings could not be verified.'),
  msg('Saved Docker network assignment.'),
  msg('The recorded Docker network ID is absent from the current inventory.'),
  msg('Saved Docker engine storage location.'),
  msg('The local Docker data root is backed by this loop image.'),
  msg('The local Docker data root is backed by this directory bind mount.'),
  msg('The inspected container uses the local Docker engine.'),
  msg('Docker engine storage verified against the active local data-root mount.'),
  msg('Saved Docker engine storage was read. The active backing could not be verified.'),
  msg('Docker is disabled in Unraid settings.'),
  msg('Docker engine storage settings were unavailable or invalid.'),
  msg('The active Docker backing was verified. Saved storage settings were unavailable or invalid.'),
  msg('The operator dependency catalog was read.'),
  msg('The operator dependency catalog is invalid.'),
  msg('The operator dependency catalog could not be read.'),
  msg('No operator dependencies could be matched because current Docker inventory was unavailable.'),
  msg('Some operator dependencies could not be matched to uniquely named installed containers.'),
  msg('The operator declared this application dependency.'),
  msg('The operator declared this proxy route.'),
  msg('An explicit Caddy upstream matches a named container on the same Docker network.'),
  msg('The operator dependency catalog and Caddy route configuration were read.'),
  msg('The Caddy route configuration could not be read.'),
  msg('Some Caddy upstreams could not be matched to uniquely named containers on a shared Docker network.'),
  msg('Some missing observations lack current, comparable source coverage. Their removal could not be verified.'),
  msg('Some virtual machine disks and networks could not be compared because the captures show different VM definitions.'),
  msg('Docker network membership'),
  msg('docker inspect'),
  msg('libvirt domain XML'),
  msg('Unraid user share path'),
  msg('Unraid disks.ini and kernel mount table'),
  msg('Unraid exclusive share and kernel mount table'),
  msg('Unraid share entry location and kernel mount table'),
  msg('Direct paths checked against Unraid storage state and kernel mounts.'),
  msg('The configured symlink resolves to a path on verified Unraid storage.'),
  msg('Unraid disk and pool state was unavailable.'),
  msg('Native Unraid API status observations were read.'),
  msg('The native Unraid API status query was incomplete.'),
  msg('The native Unraid API did not return usable status observations.'),
  msg('Unraid API status could not be read.'),
  msg('The local Unraid API key could not be read safely.'),
  msg('Native Unraid API integration has not been verified for this Unraid version.'),
  msg('Native filesystem membership matched the Unraid pool slot.'),
  msg('The storage path inspection limit was reached.'),
  msg('Some configured paths have virtual backing or unresolved physical ownership.'),
  msg('Virtual user-share views do not identify where a file is physically stored.'),
  msg('The kernel mount table could not be opened.'),
  msg('Access to the kernel mount table was denied.'),
  msg('The kernel mount table could not be read.'),
  msg('The kernel mount table exceeded the total size limit.'),
  msg('The kernel mount table was empty.'),
  msg('A kernel mount table record exceeded the size limit.'),
  msg('Some kernel mount records could not be used. Direct storage paths can still be verified where the evidence is complete.'),
  msg('ImpactGuard could not verify physical storage from the kernel mount records.'),
  msg('Unraid lists this volume for the configured share entry, and the direct path was verified at capture time. Its descendants and currently attached mounts require separate verification.'),
  msg('File location metadata verified entries under this configured share path.'),
  msg('Unraid reports exclusive access. The live share symlink and kernel mount records verify the backing pool for this configured path.'),
  msg('The collector could not find the configured local path beneath its verified mounted storage.'),
  msg('The current physical ownership or existence of the configured path has not been verified.'),
  msg('The path uses a virtual user share. The physical backing can span storage devices.'),
  msg('Check whether this stored assignment is still intended and verify it when the workload starts.'),
  msg('Confirm the storage is mounted and restore or correct the configured path before this change.'),
  msg('Review source coverage and collect an updated snapshot before judging the full change impact.'),
  msg('Verify restoration from an independent backup covering the affected data and keep a rollback option.'),
  msg('Review individual components for findings and references omitted from this large report.'),
  msg('Verify each path, its backing storage, and any mover or share settings before changing it.'),
  msg('Check both host port mappings before recreating the selected container.'),
  msg('Maintenance Planner'),
  msg('An earlier simulated start would publish the same host port.'),
  msg('The plan cannot establish whether the other container will publish the same host port.'),
  msg('Source observations are from a previous capture.'),
  msg('Source observations are from a previous capture. VM Manager is disabled. Stored VM definitions could not be checked.'),
  msg('This capture contains no coverage record for the source.'),
  msg('A prerequisite becomes unavailable. Dependents may lose access while it is down.'),
  msg('The component is removed without a working replacement. Existing references may remain.'),
  msg('An update can interrupt the current endpoint or replace its configuration when it restarts.'),
  msg('A cutover can change access to disks, paths, or endpoints until target mappings are verified.'),
  msg('Consumers may retain the old path and lose access until their mappings are updated.'),
  msg('A network change may interrupt attached endpoints or change their addresses and routes.'),
  msg('Confirm the component and its source coverage.'),
  msg('Review the direct consumers and verify downstream services when access returns.'),
  msg('Identify and relocate required data or references before removal.'),
  msg('Verify a replacement, recovery prerequisites, and a rollback option.'),
  msg('Compare desired and current settings, then review restart requirements.'),
  msg('Verify mounted data, published ports, and upstream service health after the update.'),
  msg('Verify target storage and network mappings before cutover.'),
  msg('Confirm required data is available in the target and retain a rollback option.'),
  msg('Review bind destinations and VM disk references that use the selected path.'),
  msg('Verify the new path, backing storage, and access after changing the mapping.'),
  msg('Review active attachments and stored attachments separately.'),
  msg('Verify expected routes and endpoint connectivity after the network change.'),
  msg('Refresh stale inventory before comparing restore evidence with configuration.'),
  msg('This report contains only part of the affected inventory. Confirm the full recovery scope before validating a backup.'),
  msg('Capture current workload, storage, and network mappings and retain a rollback copy.'),
  msg('Confirm the selected component and all physical backing paths in Unraid.'),
  msg('Review independent backup scope and complete a restore drill before destructive maintenance.'),
  msg('Use the appropriate Unraid manual procedure and validate workload access before ending maintenance.'),
  msg('If validation fails, stop changes, preserve source data, and follow the independently verified rollback procedure.'),
  msg('Verify possible dependencies separately. The restore order covers observed relationships.'),
  msg('Verify additional external prerequisites in the full inventory.'),
  msg('Resolve cyclic dependency ordering manually before attempting recovery.'),
  msg('Pause destructive maintenance until the needed restore evidence is available.'),
  msg('Operator evidence records a successful drill of the same artifact and dependency scope.'),
  msg('Operator evidence records a readable independent backup for this scope.'),
  msg('Current matching backup or restore-drill evidence is unavailable.'),
  msg('Some impact details are abbreviated to keep this report usable. Counts include every discovered impact.'),
  msg('Some relationship types have no defined scenario semantics. They were excluded from the impact count.'),
  msg('No downstream dependencies discovered; absence of evidence is not proof of safety.'),
  msg('Qualitative estimate based on the scenario, dependency counts, criticality, and observed blockers.'),
  msg('Qualitative estimate based on the scenario, dependency counts, criticality, and observed blockers. Incomplete coverage or evidence limits the scope of the assessment.'),
  msg('Coverage or evidence is incomplete. The assessment cannot establish risk for this change.'),
  msg('Refresh inventory to capture the first snapshot.'),
  msg('Snapshot history is temporarily unavailable.'),
  msg('Choose two different saved snapshots.'),
  msg('A selected snapshot is no longer available. Reload saved snapshots.'),
]);

const vmEvidence = new Map([
  ['Local file disk source', [
    msg('Local file disk source in the current definition.'), msg('Local file disk source in the saved definition.'),
    msg('Local file disk source for {device} in the current definition.'), msg('Local file disk source for {device} in the saved definition.'),
  ]],
  ['Local block disk source', [
    msg('Local block disk source in the current definition.'), msg('Local block disk source in the saved definition.'),
    msg('Local block disk source for {device} in the current definition.'), msg('Local block disk source for {device} in the saved definition.'),
  ]],
  ['Local file backing image', [
    msg('Local file backing image in the current definition.'), msg('Local file backing image in the saved definition.'),
    msg('Local file backing image for {device} in the current definition.'), msg('Local file backing image for {device} in the saved definition.'),
  ]],
  ['Local block backing image', [
    msg('Local block backing image in the current definition.'), msg('Local block backing image in the saved definition.'),
    msg('Local block backing image for {device} in the current definition.'), msg('Local block backing image for {device} in the saved definition.'),
  ]],
  ['Configured host bridge', [
    msg('Configured host bridge in the current definition.'), msg('Configured host bridge in the saved definition.'),
  ]],
  ['Configured libvirt virtual network', [
    msg('Configured libvirt virtual network in the current definition.'), msg('Configured libvirt virtual network in the saved definition.'),
  ]],
]);

const coverageStatus = {
  complete: msg('complete'), partial: msg('partial'), unavailable: msg('unavailable'),
  demo: msg('demo'), stale: msg('stale'), unknown: msg('unknown'),
};

const coverageSubject = {
  'Unraid disk and pool inventory': msg('Unraid disk and pool inventory'),
  'Unraid share inventory and configured storage policy': msg('Unraid share inventory and configured storage policy'),
};

const collectorNames = {
  docker: msg('Docker'),
  'docker-dependencies': msg('Docker dependencies'),
  'docker-engine': msg('Docker engine storage'),
  'docker-templates': msg('Saved Docker templates'),
  'operator-dependencies': msg('Operator dependencies'),
  libvirt: msg('VM definitions'),
  'libvirt-dependencies': msg('VM dependencies'),
  'unraid-storage': msg('Storage inventory'),
  'unraid-api': msg('Native Unraid API'),
  'storage-topology': msg('Pool and array health'),
  'unraid-shares': msg('Share configuration'),
  'storage-path-resolution': msg('Storage paths'),
};

export function backendText(value) {
  if (typeof value !== 'string') return '';
  let match = /^(\d+) Docker inventory entries could not be inspected within the capture limits\.$/.exec(value);
  if (match) return p('{count} Docker inventory entry could not be inspected within the capture limits.',
    '{count} Docker inventory entries could not be inspected within the capture limits.', Number(match[1]));

  match = /^Configured path uses the ((?:\/mnt\/)?user0?) virtual share view\.$/.exec(value);
  if (match) return t('Configured path uses the {path} virtual share view.', {path: match[1]});
  match = /^The local ([^ ]+) mount at (.+) covers the configured path; no symlinks were found\.$/s.exec(value);
  if (match) return t('The local {filesystem} mount at {path} covers the configured path; no symlinks were found.', {filesystem: match[1], path: match[2]});
  match = /^(bind|volume|tmpfs|image|npipe|cluster) mount (.+?) from (.*) \(writable: (true|false)\)$/s.exec(value);
  if (match) return t('{type} mount {target} from {source} (writable: {writable})', {
    type: match[1], target: match[2], source: match[3], writable: match[4] === 'true' ? t('true') : t('false'),
  });
  match = /^Saved bind mount (.+) \(read only: (true|false)\)$/s.exec(value);
  if (match) return t('Saved bind mount {target} (read only: {readOnly})', {
    target: match[1], readOnly: match[2] === 'true' ? t('true') : t('false'),
  });
  match = /^Stored Docker network assignment: (.+)$/s.exec(value);
  if (match) return t('Stored Docker network assignment: {name}', {name: match[1]});
  match = /^Active Docker endpoint on (.+)$/s.exec(value);
  if (match) return t('Active Docker endpoint on {name}', {name: match[1]});
  match = /^The selected container requests (\S+)\. Another container publishes the overlapping (\S+)\.$/.exec(value);
  if (match) return t('The selected container requests {requested}. Another container publishes the overlapping {published}.', {requested: match[1], published: match[2]});
  match = /^Another container publishes (\S+)\. The selected mapping uses an unverified default host address\.$/.exec(value);
  if (match) return t('Another container publishes {published}. The selected mapping uses an unverified default host address.', {published: match[1]});

  match = /^(Local (?:file|block) (?:disk source|backing image)|Configured (?:host bridge|libvirt virtual network))(?: for ([\w.-]+))? in the (current|saved) definition\.$/.exec(value);
  if (match) {
    const template = vmEvidence.get(match[1])?.[(match[2] ? 2 : 0) + (match[3] === 'saved' ? 1 : 0)];
    if (template) return t(template, {device: match[2]});
  }
  match = /^Source coverage is ([a-z]+)\.( VM Manager is disabled\. Stored VM definitions could not be checked\.)?$/.exec(value);
  if (match && Object.hasOwn(coverageStatus, match[1])) {
    const status = t(coverageStatus[match[1]]);
    return match[2] ? t('Source coverage is {status}. VM Manager is disabled. Stored VM definitions could not be checked.', {status})
      : t('Source coverage is {status}.', {status});
  }
  match = /^Coverage incomplete: ([\w-]+) \(([a-z]+)(, stale)?\)$/.exec(value);
  if (match && Object.hasOwn(coverageStatus, match[2])) {
    const source = match[1];
    const status = t(coverageStatus[match[2]]);
    const label = Object.hasOwn(collectorNames, source) ? t(collectorNames[source]) : source;
    return match[3] ? t('Coverage incomplete: {source} ({status}, stale)', {source: label, status})
      : t('Coverage incomplete: {source} ({status})', {source: label, status});
  }
  match = /^(Unraid .+) (could not be read|contained malformed or conflicting records|was read)\.$/.exec(value);
  if (match && Object.hasOwn(coverageSubject, match[1])) {
    const source = t(coverageSubject[match[1]]);
    if (match[2] === 'could not be read') return t('{source} could not be read.', {source});
    if (match[2] === 'was read') return t('{source} was read.', {source});
    return t('{source} contained malformed or conflicting records.', {source});
  }
  return backendMessages.has(value) ? t(value) : value;
}
