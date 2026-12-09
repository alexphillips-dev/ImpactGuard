package analysis

import (
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const plannerTopologyObserved = "2026-12-09T14:00:00Z"

func plannerTopologyGraph(groups ...model.PoolFaultGroup) model.Graph {
	g := model.Graph{
		SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: plannerTopologyObserved,
		Nodes: []model.Node{{ID: "cache", Kind: "pool", Name: "cache", Attributes: map[string]string{
			"storage_health": "healthy", model.PoolMembershipObservedAtAttribute: plannerTopologyObserved,
			model.StoragePoolFaultModelAttribute: model.PoolFaultModel{
				Version: model.PoolFaultModelVersion, ObservedAt: plannerTopologyObserved, Groups: groups,
			}.Encode(),
		}}},
		Coverage: []model.Coverage{
			{Source: "unraid-storage", Status: "complete", ObservedAt: plannerTopologyObserved},
			{Source: "storage-path-resolution", Status: "partial", ObservedAt: plannerTopologyObserved},
		},
	}
	for _, group := range groups {
		for _, id := range group.Members {
			g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: "disk", Name: id, Attributes: map[string]string{
				"storage_device_class": "pool_member", "storage_health": "healthy", "storage_member_outcome": "available",
				"storage_topology_observed_at": plannerTopologyObserved,
			}})
			g.Edges = append(g.Edges, model.Edge{From: "cache", To: id, Relation: "pool_member", Confidence: "observed",
				Evidence: []model.Evidence{{Source: model.NativePoolTopologyEvidenceSource, Detail: "Matched slot.", ObservedAt: plannerTopologyObserved}},
			})
		}
	}
	return g
}

func TestPlannerPoolSeparatesVdevFailuresAndCapturesBtrfsLimits(t *testing.T) {
	mirrors := []model.PoolFaultGroup{
		{Members: []string{"slot-a", "slot-b"}, ToleratedLosses: 1, Exact: true},
		{Members: []string{"slot-c", "slot-d"}, ToleratedLosses: 1, Exact: true},
	}
	parity := []model.PoolFaultGroup{{Members: []string{"slot-a", "slot-b", "slot-c", "slot-d"}, ToleratedLosses: 2, Exact: true}}
	btrfs := []model.PoolFaultGroup{{Members: []string{"slot-a", "slot-b", "slot-c", "slot-d"}, ToleratedLosses: 1}}
	for _, test := range []struct {
		name     string
		groups   []model.PoolFaultGroup
		failures []string
		want     string
	}{
		{"one member rebuilding", mirrors, []string{"slot-a"}, "pool_expected_available"},
		{"second loss in same mirror", mirrors, []string{"slot-a", "slot-b"}, "pool_expected_unavailable"},
		{"second loss in separate mirror", mirrors, []string{"slot-a", "slot-c"}, "pool_expected_available"},
		{"RAIDZ2 two missing", parity, []string{"slot-a", "slot-b"}, "pool_expected_available"},
		{"RAIDZ2 parity exhausted", parity, []string{"slot-a", "slot-b", "slot-c"}, "pool_expected_unavailable"},
		{"Btrfs chunk locations unknown", btrfs, []string{"slot-a", "slot-b"}, "pool_outcome_unknown"},
		{"Btrfs all members unavailable", btrfs, []string{"slot-a", "slot-b", "slot-c", "slot-d"}, "pool_expected_unavailable"},
		{"a completed rebuild gives the mirror its redundancy back", mirrors, []string{"slot-b"}, "pool_expected_available"},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := plannerTopologyGraph(test.groups...)
			unavailable := make(map[string]bool)
			for _, id := range test.failures {
				unavailable[id] = true
			}
			state, pool := assessPlannerPool(g, time.Time{}, true, test.failures[len(test.failures)-1], unavailable)
			if pool != "cache" || state != test.want {
				t.Fatalf("pool forecast = %q, %q, want %q", state, pool, test.want)
			}
		})
	}
}

func TestPlannerPoolRejectsStaleAmbiguousAndIncompleteObservations(t *testing.T) {
	for _, test := range []struct {
		name        string
		mutation    func(*model.Graph)
		allow       bool
		unavailable map[string]bool
		want        string
	}{
		{"existing snapshot with only single-member evidence", func(g *model.Graph) {
			delete(g.Nodes[0].Attributes, model.StoragePoolFaultModelAttribute)
		}, true, map[string]bool{"slot-a": true}, "pool_expected_available"},
		{"legacy forecast unaffected by loss outside this pool", func(g *model.Graph) {
			delete(g.Nodes[0].Attributes, model.StoragePoolFaultModelAttribute)
			g.Nodes = append(g.Nodes, model.Node{ID: "array-slot", Kind: "disk", Name: "array-slot"})
		}, true, map[string]bool{"slot-a": true, "array-slot": true}, "pool_expected_available"},
		{"legacy evidence cannot forecast combined loss", func(g *model.Graph) {
			delete(g.Nodes[0].Attributes, model.StoragePoolFaultModelAttribute)
		}, true, map[string]bool{"slot-a": true, "slot-b": true}, "pool_outcome_unknown"},
		{"new model not yet collected", func(g *model.Graph) {
			g.Nodes[0].Attributes[model.StoragePoolFaultModelAttribute] = "{}"
		}, true, map[string]bool{"slot-a": true}, "pool_outcome_unknown"},
		{"coverage stale", func(g *model.Graph) { g.Coverage[1].Stale = true }, true, map[string]bool{"slot-a": true}, "pool_outcome_unknown"},
		{"pending mount generation", func(*model.Graph) {}, false, map[string]bool{"slot-a": true}, "pool_outcome_unknown"},
		{"ambiguous member", func(g *model.Graph) { g.Edges = append(g.Edges, g.Edges[0]) }, true, map[string]bool{"slot-a": true}, "pool_outcome_unknown"},
		{"capture omitted a member", func(g *model.Graph) { g.Edges = g.Edges[:1] }, true, map[string]bool{"slot-a": true}, "pool_outcome_unknown"},
		{"stale member evidence", func(g *model.Graph) {
			g.Edges[1].Evidence[0].ObservedAt = "2026-12-09T13:59:00Z"
		}, true, map[string]bool{"slot-a": true}, "pool_outcome_unknown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := plannerTopologyGraph(model.PoolFaultGroup{Members: []string{"slot-a", "slot-b"}, ToleratedLosses: 1, Exact: true})
			test.mutation(&g)
			state, _ := assessPlannerPool(g, time.Time{}, test.allow, "slot-a", test.unavailable)
			if state != test.want {
				t.Fatalf("pool forecast = %q, want %q", state, test.want)
			}
		})
	}
}

