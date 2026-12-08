package analysis

import (
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestSimulateStorageMemberOutcomes(t *testing.T) {
	const observed = "2026-12-08T16:25:30.123Z"
	tests := []struct {
		name, action, health, outcome, expected, poolState string
		stale, omit, duplicate                             bool
	}{
		{"healthy redundancy", "fail_disk", "healthy", "available", "pool_expected_available", "", false, false, false},
		{"data vdev lost", "fail_disk", "healthy", "unavailable", "pool_expected_unavailable", "affected", false, false, false},
		{"degraded pool", "fail_disk", "degraded", "", "pool_outcome_unknown", "uncertain", false, false, false},
		{"stale capture", "fail_disk", "healthy", "available", "pool_outcome_unknown", "uncertain", true, false, false},
		{"storage changing after capture", "fail_disk", "healthy", "available", "pool_outcome_unknown", "uncertain", false, true, false},
		{"ambiguous memberships", "fail_disk", "healthy", "available", "pool_outcome_unknown", "uncertain", false, false, true},
		{"logical removal can rebalance", "remove_disk", "healthy", "available", "pool_outcome_unknown", "uncertain", false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			graph := model.Graph{
				Origin: "unraid-host", CollectedAt: "2026-12-08T16:26:00Z",
				Nodes: []model.Node{
					{ID: "pool", Name: "cache_test", Kind: "pool", Attributes: map[string]string{"storage_health": tc.health}},
					{ID: "member", Name: "cache_test2", Kind: "disk", Attributes: map[string]string{
						"storage_device_class": "pool_member", "storage_member_outcome": tc.outcome, "storage_topology_observed_at": observed,
					}},
					{ID: "path", Name: "/mnt/cache_test/config", Kind: "storage_path"},
					{ID: "app", Name: "test", Kind: "container"},
					{ID: "share-path", Name: "/mnt/user/example/config", Kind: "storage_path", Attributes: map[string]string{
						"storage_resolution": "virtual_share",
						model.StorageFileVerificationAttribute: model.StorageFileVerification{
							ObservedAt: observed, Verified: 3, Unverified: 1,
							Pools: []model.StoragePoolFileCount{{PoolID: "pool", Files: 2}},
						}.Encode(),
					}},
					{ID: "share-app", Name: "share app", Kind: "container"},
					{ID: "client", Name: "app client", Kind: "service"},
				},
				Edges: []model.Edge{
					{From: "pool", To: "member", Relation: "pool_member", Confidence: "observed", Evidence: []model.Evidence{{
						Source: "Native filesystem topology", Detail: "Native filesystem membership matched the Unraid pool slot.", ObservedAt: observed,
					}}},
					{From: "path", To: "pool", Relation: "hosted_on", Confidence: "observed"},
					{From: "app", To: "path", Relation: "mounts", Confidence: "observed"},
					{From: "share-path", To: "pool", Relation: "hosted_on", Confidence: "inferred"},
					{From: "share-app", To: "share-path", Relation: "mounts", Confidence: "observed"},
					{From: "client", To: "share-app", Relation: "requires", Confidence: "observed"},
				},
				Coverage: []model.Coverage{
					{Source: "unraid-storage", Status: "complete", ObservedAt: observed},
					{Source: "storage-path-resolution", Status: "complete", ObservedAt: observed, Stale: tc.stale},
				},
			}
			if tc.duplicate {
				graph.Nodes = append(graph.Nodes, model.Node{ID: "other", Name: "other", Kind: "pool"})
				graph.Edges = append(graph.Edges, model.Edge{From: "other", To: "member", Relation: "pool_member", Confidence: "observed"})
			}
			result, err := SimulateWithStorageVerification(graph, "member", tc.action, !tc.omit)
			if err != nil || result.StorageAssessment != tc.expected || result.StorageOutcomeUnknown != (tc.expected == "pool_outcome_unknown") {
				t.Fatalf("wrong simulation assessment: %+v, %v", result, err)
			}
			states := map[string]string{}
			for _, affected := range result.Components {
				states[affected.ID] = affected.State
			}
			if states["pool"] != tc.poolState || graph.Edges[0].Relation != "pool_member" {
				t.Fatalf("wrong pool overlay or altered captured graph: %+v", result.Components)
			}
			if tc.expected == "pool_expected_unavailable" {
				statesOK := states["app"] == "affected" && states["share-path"] == "partial" && states["share-app"] == "partial" && states["client"] == "uncertain"
				if !statesOK || len(result.StorageVerification) != 1 || result.StorageVerification[0].FilesOnPool != 2 {
					t.Fatalf("pool loss did not distinguish direct backing, verified share files, and downstream uncertainty: %+v", result)
				}
			} else if len(result.StorageVerification) != 0 || states["share-app"] == "partial" {
				t.Fatalf("file proof was applied without a demonstrated pool loss: %+v", result)
			}
			if tc.expected == "pool_expected_available" && (len(result.Components) != 0 || result.Report.ObservedCount != 0) {
				t.Fatal("dependent path was simulated as lost despite verified redundancy")
			}
		})
	}
}

func TestSimulateMountedArrayEmulationIsCurrentEvidence(t *testing.T) {
	const observed = "2026-12-08T16:25:30.123Z"
	g := model.Graph{
		CollectedAt: "2026-12-08T16:26:00Z",
		Nodes: []model.Node{
			{ID: "slot", Kind: "disk", Name: "disk1", Attributes: map[string]string{
				"storage_array_access": "emulated", "mount_state": "mounted", "storage_topology_observed_at": observed,
			}},
			{ID: "path", Name: "/mnt/disk1/data", Kind: "storage_path"},
		},
		Edges: []model.Edge{{From: "path", To: "slot", Relation: "hosted_on", Confidence: "observed"}},
		Coverage: []model.Coverage{
			{Source: "unraid-storage", Status: "complete", ObservedAt: observed},
			{Source: "storage-path-resolution", Status: "complete", ObservedAt: observed},
		},
	}
	result, err := Simulate(g, "slot", "fail_disk")
	if err != nil || result.StorageAssessment != "array_slot_emulated" || !result.StorageOutcomeUnknown ||
		len(result.Components) != 1 || result.Components[0].State != "uncertain" {
		t.Fatalf("mounted emulation was not kept separate from a future failure prediction: %+v, %v", result, err)
	}
	g.CollectedAt = "2026-12-08T16:50:00Z"
	result, err = Simulate(g, "slot", "fail_disk")
	if err != nil || result.StorageAssessment != "" {
		t.Fatalf("expired emulation evidence was used: %+v, %v", result, err)
	}
}
