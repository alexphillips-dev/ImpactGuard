package analysis

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestPlannerTimelineRestartOrderAndGraphIsolation(t *testing.T) {
	g := fixture()
	steps := []PlannerStep{{"db", "stop_container"}, {"pool", "offline_pool"}, {"db", "start_container"},
		{"pool", "restore_pool"}, {"db", "start_container"}, {"db", "remove_container"}, {"db", "start_container"}}
	before, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	result, timeline, err := SimulateTimeline(g, steps, 2, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	wantStatuses := []string{"applied", "applied", "blocked", "applied", "applied", "applied", "blocked"}
	for index, status := range wantStatuses {
		if timeline[index].Status != status {
			t.Fatalf("step %d status = %+v, wanted %s", index, timeline[index], status)
		}
	}
	if timeline[2].Blockers[0] != (PlannerBlocker{"pool", "prerequisite_unavailable"}) ||
		timeline[6].Blockers[0] != (PlannerBlocker{"db", "target_removed"}) || len(timeline[4].Components) != 0 {
		t.Fatalf("incorrect restart/restore sequence: %+v", timeline)
	}
	if result.Action != "start_container" || result.Report.Selected.ID != "db" ||
		!slices.Equal(result.Components, timeline[2].Components) || !slices.Contains(result.Components, SimulationComponent{"pool", "unavailable"}) {
		t.Fatalf("incorrect selected overlay: %+v", result)
	}
	if index := slices.IndexFunc(result.Explanations, func(explanation SimulationExplanation) bool { return explanation.ID == "web" }); index < 0 ||
		!slices.Equal(result.Explanations[index].Path, []string{"web", "db"}) || len(result.Explanations[index].Hops) != 1 {
		t.Fatalf("cumulative overlay lost the earlier action's exact path: %+v", result.Explanations)
	}
	after, err := json.Marshal(g)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("timeline changed pinned data: %v", err)
	}
}

func TestPlannerTimelineReplacementAndSecondDiskLoss(t *testing.T) {
	g := plannerTopologyGraph(model.PoolFaultGroup{Members: []string{"slot-a", "slot-b"}, ToleratedLosses: 1, Exact: true})
	g.Nodes = append(g.Nodes, model.Node{ID: "path", Kind: "storage_path", Name: "/mnt/cache/appdata"})
	g.Edges = append(g.Edges, model.Edge{From: "path", To: "cache", Relation: "hosted_on", Confidence: "observed"})
	replace := PlannerStep{"slot-a", "replace_disk"}
	finish := PlannerStep{"slot-a", "finish_rebuild"}
	secondFailure := PlannerStep{"slot-b", "fail_disk"}
	result, timeline, err := SimulateTimeline(g, []PlannerStep{replace, secondFailure, finish}, 1, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if timeline[0].StorageAssessment != "pool_expected_available" || timeline[0].RebuildPhase != "rebuild_in_progress" ||
		timeline[1].StorageAssessment != "pool_expected_unavailable" || timeline[2].Status != "blocked" ||
		!slices.Contains(result.Components, SimulationComponent{"path", "affected"}) ||
		!slices.Contains(timeline[2].Components, SimulationComponent{"slot-a", "unavailable"}) {
		t.Fatalf("failed disk during rebuild yielded incorrect result: %+v", timeline)
	}
	_, timeline, err = SimulateTimeline(g, []PlannerStep{replace, finish, secondFailure}, 2, time.Time{}, true)
	if err != nil || timeline[1].Status != "applied" || timeline[1].RebuildPhase != "rebuild_complete" ||
		len(timeline[1].Components) != 0 || timeline[2].StorageAssessment != "pool_expected_available" ||
		!slices.Equal(timeline[2].Components, []SimulationComponent{{"slot-b", "unavailable"}}) {
		t.Fatalf("completed rebuild did not restore modeled redundancy: %+v, %v", timeline, err)
	}
	_, timeline, err = SimulateTimeline(g, []PlannerStep{replace, finish}, 1, time.Time{}, false)
	if err != nil || timeline[1].Status != "conditional" || timeline[1].Blockers[0].Reason != "rebuild_survivability_unverified" ||
		timeline[1].StorageAssessment != "pool_outcome_unknown" || timeline[0].RebuildPhase != "replacement_pending" {
		t.Fatalf("uncurrent evidence let rebuild finish: %+v, %v", timeline, err)
	}
	steps := []PlannerStep{{"cache", "offline_pool"}, replace, finish, {"cache", "restore_pool"}, finish}
	result, timeline, err = SimulateTimeline(g, steps, 3, time.Time{}, true)
	if err != nil || timeline[1].Status != "conditional" || timeline[1].RebuildPhase != "replacement_pending" ||
		timeline[2].Status != "blocked" || timeline[3].Status != "applied" || timeline[4].RebuildPhase != "rebuild_complete" ||
		!slices.Contains(result.Relationships, SimulationRelationship{Hop{"cache", "slot-a", "pool_member", "observed"}, "broken"}) {
		t.Fatalf("offline pool allowed a rebuild or did not restore correctly: %+v, %v", timeline, err)
	}
}

func TestPlannerTimelineChecksCapturedMountsBeforeRestart(t *testing.T) {
	for _, tc := range []struct {
		name, resolution, status, blocker string
		stale                             bool
	}{
		{"confirmed missing", "missing", "blocked", "prerequisite_unavailable", false},
		{"unresolved", "unresolved", "conditional", "prerequisite_uncertain", false},
		{"uncollected", "", "conditional", "prerequisite_uncertain", false},
		{"stale", "verified", "conditional", "prerequisite_uncertain", true},
		{"current", "verified", "applied", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := model.Graph{Origin: "unraid-host", CollectedAt: plannerTopologyObserved, Nodes: []model.Node{
				{ID: "app", Kind: "container", Name: "app"},
				{ID: "path", Kind: "storage_path", Name: "/mnt/cache/appdata/app", Attributes: map[string]string{"storage_resolution": tc.resolution}},
			}, Edges: []model.Edge{{From: "app", To: "path", Relation: "mounts", Confidence: "observed"}},
				Coverage: []model.Coverage{{Source: "storage-path-resolution", Status: "partial", ObservedAt: plannerTopologyObserved, Stale: tc.stale}}}
			steps := []PlannerStep{{"app", "stop_container"}, {"app", "start_container"}}
			result, timeline, err := SimulateTimeline(g, steps, 1, time.Time{}, true)
			if err != nil || timeline[1].Status != tc.status {
				t.Fatalf("restart failed to represent captured mounting evidence: %+v, %v", timeline, err)
			}
			if tc.blocker != "" && (!slices.Contains(timeline[1].Blockers, PlannerBlocker{"path", tc.blocker}) ||
				!slices.Contains(result.Components, SimulationComponent{"app", "unavailable"})) {
				t.Fatalf("conditional or blocked restart marked the container as started: %+v", timeline)
			}
		})
	}
}

