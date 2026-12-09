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
	if timeline[2].Blockers[0] != (PlannerBlocker{"pool", "prerequisite_unavailable", plannerBlockerPlan}) ||
		timeline[6].Blockers[0] != (PlannerBlocker{"db", "target_removed", plannerBlockerPlan}) || len(timeline[4].Components) != 0 {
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
		name, resolution, backing, status, blocker string
		stale, missingTimestamp, dockerStale       bool
	}{
		{name: "confirmed missing", resolution: "missing", status: "blocked", blocker: "prerequisite_unavailable"},
		{name: "missing share entry", resolution: "virtual_share", backing: model.StoragePathMissing, status: "blocked", blocker: "prerequisite_unavailable"},
		{name: "retained missing share entry", resolution: "virtual_share", backing: model.StoragePathMissing, status: "conditional", blocker: "prerequisite_uncertain", stale: true},
		{name: "untimed missing share entry", resolution: "virtual_share", backing: model.StoragePathMissing, status: "conditional", blocker: "prerequisite_uncertain", missingTimestamp: true},
		{name: "fresh missing path mapped by retained Docker", resolution: "missing", status: "conditional", blocker: "prerequisite_uncertain", dockerStale: true},
		{name: "fresh present path mapped by retained Docker", resolution: "verified", status: "conditional", blocker: "prerequisite_uncertain", dockerStale: true},
		{name: "valid virtual share", resolution: "virtual_share", status: "applied"},
		{name: "unresolved", resolution: "unresolved", status: "conditional", blocker: "prerequisite_uncertain"},
		{name: "uncollected", status: "conditional", blocker: "prerequisite_uncertain"},
		{name: "stale", resolution: "verified", status: "conditional", blocker: "prerequisite_uncertain", stale: true},
		{name: "current", resolution: "verified", status: "applied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := plannerTopologyObserved
			if tc.missingTimestamp {
				observed = ""
			}
			g := model.Graph{Origin: "unraid-host", CollectedAt: plannerTopologyObserved, Nodes: []model.Node{
				{ID: "app", Kind: "container", Name: "app"},
				{ID: "path", Kind: "storage_path", Name: "/mnt/fixture/appdata/app",
					Attributes: map[string]string{"storage_resolution": tc.resolution, model.StorageShareBackingReasonAttribute: tc.backing}},
			}, Edges: []model.Edge{{From: "app", To: "path", Relation: "mounts", Confidence: "observed"}},
				Coverage: []model.Coverage{
					{Source: "storage-path-resolution", Status: "partial", ObservedAt: observed, Stale: tc.stale},
					{Source: "docker", Status: "complete", ObservedAt: plannerTopologyObserved, Stale: tc.dockerStale},
				}}
			if tc.resolution == "virtual_share" {
				g.Nodes[1].Name = "/mnt/user/appdata/app"
			}
			steps := []PlannerStep{{"app", "stop_container"}, {"app", "start_container"}}
			result, timeline, err := SimulateTimeline(g, steps, 1, time.Time{}, true)
			if err != nil || timeline[1].Status != tc.status {
				t.Fatalf("restart failed to represent captured mounting evidence: %+v, %v", timeline, err)
			}
			provenance := plannerBlockerUncertain
			if tc.status == "blocked" {
				provenance = plannerBlockerCapture
			}
			if tc.blocker != "" && (!slices.Contains(timeline[1].Blockers, PlannerBlocker{"path", tc.blocker, provenance}) ||
				!slices.Contains(result.Components, SimulationComponent{"app", "unavailable"})) {
				t.Fatalf("conditional or blocked restart marked the container as started: %+v", timeline)
			}
			if missing := countRule(result.Report, "IG-STORAGE-001") == 1; missing != (tc.status == "blocked") {
				t.Fatalf("preflight and Planner disagree whether the configured path is missing: %+v", result.Report.Findings)
			}
		})
	}
}