func TestPlannerRebuildTimelineUsesCombinedLossesForConsumerImpact(t *testing.T) {
	g := plannerTopologyGraph(
		model.PoolFaultGroup{Members: []string{"slot-a", "slot-b"}, ToleratedLosses: 1, Exact: true},
		model.PoolFaultGroup{Members: []string{"slot-c", "slot-d"}, ToleratedLosses: 1, Exact: true},
	)
	g.Nodes = append(g.Nodes,
		model.Node{ID: "mount", Kind: "storage_path", Name: "/mnt/cache/config", Attributes: map[string]string{"storage_resolution": "verified"}},
		model.Node{ID: "workload", Kind: "container", Name: "fixture workload"},
	)
	g.Edges = append(g.Edges,
		model.Edge{From: "mount", To: "cache", Relation: "hosted_on", Confidence: "observed"},
		model.Edge{From: "workload", To: "mount", Relation: "mounts", Confidence: "observed"},
	)
	for _, test := range []struct {
		name, second, forecast, workload string
	}{
		{"same vdev", "slot-b", "pool_expected_unavailable", "affected"},
		{"separate vdev", "slot-c", "pool_expected_available", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			steps := []PlannerStep{{Node: "slot-a", Action: "replace_disk"}, {Node: test.second, Action: "fail_disk"}}
			preview, timeline, err := SimulateTimeline(g, steps, 1, time.Time{}, true)
			if err != nil {
				t.Fatal(err)
			}
			if timeline[0].StorageAssessment != "pool_expected_available" || timeline[1].StorageAssessment != test.forecast ||
				plannerComponentState(preview.Components, "workload") != test.workload {
				t.Fatalf("wrong cumulative rebuild result: %+v", timeline)
			}
		})
	}
}

func TestPlannerMultipleOfflinePoolsKeepOnlyVerifiedUnaffectedFiles(t *testing.T) {
	g := plannerTopologyGraph()
	g.Nodes = append(g.Nodes, model.Node{ID: "other", Kind: "pool", Name: "other"})
	for _, path := range []struct {
		id, name string
		proof    model.StorageFileVerification
	}{
		{"alternate", "/mnt/user/fixture/alternate", model.StorageFileVerification{
			ObservedAt: plannerTopologyObserved, Complete: true, Verified: 2,
			Pools: []model.StoragePoolFileCount{{PoolID: "other", Files: 2}},
		}},
		{"mixed", "/mnt/user/fixture/mixed", model.StorageFileVerification{
			ObservedAt: plannerTopologyObserved, Complete: true, Verified: 5,
			Pools: []model.StoragePoolFileCount{{PoolID: "cache", Files: 2}, {PoolID: "other", Files: 3}},
		}},
		{"incomplete", "/mnt/user/fixture/incomplete", model.StorageFileVerification{
			ObservedAt: plannerTopologyObserved, Verified: 1, Unverified: 1,
			Pools: []model.StoragePoolFileCount{{PoolID: "other", Files: 1}},
		}},
	} {
		g.Nodes = append(g.Nodes, model.Node{Kind: "storage_path", ID: path.id, Name: path.name, Attributes: map[string]string{
			"storage_resolution": "virtual_share", model.StorageFileVerificationAttribute: path.proof.Encode(),
		}})
		for _, pool := range []string{"cache", "other"} {
			g.Edges = append(g.Edges, model.Edge{From: path.id, To: pool, Relation: "hosted_on", Confidence: "inferred"})
		}
	}
	steps := []PlannerStep{{Node: "cache", Action: "offline_pool"}, {Node: "other", Action: "offline_pool"}}
	preview, timeline, err := SimulateTimeline(g, steps, 1, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if plannerComponentState(timeline[0].KeepsAccess, "alternate") != "keeps_access" ||
		plannerComponentState(timeline[0].KeepsAccess, "incomplete") != "" || len(timeline[1].KeepsAccess) != 0 ||
		plannerComponentState(preview.Components, "alternate") != "partial" ||
		plannerComponentState(preview.Components, "mixed") != "partial" {
		t.Fatalf("wrong two-pool impact: %+v", timeline)
	}
	for _, proof := range preview.StorageVerification {
		if proof.PathID == "mixed" {
			if proof.FilesOnPool != 5 || proof.FilesElsewhere != 0 {
				t.Fatalf("two lost pools did not count each lost file once: %+v", proof)
			}
			return
		}
	}
	t.Fatal("missing cumulative file proof")
}

func plannerComponentState(components []SimulationComponent, id string) string {
	for _, component := range components {
		if component.ID == id {
			return component.State
		}
	}
	return ""
}