func TestPlannerTimelineCombinesFileProofWithoutClaimingApplicationHealth(t *testing.T) {
	proof := model.StorageFileVerification{ObservedAt: plannerTopologyObserved, Verified: 8, Complete: true,
		Pools: []model.StoragePoolFileCount{{PoolID: "data", Files: 3}}}
	g := model.Graph{Origin: "unraid-host", CollectedAt: plannerTopologyObserved, Nodes: []model.Node{
		{ID: "app", Kind: "container", Name: "app"},
		{ID: "path", Kind: "storage_path", Name: "/mnt/user/appdata/app", Attributes: map[string]string{
			"storage_resolution": "virtual_share", model.StorageFileVerificationAttribute: proof.Encode(),
		}},
		{ID: "cache", Kind: "pool", Name: "cache"},
		{ID: "data", Kind: "pool", Name: "data"},
	}, Edges: []model.Edge{
		{From: "app", To: "path", Relation: "mounts", Confidence: "observed"},
		{From: "path", To: "cache", Relation: "hosted_on", Confidence: "inferred"},
		{From: "path", To: "data", Relation: "hosted_on", Confidence: "inferred"},
	}, Coverage: []model.Coverage{{Source: "storage-path-resolution", Status: "partial", ObservedAt: plannerTopologyObserved}}}
	steps := []PlannerStep{{"cache", "offline_pool"}, {"data", "offline_pool"}}
	result, timeline, err := SimulateTimeline(g, steps, 1, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(timeline[0].KeepsAccess, []SimulationComponent{{"path", "keeps_access"}}) ||
		!slices.Equal(timeline[0].Components, []SimulationComponent{{"cache", "unavailable"}}) || len(timeline[1].KeepsAccess) != 0 ||
		!slices.Contains(timeline[1].Components, SimulationComponent{"app", "partial"}) ||
		len(result.StorageVerification) != 1 || result.StorageVerification[0].FilesOnPool != 3 || result.StorageVerification[0].FilesElsewhere != 5 {
		t.Fatalf("file proof was lost, duplicated, or assigned to application health: %+v, %+v", timeline, result.StorageVerification)
	}
	explanation := slices.IndexFunc(result.Explanations, func(explanation SimulationExplanation) bool { return explanation.ID == "app" })
	if explanation < 0 || result.Explanations[explanation].Reason != "verified_file_impact" ||
		!slices.Equal(result.Explanations[explanation].Path, []string{"app", "path", "data"}) {
		t.Fatalf("no explanation for verified storage loss: %+v", result.Explanations)
	}
	g.Coverage[0].Stale = true
	result, timeline, err = SimulateTimeline(g, steps, 0, time.Time{}, true)
	if err != nil || len(timeline[0].KeepsAccess) != 0 || len(result.StorageVerification) != 0 ||
		!slices.Contains(timeline[0].Components, SimulationComponent{"app", "uncertain"}) {
		t.Fatalf("stale placement incorrectly qualified survival or loss: %+v, %+v, %v", timeline, result.StorageVerification, err)
	}
}