func TestPlannerRestartUsesCapturedNamespaceProviderState(t *testing.T) {
	for _, tc := range []struct {
		state, expected      string
		stale, startProvider bool
	}{
		{state: "running", expected: "applied"},
		{state: "paused", expected: "applied"},
		{state: "exited", expected: "blocked"},
		{state: "exited", expected: "conditional", stale: true},
		{state: "exited", expected: "applied", startProvider: true},
		{state: "restarting", expected: "conditional"},
	} {
		g := model.Graph{
			Origin: "unraid-host", CollectedAt: plannerTopologyObserved,
			Nodes: []model.Node{
				{ID: "client", Kind: "container", Attributes: map[string]string{"state": "running"}},
				{ID: "provider", Kind: "container", Attributes: map[string]string{"state": tc.state}},
			},
			Edges:    []model.Edge{{From: "client", To: "provider", Relation: "shares_network_namespace", Confidence: "observed"}},
			Coverage: []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: plannerTopologyObserved, Stale: tc.stale}},
		}
		steps := []PlannerStep{{"client", "stop_container"}}
		if tc.startProvider {
			steps = append(steps, PlannerStep{"provider", "stop_container"}, PlannerStep{"provider", "start_container"})
		}
		steps = append(steps, PlannerStep{"client", "start_container"})
		last := len(steps) - 1
		result, timeline, err := SimulateTimeline(g, steps, last, time.Time{}, true)
		if err != nil || timeline[last].Status != tc.expected {
			t.Fatalf("wrong restart for namespace state %+v: %+v, %v", tc, timeline, err)
		}
		switch tc.expected {
		case "blocked":
			if !slices.Equal(timeline[last].Blockers, []PlannerBlocker{{"provider", "prerequisite_unavailable", plannerBlockerCapture}}) {
				t.Fatalf("exited provider did not block the restart: %+v", timeline[last])
			}
		case "conditional":
			if !slices.Equal(timeline[last].Blockers, []PlannerBlocker{{"provider", "prerequisite_uncertain", plannerBlockerUncertain}}) {
				t.Fatalf("uncertain provider was treated as known: %+v", timeline[last])
			}
		}
		if slices.Contains(result.Components, SimulationComponent{"client", "unavailable"}) != (tc.expected != "applied") {
			t.Fatalf("wrong final client state for namespace state %+v: %+v", tc, result.Components)
		}
	}
}

func TestPlannerRestartKeepsUnresolvedExplicitNamespaceConditional(t *testing.T) {
	for _, tc := range []struct {
		networkMode, status string
	}{
		{"bridge", "applied"},
		{"container:missing", "conditional"},
	} {
		g := model.Graph{
			Origin: "unraid-host", CollectedAt: plannerTopologyObserved,
			Nodes: []model.Node{
				{ID: "client", Kind: "container", Attributes: map[string]string{"network_mode": tc.networkMode}},
			},
			Coverage: []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: plannerTopologyObserved}},
		}
		if tc.status == "conditional" {
			g.Coverage = append(g.Coverage, model.Coverage{Source: "docker-dependencies", Status: "partial", ObservedAt: plannerTopologyObserved})
		}
		steps := []PlannerStep{{"client", "stop_container"}, {"client", "start_container"}}
		result, timeline, err := SimulateTimeline(g, steps, 1, time.Time{}, true)
		if err != nil || timeline[1].Status != tc.status {
			t.Fatalf("restart for network mode %q: %+v, %v", tc.networkMode, timeline, err)
		}
		if tc.status == "conditional" &&
			(!slices.Equal(timeline[1].Blockers, []PlannerBlocker{{"client", "prerequisite_uncertain", plannerBlockerUncertain}}) ||
				!slices.Contains(result.Components, SimulationComponent{"client", "unavailable"})) {
			t.Fatalf("unresolved namespace no longer qualified restart: %+v", timeline[1])
		}
	}
}

func TestPlannerRestartDistinguishesPotentialImpactFromUnavailableNamespace(t *testing.T) {
	graph := model.Graph{
		Origin: "unraid-host", CollectedAt: plannerTopologyObserved,
		Nodes: []model.Node{
			{ID: "web", Kind: "container"},
			{ID: "namespace", Kind: "container"},
			{ID: "path", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "verified"}},
			{ID: "pool", Kind: "pool"},
		},
		Edges: []model.Edge{
			{From: "web", To: "namespace", Relation: "shares_network_namespace", Confidence: "observed"},
			{From: "namespace", To: "path", Relation: "mounts", Confidence: "observed"},
			{From: "path", To: "pool", Relation: "hosted_on", Confidence: "observed"},
		},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "complete", ObservedAt: plannerTopologyObserved},
			{Source: "storage-path-resolution", Status: "complete", ObservedAt: plannerTopologyObserved},
			{Source: "unraid-storage", Status: "complete", ObservedAt: plannerTopologyObserved},
		},
	}
	for _, tc := range []struct {
		name                                  string
		change                                PlannerStep
		peerState, status, reason, provenance string
		retained, aged                        bool
	}{
		{"storage impact", PlannerStep{"pool", "offline_pool"}, "affected", "conditional", "prerequisite_uncertain", plannerBlockerUncertain, false, false},
		{"simulated stop", PlannerStep{"namespace", "stop_container"}, "unavailable", "blocked", "prerequisite_unavailable", plannerBlockerPlan, false, false},
		{"simulated stop with retained namespace edge", PlannerStep{"namespace", "stop_container"}, "unavailable", "conditional", "prerequisite_uncertain", plannerBlockerUncertain, true, false},
		{"simulated stop with once-current aged namespace edge", PlannerStep{"namespace", "stop_container"}, "unavailable", "blocked", "prerequisite_unavailable", plannerBlockerPlan, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []PlannerStep{{"web", "stop_container"}, tc.change, {"web", "start_container"}}
			observations := graph
			observations.Coverage = slices.Clone(graph.Coverage)
			observations.Coverage[0].Stale = tc.retained
			var now time.Time
			if tc.aged {
				captured, _ := time.Parse(time.RFC3339, graph.CollectedAt)
				now = captured.Add(time.Hour)
			}
			result, timeline, err := SimulateTimeline(observations, steps, 2, now, true)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(timeline[1].Components, SimulationComponent{"namespace", tc.peerState}) ||
				timeline[2].Status != tc.status ||
				!slices.Equal(timeline[2].Blockers, []PlannerBlocker{{"namespace", tc.reason, tc.provenance}}) ||
				!slices.Contains(result.Components, SimulationComponent{"web", "unavailable"}) {
				t.Fatalf("wrong restart status for provider effect %s: %+v", tc.peerState, timeline)
			}
		})
	}
}

