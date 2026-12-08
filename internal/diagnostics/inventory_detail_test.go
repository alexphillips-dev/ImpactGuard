package diagnostics

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestInventoryDetailKeepsOnlyWholeCaptureCategories(t *testing.T) {
	now := time.Date(2026, 12, 8, 16, 4, 0, 0, time.UTC)
	seenAt := now.Add(-2 * time.Minute).Format(time.RFC3339)
	older := now.Add(-time.Hour).Format(time.RFC3339)
	const sensitive = "fixture-private-resource"
	const poolID = "pool:" + sensitive
	const pathID = "path:" + sensitive
	const containerID = "container:" + sensitive
	fileProof := model.StorageFileVerification{
		ObservedAt: seenAt, Verified: 5, MultipleLocations: 2, Unverified: 1, Complete: true,
		Pools: []model.StoragePoolFileCount{{PoolID: poolID, Files: 3}},
	}.Encode()
	graph := model.Graph{
		SchemaVersion: "1.0", CollectedAt: seenAt, Origin: sensitive,
		Warnings: []string{sensitive},
		Coverage: []model.Coverage{
			{Source: "unraid-storage", ObservedAt: seenAt, Status: "complete"},
			{Source: "storage-path-resolution", ObservedAt: seenAt, Status: "partial", Detail: sensitive},
		},
		Nodes: []model.Node{
			{ID: pathID, Kind: "storage_path", Name: "/mnt/user/" + sensitive, Attributes: map[string]string{
				"storage_resolution": "virtual_share", model.StorageShareBackingReasonAttribute: model.StorageMultipleLocations,
				"storage_backing_reported": "3", "storage_backing_candidates": "1",
				"storage_existing_parent": "/mnt/user/" + sensitive, model.StorageFileVerificationAttribute: fileProof,
			}},
			{ID: poolID, Kind: "pool", Name: sensitive, Attributes: map[string]string{
				"storage_health": "healthy", "storage_redundancy": "mirror", "storage_members": "2",
				model.PoolMembershipObservedAtAttribute: seenAt, "mount_state": "mounted", "unraid_api_array_state": "started",
			}},
			{ID: "member:" + sensitive, Kind: "disk", Name: sensitive, Attributes: map[string]string{
				"storage_device_class": "pool_member", "storage_member_outcome": "available",
				"storage_smart": "warning", "storage_smart_observed_at": older, "storage_topology_observed_at": older,
			}},
			{ID: "disk:" + sensitive, Kind: "disk", Name: sensitive, Attributes: map[string]string{
				"storage_array_access": "emulated", "storage_topology_observed_at": seenAt, "unraid_api_disk_status": "disk_dsbl",
			}},
			{ID: containerID, Kind: "container", Name: sensitive, Criticality: "high", Attributes: map[string]string{
				"network_mode": "container:" + sensitive, "ports_configured": `{"9999/tcp":[{"ip":"192.0.2.5"}]}`,
				"image": "registry.example/" + sensitive, "unraid_api_docker_state": "running",
			}},
			{ID: "template:" + sensitive, Kind: "docker_template", Name: sensitive, Attributes: map[string]string{
				"template_status": "different", "template_differences": "ports,ports,paths",
			}},
			{ID: "share:" + sensitive, Kind: "share", Name: sensitive, Attributes: map[string]string{
				"inventory": "reference_only", "exclusive": "yes", "storage_primary": sensitive,
				"storage_primary_kind": "pool", "storage_secondary_kind": "array", "storage_mover": "secondary_to_primary",
			}},
			{ID: "vm:" + sensitive, Kind: "vm", Name: sensitive, Attributes: map[string]string{
				"autostart": "disable", "unraid_api_vm_state": "running",
			}},
			{ID: "network:" + sensitive, Kind: "network", Name: sensitive, Attributes: map[string]string{
				"manager": "libvirt", "network_type": "bridge",
			}},
		},
		Edges: []model.Edge{
			{From: containerID, To: pathID, Relation: "mounts", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "docker inspect", Detail: sensitive, ObservedAt: seenAt}}},
			{From: containerID, To: pathID, Relation: "mounts", Confidence: "inferred",
				Evidence: []model.Evidence{{Source: sensitive, Detail: sensitive, ObservedAt: seenAt}}},
			{From: pathID, To: poolID, Relation: "hosted_on", Confidence: "inferred",
				Evidence: []model.Evidence{{Source: "Unraid share entry location and kernel mount table", Detail: sensitive, ObservedAt: seenAt}}},
			{From: "vm:" + sensitive, To: "network:" + sensitive, Relation: "configured_for", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "libvirt domain XML", Detail: sensitive, ObservedAt: seenAt}}},
		},
	}
	if err := graph.Validate(); err != nil {
		t.Fatal(err)
	}
	detail := describeInventoryDetail(graph, now)
	if !detail.Available || detail.Graph.Criticality["high"] != 1 ||
		detail.Graph.IncomingDegree["one"] != 3 || detail.Graph.OutgoingDegree["one"] != 3 ||
		detail.Graph.RelationsByConfidence["observed"]["mounts"] != 1 ||
		detail.Graph.RelationsByConfidence["inferred"]["mounts"] != 1 ||
		detail.Graph.RelationsByConfidence["inferred"]["hosted_on"] != 1 {
		t.Fatalf("bad aggregate graph detail: %#v", detail.Graph)
	}
	paths := detail.StoragePaths
	if paths.ShareBackingReasons["multiple_locations"] != 1 || paths.CandidateResults["matched_some"] != 1 ||
		paths.BackingEvidence["share_entry_location"] != 1 || paths.PathSignals["existing_parent"] != 1 ||
		paths.FileChecks["complete"] != 1 || paths.EntriesPerFileCheck["5_to_16"] != 1 {
		t.Fatalf("bad aggregate path detail: %#v", paths)
	}
	if want := (FilePlacements{"2_to_4", "2_to_4", "2_to_4", "one"}); paths.FilePlacements == nil || *paths.FilePlacements != want {
		t.Fatalf("expected bucketed file counts, got %#v", paths.FilePlacements)
	}
	devices := detail.StorageDevices
	if devices.PoolCensus["current"] != 1 || devices.PoolHealth["healthy"] != 1 ||
		devices.PoolRedundancy["mirror"] != 1 || devices.PoolMemberCounts["2_to_4"] != 1 || devices.PoolMemberOutcomes["available"] != 1 ||
		devices.OutcomeObservation["different_observation"] != 1 || devices.SMARTObservation["stale"] != 1 ||
		devices.SMARTStatus["warning"] != 1 || devices.ArrayAccess["emulated"] != 1 {
		t.Fatalf("bad aggregate device detail: %#v", devices)
	}
	workloads := detail.Workloads
	if workloads.DockerMountLinks["one"] != 1 || workloads.DockerMountResolution["virtual_share"] != 1 || workloads.DockerNetworkMode["container_namespace"] != 1 ||
		workloads.DockerPortEvidence["configured_only"] != 1 || workloads.TemplateDrift["ports"] != 1 ||
		workloads.VMAutostart["disable"] != 1 || workloads.VMNetworkType["bridge"] != 1 ||
		workloads.NetworkEvidence["configured_assignment"] != 1 || detail.Shares.Inventory["reference_only"] != 1 ||
		detail.Shares.Mover["secondary_to_primary"] != 1 || detail.NativeAPI.Array["started"] != 1 ||
		detail.NativeAPI.Disks["disk_dsbl"] != 1 || detail.NativeAPI.Docker["running"] != 1 || detail.NativeAPI.VMs["running"] != 1 {
		t.Fatalf("bad aggregate workload/share/API detail: %#v", detail)
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{sensitive, seenAt, older, "192.0.2.5", "9999", "registry.example", "/mnt/user/", "pool_id", "observed_at"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("anonymous inventory includes fixture data %q", private)
		}
	}
}

