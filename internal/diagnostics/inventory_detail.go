package diagnostics

import (
	"strconv"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// InventoryDetail describes captured inventory using fixed categories. The
// whole-snapshot counts do not contain sparse cross-tabs, resource records,
// exact file counts, names, paths, or identifiers.
type InventoryDetail struct {
	Available      bool                  `json:"available"`
	Graph          GraphDetail           `json:"graph"`
	StoragePaths   StoragePathDetail     `json:"storage_paths"`
	StorageDevices StorageDeviceDetail   `json:"storage_devices"`
	Workloads      WorkloadDetail        `json:"workloads"`
	Shares         ShareDetail           `json:"shares"`
	NativeAPI      NativeInventoryDetail `json:"native_api"`
}

type diagnosticCounts map[string]int

func (c *diagnosticCounts) add(bucket string) {
	if *c == nil {
		*c = make(diagnosticCounts)
	}
	(*c)[bucket] = min((*c)[bucket]+1, 1_000_000)
}

type GraphDetail struct {
	Criticality           diagnosticCounts            `json:"criticality,omitempty"`
	IncomingDegree        diagnosticCounts            `json:"incoming_degree,omitempty"`
	OutgoingDegree        diagnosticCounts            `json:"outgoing_degree,omitempty"`
	RelationsByConfidence map[string]diagnosticCounts `json:"relations_by_confidence,omitempty"`
	EvidencePerLink       diagnosticCounts            `json:"evidence_per_link,omitempty"`
}

type StoragePathDetail struct {
	ShareBackingReasons diagnosticCounts `json:"share_backing_reasons,omitempty"`
	CandidateResults    diagnosticCounts `json:"candidate_results,omitempty"`
	PathSignals         diagnosticCounts `json:"path_signals,omitempty"`
	BackingEvidence     diagnosticCounts `json:"backing_evidence,omitempty"`
	FileChecks          diagnosticCounts `json:"file_checks,omitempty"`
	EntriesPerFileCheck diagnosticCounts `json:"entries_per_file_check,omitempty"`
	FilePlacements      *FilePlacements  `json:"file_placements,omitempty"`
}

type FilePlacements struct {
	UniqueOnPools   string `json:"unique_on_pools"`
	UniqueElsewhere string `json:"unique_elsewhere"`
	Multiple        string `json:"multiple"`
	Unverified      string `json:"unverified"`
}

type StorageDeviceDetail struct {
	PoolHealth         diagnosticCounts `json:"pool_health,omitempty"`
	PoolRedundancy     diagnosticCounts `json:"pool_redundancy,omitempty"`
	PoolMemberCounts   diagnosticCounts `json:"pool_member_counts,omitempty"`
	PoolCensus         diagnosticCounts `json:"pool_census,omitempty"`
	PoolMemberOutcomes diagnosticCounts `json:"pool_member_outcomes,omitempty"`
	OutcomeObservation diagnosticCounts `json:"outcome_observation,omitempty"`
	MountState         diagnosticCounts `json:"mount_state,omitempty"`
	ArrayAccess        diagnosticCounts `json:"array_access,omitempty"`
	SMARTStatus        diagnosticCounts `json:"smart_status,omitempty"`
	SMARTObservation   diagnosticCounts `json:"smart_observation,omitempty"`
}

type WorkloadDetail struct {
	DockerNetworkMode     diagnosticCounts `json:"docker_network_mode,omitempty"`
	DockerMountLinks      diagnosticCounts `json:"docker_mount_links,omitempty"`
	DockerMountResolution diagnosticCounts `json:"docker_mount_resolution,omitempty"`
	DockerPortEvidence    diagnosticCounts `json:"docker_port_evidence,omitempty"`
	DockerEngineState     diagnosticCounts `json:"docker_engine_state,omitempty"`
	DockerEngineFormat    diagnosticCounts `json:"docker_engine_format,omitempty"`
	TemplateDrift         diagnosticCounts `json:"template_drift,omitempty"`
	VMAutostart           diagnosticCounts `json:"vm_autostart,omitempty"`
	VMStorageLinks        diagnosticCounts `json:"vm_storage_links,omitempty"`
	VMDiskResolution      diagnosticCounts `json:"vm_disk_resolution,omitempty"`
	VMNetworkType         diagnosticCounts `json:"vm_network_type,omitempty"`
	NetworkEvidence       diagnosticCounts `json:"network_evidence,omitempty"`
}

type ShareDetail struct {
	Inventory     diagnosticCounts `json:"inventory,omitempty"`
	Exclusive     diagnosticCounts `json:"exclusive,omitempty"`
	Primary       diagnosticCounts `json:"primary,omitempty"`
	Secondary     diagnosticCounts `json:"secondary,omitempty"`
	Mover         diagnosticCounts `json:"mover,omitempty"`
	PlacementMode diagnosticCounts `json:"placement_mode,omitempty"`
}

type NativeInventoryDetail struct {
	Array  diagnosticCounts `json:"array,omitempty"`
	Disks  diagnosticCounts `json:"disks,omitempty"`
	Docker diagnosticCounts `json:"docker,omitempty"`
	VMs    diagnosticCounts `json:"vms,omitempty"`
}

func emptyInventoryDetail() InventoryDetail { return InventoryDetail{} }

func describeInventoryDetail(g model.Graph, now time.Time) InventoryDetail {
	detail := InventoryDetail{Available: true}
	inventory := make(map[string]model.Node, len(g.Nodes))
	incoming, outgoing := make(map[string]int), make(map[string]int)
	workloadStorage := make(map[string]int)
	poolCandidates := make(map[string]map[string]bool)
	type linkKey struct{ from, to, relation string }
	observedLinks := make(map[linkKey]bool)
	for _, node := range g.Nodes {
		inventory[node.ID] = node
	}
	for _, edge := range g.Edges {
		detail.Graph.trackRelationship(edge)
		key := linkKey{edge.From, edge.To, edge.Relation}
		observedLinks[key] = observedLinks[key] || edge.Confidence == "observed"
		if inventory[edge.From].Kind == "storage_path" && (edge.Relation == "hosted_on" || edge.Relation == "within_share") {
			detail.StoragePaths.trackBacking(edge)
			if edge.Relation == "hosted_on" && edge.Confidence == "inferred" && inventory[edge.To].Kind == "pool" {
				candidates := poolCandidates[edge.From]
				if candidates == nil {
					candidates = make(map[string]bool)
					poolCandidates[edge.From] = candidates
				}
				candidates[edge.To] = true
			}
		}
	}
	// A logical link contributes to degree and consumer counts once. Its
	// distinct confidence records remain in the evidence distribution.
	for link, observed := range observedLinks {
		incoming[link.to]++
		outgoing[link.from]++
		target := inventory[link.to]
		from, to := inventory[link.from].Kind, target.Kind
		switch {
		case (from == "container" && link.relation == "mounts" || from == "vm" && link.relation == "disk_on") && to == "storage_path":
			workloadStorage[link.from]++
			if observed {
				detail.Workloads.trackStorageObservation(from, target.Attributes["storage_resolution"])
			}
		case observed && to == "network" && (link.relation == "attached_to" || link.relation == "configured_for"):
			if link.relation == "attached_to" {
				detail.Workloads.NetworkEvidence.add("active_endpoint")
			} else {
				detail.Workloads.NetworkEvidence.add("configured_assignment")
			}
		case observed && from == "container" && to == "container" && link.relation == "shares_network_namespace":
			detail.Workloads.NetworkEvidence.add("shared_namespace")
		}
	}

	captureAt, _ := time.Parse(time.RFC3339, g.CollectedAt)
	captureState := observationState(captureAt, now, false)
	storage := diagnosticObservation(g.Coverage, "unraid-storage", now, captureState)
	paths := diagnosticObservation(g.Coverage, "storage-path-resolution", now, captureState)
	topology := storage.requireSameSourceTime(paths)
	var files fileTotals
	for _, node := range g.Nodes {
		detail.Graph.Criticality.add(group(node.Criticality, "low", "normal", "high"))
		detail.Graph.IncomingDegree.add(countRange(incoming[node.ID]))
		detail.Graph.OutgoingDegree.add(countRange(outgoing[node.ID]))
		switch node.Kind {
		case "storage_path":
			detail.StoragePaths.trackPath(node.Attributes)
			files.track(&detail.StoragePaths, node, poolCandidates[node.ID], paths)
		case "pool", "disk":
			detail.StorageDevices.trackDevice(node.Kind, node.Attributes, storage, topology, now, captureState)
		case "share":
			detail.Shares.trackShare(node.Attributes)
		case "container", "docker_template", "vm", "network", "service":
			detail.Workloads.trackWorkload(node.Kind, node.Attributes, workloadStorage[node.ID])
		}
		detail.NativeAPI.trackNative(node.Kind, node.Attributes)
	}
	if files.usable {
		detail.StoragePaths.FilePlacements = &FilePlacements{
			UniqueOnPools: countRange(files.pools), UniqueElsewhere: countRange(files.elsewhere),
			Multiple: countRange(files.multiple), Unverified: countRange(files.unverified),
		}
	}
	return detail
}

func (d *GraphDetail) trackRelationship(edge model.Edge) {
	confidence := category(edge.Confidence, "unknown", "observed", "inferred")
	if d.RelationsByConfidence == nil {
		d.RelationsByConfidence = make(map[string]diagnosticCounts)
	}
	relations := d.RelationsByConfidence[confidence]
	relations.add(group(edge.Relation, "mounts", "disk_on", "hosted_on", "within_share", "attached_to", "configured_for",
		"shares_network_namespace", "requires", "routes_to", "protected_by", "reads_from", "pool_member"))
	d.RelationsByConfidence[confidence] = relations
	d.EvidencePerLink.add(countRange(len(edge.Evidence)))
}

func countRange(count int) string {
	switch {
	case count < 0:
		return "unknown"
	case count == 0:
		return "none"
	case count == 1:
		return "one"
	case count <= 4:
		return "2_to_4"
	case count <= 16:
		return "5_to_16"
	case count <= 64:
		return "17_to_64"
	case count <= 256:
		return "65_to_256"
	case count <= 1024:
		return "257_to_1024"
	default:
		return "over_1024"
	}
}

func (d *StoragePathDetail) trackBacking(edge model.Edge) {
	for _, e := range edge.Evidence {
		switch e.Source {
		case "Unraid disks.ini and kernel mount table":
			d.BackingEvidence.add("direct_mount")
		case "Unraid exclusive share and kernel mount table":
			d.BackingEvidence.add("exclusive_alias")
		case "Unraid user share path":
			d.BackingEvidence.add("share_reference")
		case "Unraid share entry location and kernel mount table":
			d.BackingEvidence.add("share_entry_location")
		default:
			d.BackingEvidence.add("other")
		}
	}
}

func (d *StoragePathDetail) trackPath(attributes map[string]string) {
	if attributes["storage_resolution"] == "virtual_share" {
		reason := group(attributes[model.StorageShareBackingReasonAttribute],
			model.StorageAggregateShareView, model.StorageArrayOnlyShareView, model.StoragePathMissing,
			model.StorageUnsupportedEntryType, model.StorageLocationMissing, model.StorageLocationUnreadable,
			model.StorageMultipleLocations, model.StorageLocationCheckLimit, model.StorageLocationInvalid,
			model.StorageLocationUnknown, model.StorageBackingPathMissing, model.StorageBackingPathTypeMismatch,
			model.StorageExclusiveAliasUnverified, model.StorageSymlink, model.StoragePathMetadataUnavailable,
			model.StorageMountTableUnavailable, model.StorageMountNotFound, model.StorageMountScopeUncertain,
			model.StorageMountBackingMismatch, model.StorageVolumeUnverified)
		d.ShareBackingReasons.add(reason)
		reported, candidates := attributes["storage_backing_reported"], attributes["storage_backing_candidates"]
		d.CandidateResults.add(candidateResult(reported, candidates))
	}
	for _, signal := range []struct{ field, category string }{
		{"storage_existing_parent", "existing_parent"},
		{"storage_missing_suffix", "missing_suffix"},
		{"storage_resolved_path", "resolved_alias"},
		{"storage_mount_point", "covering_mount"},
	} {
		if attributes[signal.field] != "" {
			d.PathSignals.add(signal.category)
		}
	}
}

func candidateResult(reported, candidates string) string {
	if reported == "" && candidates == "" {
		return "unreported"
	}
	total, countErr := strconv.Atoi(reported)
	matched, matchErr := strconv.Atoi(candidates)
	switch {
	case countErr != nil || matchErr != nil || total < 1 || matched < 0 || matched > total:
		return "malformed"
	case matched == 0:
		return "matched_none"
	case matched == total:
		return "matched_all"
	default:
		return "matched_some"
	}
}

type observation struct {
	at    time.Time
	state string
}

// diagnosticObservation requires one unambiguous source record inside the
// same current window as the enclosing inventory.
func diagnosticObservation(coverage []model.Coverage, source string, now time.Time, captureState string) observation {
	var record *model.Coverage
	for i := range coverage {
		if coverage[i].Source != source {
			continue
		}
		if record != nil {
			return observation{state: "coverage_unknown"}
		}
		record = &coverage[i]
	}
	if record == nil || (record.Status != "complete" && record.Status != "partial") {
		return observation{state: "coverage_unknown"}
	}
	at, err := time.Parse(time.RFC3339, record.ObservedAt)
	if err != nil || at.IsZero() {
		return observation{state: "coverage_unknown"}
	}
	return observation{at, scopedObservationState(at, now, record.Stale, captureState)}
}

func observationState(at, now time.Time, stale bool) string {
	switch {
	case at.IsZero():
		return "malformed"
	case at.After(now):
		return "future"
	case stale || now.Sub(at) >= analysis.CaptureStaleAfter:
		return "stale"
	default:
		return "current"
	}
}

func scopedObservationState(at, now time.Time, stale bool, captureState string) string {
	if captureState != "current" {
		return captureState
	}
	return observationState(at, now, stale)
}

func (source observation) requireSameSourceTime(other observation) observation {
	if source.state != "current" {
		return source
	}
	if other.state != "current" {
		return observation{source.at, other.state}
	}
	if !other.at.Equal(source.at) {
		return observation{source.at, "different_observation"}
	}
	return source
}

func (source observation) recorded(raw string) string {
	if raw == "" {
		return "not_captured"
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil || at.IsZero() {
		return "malformed"
	}
	if source.state == "coverage_unknown" {
		return source.state
	}
	if !at.Equal(source.at) {
		return "different_observation"
	}
	return source.state
}

type fileTotals struct {
	usable                                 bool
	pools, elsewhere, multiple, unverified int
}

func (f *fileTotals) track(d *StoragePathDetail, node model.Node, candidates map[string]bool, source observation) {
	attrs := node.Attributes
	encoded := attrs[model.StorageFileVerificationAttribute]
	if attrs["storage_resolution"] != "virtual_share" {
		return
	}
	if encoded == "" {
		if len(candidates) > 0 {
			d.FileChecks.add("not_captured")
		} else {
			d.FileChecks.add("no_pool_candidate")
		}
		return
	}
	verification, ok := model.DecodeStorageFileVerification(encoded)
	if !ok || len(candidates) == 0 || !strings.HasPrefix(node.Name, "/mnt/user/") {
		d.FileChecks.add("malformed")
		return
	}
	state := source.recorded(verification.ObservedAt)
	if state != "current" {
		d.FileChecks.add(state)
		return
	}
	poolFiles := 0
	for _, sample := range verification.Pools {
		if !candidates[sample.PoolID] {
			d.FileChecks.add("malformed")
			return
		}
		poolFiles += sample.Files
	}
	if verification.Complete {
		d.FileChecks.add("complete")
	} else {
		d.FileChecks.add("incomplete")
	}
	entries := verification.Verified + verification.Unverified + verification.MultipleLocations
	d.EntriesPerFileCheck.add(countRange(entries))
	f.usable = true
	// Exact totals are neither emitted nor needed once they exceed the last band.
	f.pools = min(1025, f.pools+poolFiles)
	f.elsewhere = min(1025, f.elsewhere+verification.Verified-poolFiles)
	f.multiple = min(1025, f.multiple+verification.MultipleLocations)
	f.unverified = min(1025, f.unverified+verification.Unverified)
}

func (d *StorageDeviceDetail) trackDevice(kind string, attrs map[string]string, storage, topology observation, now time.Time, captureState string) {
	if kind == "pool" {
		d.PoolHealth.add(group(attrs["storage_health"], "healthy", "degraded", "unavailable", "warning", "standby"))
		d.PoolRedundancy.add(group(attrs["storage_redundancy"], "single", "mirror", "mixed", "raidz1", "raidz2", "raidz3",
			"raid0", "raid1", "raid1c3", "raid1c4", "raid10", "dup", "raid5", "raid6"))
		members, err := strconv.Atoi(attrs["storage_members"])
		if err != nil || members < 1 || members > 256 {
			members = -1
		}
		d.PoolMemberCounts.add(countRange(members))
		d.PoolCensus.add(storage.recorded(attrs[model.PoolMembershipObservedAtAttribute]))
	}
	if kind == "disk" && attrs["storage_device_class"] == "pool_member" {
		d.PoolMemberOutcomes.add(group(attrs["storage_member_outcome"], "available", "unavailable"))
		d.OutcomeObservation.add(topology.recorded(attrs["storage_topology_observed_at"]))
	} else {
		d.MountState.add(group(attrs["mount_state"], "mounted", "unmounted"))
	}
	if kind != "disk" {
		return
	}
	if attrs["storage_device_class"] != "pool_member" {
		d.ArrayAccess.add(group(attrs["storage_array_access"], "direct", "emulated"))
		d.OutcomeObservation.add(topology.recorded(attrs["storage_topology_observed_at"]))
	}
	d.SMARTStatus.add(group(attrs["storage_smart"], "passed", "warning", "attributes_only"))
	raw := attrs["storage_smart_observed_at"]
	if raw == "" {
		d.SMARTObservation.add("not_captured")
	} else if at, err := time.Parse(time.RFC3339, raw); err != nil {
		d.SMARTObservation.add("malformed")
	} else {
		d.SMARTObservation.add(scopedObservationState(at, now, false, captureState))
	}
}

func (d *WorkloadDetail) trackWorkload(kind string, attrs map[string]string, storageLinks int) {
	switch kind {
	case "container":
		mode := attrs["network_mode"]
		network := group(mode, "bridge", "default", "host", "none")
		if strings.HasPrefix(mode, "container:") {
			network = "container_namespace"
		}
		d.DockerNetworkMode.add(network)
		d.DockerMountLinks.add(countRange(storageLinks))
		configured, live := attrs["ports_configured"] != "", attrs["ports_live"] != ""
		switch {
		case configured && live:
			d.DockerPortEvidence.add("configured_and_live")
		case configured:
			d.DockerPortEvidence.add("configured_only")
		case live:
			d.DockerPortEvidence.add("live_only")
		default:
			d.DockerPortEvidence.add("not_recorded")
		}
	case "docker_template":
		if attrs["template_status"] == "different" {
			// Split only the expected, short comma-separated categories.
			raw := attrs["template_differences"]
			if len(raw) > 32 {
				d.TemplateDrift.add("other")
				return
			}
			seen := make(map[string]bool)
			for _, part := range strings.Split(raw, ",") {
				value := group(part, "network", "paths", "ports")
				if !seen[value] {
					seen[value] = true
					d.TemplateDrift.add(value)
				}
			}
		}
	case "vm":
		d.VMAutostart.add(group(attrs["autostart"], "enable", "disable"))
		d.VMStorageLinks.add(countRange(storageLinks))
	case "network":
		if attrs["manager"] == "libvirt" {
			d.VMNetworkType.add(group(attrs["network_type"], "bridge", "network"))
		}
	case "service":
		if attrs["docker_engine_state"] != "" || attrs["docker_engine_storage"] != "" {
			d.DockerEngineState.add(group(attrs["docker_engine_state"], "active", "configured", "disabled"))
			d.DockerEngineFormat.add(group(attrs["docker_engine_storage"], "directory", "image"))
		}
	}
}

func (d *WorkloadDetail) trackStorageObservation(kind, resolution string) {
	value := group(resolution, "verified", "virtual_share", "missing", "unresolved")
	if kind == "container" {
		d.DockerMountResolution.add(value)
	} else {
		d.VMDiskResolution.add(value)
	}
}

func (d *ShareDetail) trackShare(attrs map[string]string) {
	d.Inventory.add(group(attrs["inventory"], "listed", "reference_only"))
	d.Exclusive.add(group(attrs["exclusive"], "yes"))
	d.Primary.add(group(attrs["storage_primary_kind"], "pool", "array"))
	d.Secondary.add(group(attrs["storage_secondary_kind"], "pool", "array", "none"))
	d.Mover.add(group(attrs["storage_mover"], "primary_to_secondary", "secondary_to_primary", "none"))
	d.PlacementMode.add(group(attrs["useCache"], "yes", "no", "only", "prefer"))
}

func (d *NativeInventoryDetail) trackNative(kind string, attrs map[string]string) {
	switch kind {
	case "disk", "pool":
		if state := attrs["unraid_api_array_state"]; state != "" {
			d.Array.add(group(state, "started", "stopped", "new_array", "recon_disk", "disable_disk", "swap_dsbl",
				"invalid_expansion", "parity_not_biggest", "too_many_missing_disks", "new_disk_too_small", "no_data_disks"))
		}
		if status := attrs["unraid_api_disk_status"]; kind == "disk" && status != "" {
			d.Disks.add(group(status, "disk_ok", "disk_np", "disk_np_missing", "disk_invalid", "disk_wrong",
				"disk_dsbl", "disk_np_dsbl", "disk_dsbl_new", "disk_new"))
		}
	case "container":
		if state := attrs["unraid_api_docker_state"]; state != "" {
			d.Docker.add(group(state, "running", "paused", "exited"))
		}
	case "vm":
		if state := attrs["unraid_api_vm_state"]; state != "" {
			d.VMs.add(group(state, "nostate", "running", "idle", "paused", "shutdown", "shutoff", "crashed", "pmsuspended"))
		}
	}
}