func TestPlannerTimelineLogicalRemovalUsesQuickPreviewSemantics(t *testing.T) {
	graph := plannerTopologyGraph(model.PoolFaultGroup{Members: []string{"slot-a", "slot-b"}, ToleratedLosses: 1, Exact: true})
	graph.Nodes = append(graph.Nodes,
		model.Node{ID: "mount", Name: "/mnt/cache/appdata", Kind: "storage_path"},
		model.Node{ID: "app", Name: "Fixture workload", Kind: "container"})
	graph.Edges = append(graph.Edges,
		model.Edge{From: "mount", To: "cache", Relation: "hosted_on", Confidence: "observed"},
		model.Edge{From: "app", To: "mount", Relation: "mounts", Confidence: "observed"})

	for _, tc := range []struct {
		action, assessment, workload string
	}{
		{"remove_disk", "pool_outcome_unknown", "uncertain"},
		{"fail_disk", "pool_expected_available", ""},
	} {
		t.Run(tc.action, func(t *testing.T) {
			quick, err := SimulateAt(graph, "slot-a", tc.action, time.Time{}, true)
			if err != nil {
				t.Fatal(err)
			}
			ordered, timeline, err := SimulateTimeline(graph, []PlannerStep{{"slot-a", tc.action}}, 0, time.Time{}, true)
			if err != nil || quick.StorageAssessment != tc.assessment || ordered.StorageAssessment != tc.assessment ||
				quick.StorageOutcomeUnknown != ordered.StorageOutcomeUnknown || timeline[0].StorageAssessment != tc.assessment ||
				plannerComponentState(quick.Components, "app") != tc.workload || plannerComponentState(ordered.Components, "app") != tc.workload {
				t.Fatalf("quick and ordered disagree about %s: %+v / %+v, %v", tc.action, quick, ordered, err)
			}
		})
	}
	steps := []PlannerStep{{"slot-a", "remove_disk"}, {"slot-b", "fail_disk"}, {"slot-a", "replace_disk"},
		{"cache", "offline_pool"}, {"cache", "restore_pool"}}
	ordered, timeline, err := SimulateTimeline(graph, steps, 1, time.Time{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if ordered.StorageAssessment != "pool_outcome_unknown" || !ordered.StorageOutcomeUnknown ||
		plannerComponentState(ordered.Components, "app") != "uncertain" ||
		timeline[2].Status != "blocked" || !slices.Contains(timeline[2].Blockers, PlannerBlocker{"slot-a", "target_removed", plannerBlockerPlan}) ||
		timeline[4].Status != "conditional" {
		t.Fatalf("changed layout qualified another storage action: %+v", timeline)
	}

	alternate := plannerTopologyGraph(model.PoolFaultGroup{Members: []string{"slot-c", "slot-d"}, ToleratedLosses: 1, Exact: true})
	alternate.Nodes[0].ID = "independent-pool"
	for i := range alternate.Edges {
		alternate.Edges[i].From = "independent-pool"
	}
	graph.Nodes = append(graph.Nodes, alternate.Nodes...)
	graph.Edges = append(graph.Edges, alternate.Edges...)
	steps = []PlannerStep{{"slot-a", "remove_disk"}, {"slot-c", "fail_disk"}}
	_, timeline, err = SimulateTimeline(graph, steps, 1, time.Time{}, true)
	if err != nil || timeline[1].StorageAssessment != "pool_expected_available" {
		t.Fatalf("logical removal affected the independent pool forecast: %+v, %v", timeline, err)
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