func TestInventoryFilePlacementRequiresUsableCoverageAndProof(t *testing.T) {
	now := time.Date(2026, 12, 8, 16, 4, 0, 0, time.UTC)
	at := now.Add(-time.Minute).Format(time.RFC3339)
	sample := model.StorageFileVerification{
		ObservedAt: at, Verified: 16, Complete: false, Pools: []model.StoragePoolFileCount{{PoolID: "pool", Files: 16}},
	}
	for _, tt := range []struct {
		name, captureAt, coverageAt, proofAt, pool, raw, outcome, path string
		duplicate, retained, backing, observedOnly                     bool
	}{
		{name: "valid incomplete", coverageAt: at, proofAt: at, pool: "pool", outcome: "incomplete", backing: true},
		{name: "missing record on an eligible path", coverageAt: at, outcome: "not_captured", backing: true},
		{name: "no pool candidate", coverageAt: at, outcome: "no_pool_candidate"},
		{name: "stale evidence", coverageAt: at, proofAt: at, pool: "pool", outcome: "stale", retained: true, backing: true},
		{name: "stale enclosing capture", captureAt: now.Add(-15 * time.Minute).Format(time.RFC3339), coverageAt: at, proofAt: at, pool: "pool", outcome: "stale", backing: true},
		{name: "future enclosing capture", captureAt: now.Add(time.Hour).Format(time.RFC3339), coverageAt: at, proofAt: at, pool: "pool", outcome: "future", backing: true},
		{name: "malformed enclosing capture", captureAt: "invalid", coverageAt: at, proofAt: at, pool: "pool", outcome: "malformed", backing: true},
		{name: "different evidence time", coverageAt: at, proofAt: now.Add(-time.Hour).Format(time.RFC3339), pool: "pool", outcome: "different_observation", backing: true},
		{name: "future observation", coverageAt: now.Add(time.Hour).Format(time.RFC3339), proofAt: now.Add(time.Hour).Format(time.RFC3339), pool: "pool", outcome: "future", backing: true},
		{name: "unknown source coverage", proofAt: at, pool: "pool", outcome: "coverage_unknown", backing: true},
		{name: "duplicate source coverage", coverageAt: at, proofAt: at, pool: "pool", outcome: "coverage_unknown", duplicate: true, backing: true},
		{name: "foreign pool ID", coverageAt: at, proofAt: at, pool: "missing", outcome: "malformed", backing: true},
		{name: "existing pool without path candidate", coverageAt: at, proofAt: at, pool: "other_pool", outcome: "malformed", backing: true},
		{name: "observed-only relationship does not qualify", coverageAt: at, proofAt: at, pool: "other_pool", outcome: "malformed", backing: true, observedOnly: true},
		{name: "array-only view does not qualify", coverageAt: at, proofAt: at, pool: "pool", outcome: "malformed", backing: true, path: "/mnt/user0/example/file"},
		{name: "noncanonical share path", coverageAt: at, proofAt: at, pool: "pool", outcome: "malformed", backing: true, path: "/mnt/user/../fixture/file"},
		{name: "unexpected proof", coverageAt: at, proofAt: at, pool: "pool", outcome: "malformed"},
		{name: "rejected payload", coverageAt: at, raw: `{"secret":"fixture-invalid"}`, outcome: "malformed", backing: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			proof := tt.raw
			if tt.proofAt != "" {
				check := sample
				check.ObservedAt = tt.proofAt
				check.Pools = []model.StoragePoolFileCount{{PoolID: tt.pool, Files: 16}}
				proof = check.Encode()
			}
			captureAt, path := tt.captureAt, tt.path
			if captureAt == "" {
				captureAt = at
			}
			if path == "" {
				path = "/mnt/user/example/file"
			}
			graph := model.Graph{CollectedAt: captureAt, Nodes: []model.Node{
				{ID: "path", Kind: "storage_path", Name: path, Attributes: map[string]string{
					"storage_resolution": "virtual_share", model.StorageFileVerificationAttribute: proof,
				}},
				{ID: "pool", Kind: "pool"},
				{ID: "other_pool", Kind: "pool"},
			}, Coverage: []model.Coverage{
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: tt.coverageAt, Stale: tt.retained},
			}}
			if tt.duplicate {
				graph.Coverage = append(graph.Coverage, graph.Coverage[0])
			}
			if tt.backing {
				graph.Edges = []model.Edge{{From: "path", To: "pool", Relation: "hosted_on", Confidence: "inferred"}}
			}
			if tt.observedOnly {
				graph.Edges = append(graph.Edges, model.Edge{From: "path", To: "other_pool", Relation: "hosted_on", Confidence: "observed"})
			}
			actual := describeInventoryDetail(graph, now).StoragePaths
			if !reflect.DeepEqual(actual.FileChecks, diagnosticCounts{tt.outcome: 1}) {
				t.Fatalf("unexpected check classification: %#v", actual.FileChecks)
			}
			if tt.outcome != "incomplete" && (actual.FilePlacements != nil || len(actual.EntriesPerFileCheck) > 0) {
				t.Fatalf("unusable proof contributed file counts: %#v", actual)
			}
		})
	}
}

func TestInventoryTopologyAndSMARTRequireCurrentCapture(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 15, 0, 0, time.UTC)
	observed := now.Add(-2 * time.Minute).Format(time.RFC3339)
	for _, tt := range []struct {
		name, capture, pathAt                 string
		censusState, outcomeState, smartState string
	}{
		{"current", now.Add(-3 * time.Minute).Format(time.RFC3339), observed, "current", "current", "current"},
		{"aged capture", now.Add(-16 * time.Minute).Format(time.RFC3339), observed, "stale", "stale", "stale"},
		{"future capture", now.Add(time.Hour).Format(time.RFC3339), observed, "future", "future", "future"},
		{"different mount proof", observed, now.Add(-time.Minute).Format(time.RFC3339), "current", "different_observation", "current"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graph := model.Graph{CollectedAt: tt.capture, Nodes: []model.Node{
				{ID: "pool", Kind: "pool", Attributes: map[string]string{
					"storage_health": "healthy", "storage_members": "1", model.PoolMembershipObservedAtAttribute: observed,
				}},
				{ID: "disk", Kind: "disk", Attributes: map[string]string{
					"storage_array_access": "emulated", "storage_topology_observed_at": observed,
					"storage_smart": "passed", "storage_smart_observed_at": observed,
				}},
			}, Coverage: []model.Coverage{
				{Source: "unraid-storage", Status: "complete", ObservedAt: observed},
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: tt.pathAt},
			}}
			devices := describeInventoryDetail(graph, now).StorageDevices
			if !reflect.DeepEqual(devices.PoolCensus, diagnosticCounts{tt.censusState: 1}) ||
				!reflect.DeepEqual(devices.OutcomeObservation, diagnosticCounts{tt.outcomeState: 1}) ||
				!reflect.DeepEqual(devices.SMARTObservation, diagnosticCounts{tt.smartState: 1}) {
				t.Fatalf("incorrect device freshness groups: %#v", devices)
			}
		})
	}
}
