package analysis

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestPlannerRestartEvaluatesMissingConfiguredDockerNetwork(t *testing.T) {
	for _, tc := range []struct {
		name, network, inventory, status string
		absenceEvidence, stale           bool
	}{
		{"present", "fixture-custom", "present", "applied", false, false},
		{"missing", "fixture-custom", "missing", "blocked", true, false},
		{"same-name replacement", "fixture-custom", "present", "blocked", true, false},
		{"retained missing network", "fixture-custom", "missing", "conditional", true, true},
		{"built-in mode uses name", "bridge", "missing", "applied", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := model.Graph{
				Origin: "unraid-host", CollectedAt: plannerTopologyObserved,
				Nodes: []model.Node{
					{ID: "app", Kind: "container", Attributes: map[string]string{"network_mode": tc.network}},
					{ID: "network", Kind: "network", Name: tc.network, Attributes: map[string]string{
						"namespace": "docker", model.DockerNetworkInventoryAttribute: tc.inventory, model.DockerNetworkObservedAtAttribute: plannerTopologyObserved,
					}},
				},
				Edges: []model.Edge{{From: "app", To: "network", Relation: "configured_for", Confidence: "observed",
					Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Stored Docker network assignment", ObservedAt: plannerTopologyObserved}}}},
				Coverage: []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: plannerTopologyObserved, Stale: tc.stale}},
			}
			if tc.absenceEvidence {
				graph.Edges[0].Evidence = append(graph.Edges[0].Evidence, model.Evidence{
					Source: model.DockerUnresolvedNetworkEvidenceSource, Detail: "The recorded Docker network ID is absent from the current inventory.", ObservedAt: plannerTopologyObserved,
				})
			}
			steps := []PlannerStep{{"app", "stop_container"}, {"app", "start_container"}}
			preview, timeline, err := SimulateTimeline(graph, steps, 1, time.Time{}, true)
			if err != nil || timeline[1].Status != tc.status {
				t.Fatalf("unexpected restart status: %+v, %v", timeline, err)
			}
			if tc.status == "blocked" &&
				!slices.Equal(timeline[1].Blockers, []PlannerBlocker{{"network", "configured_network_missing", plannerBlockerCapture}}) {
				t.Fatalf("missing network did not identify the capture prerequisite: %+v", timeline[1])
			}
			if tc.status == "conditional" &&
				!slices.Equal(timeline[1].Blockers, []PlannerBlocker{{"network", "prerequisite_uncertain", plannerBlockerUncertain}}) {
				t.Fatalf("retained network did not qualify the prerequisite: %+v", timeline[1])
			}
			if (tc.status != "applied") != slices.Contains(preview.Components, SimulationComponent{"app", "unavailable"}) {
				t.Fatalf("restart outcome did not match the displayed overlay: %+v", preview.Components)
			}
			networkImpact, err := Analyze(graph, "network", "failure")
			if err != nil || networkImpact.ObservedCount != 0 {
				t.Fatalf("restart prerequisite leaked into active outage traversal: %+v, %v", networkImpact, err)
			}
		})
	}
}

func TestPlannerRestartEvaluatesHostPortClaimsInPlanOrder(t *testing.T) {
	bind := func(ip, port string) string {
		return fmt.Sprintf(`{"80/tcp":[{"HostIP":%q,"HostPort":%q}]}`, ip, port)
	}
	for _, tc := range []struct {
		name, appIP, peerPort, status, reason, provenance string
		peerStops, peerStarts, stale, wantReportOverlap   bool
		poolOffline                                       bool
	}{
		{name: "different host ports", appIP: "127.0.0.1", peerPort: "9090", status: "applied"},
		{name: "active port holder", appIP: "127.0.0.1", peerPort: "8080", status: "blocked",
			reason: "host_port_conflict", provenance: plannerBlockerCapture, wantReportOverlap: true},
		{name: "active port holder stopped in plan", appIP: "127.0.0.1", peerPort: "8080", status: "applied", peerStops: true},
		{name: "another simulated start occupies the port", appIP: "127.0.0.1", peerPort: "8080", status: "blocked",
			reason: "host_port_conflict", provenance: plannerBlockerPlan, peerStarts: true, wantReportOverlap: true},
		{name: "simulated port holder then stopped", appIP: "127.0.0.1", peerPort: "8080", status: "applied", peerStarts: true, peerStops: true},
		{name: "unverified default host address", peerPort: "8080", status: "conditional",
			reason: "prerequisite_uncertain", provenance: plannerBlockerUncertain, wantReportOverlap: true},
		{name: "retained port observation", appIP: "127.0.0.1", peerPort: "8080", status: "conditional",
			reason: "prerequisite_uncertain", provenance: plannerBlockerUncertain, stale: true, wantReportOverlap: true},
		{name: "holder availability becomes uncertain after pool outage", appIP: "127.0.0.1", peerPort: "8080", status: "conditional",
			reason: "prerequisite_uncertain", provenance: plannerBlockerUncertain, poolOffline: true, wantReportOverlap: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := model.Graph{
				Origin: "unraid-host", CollectedAt: plannerTopologyObserved,
				Nodes: []model.Node{
					{ID: "app", Kind: "container", Attributes: map[string]string{"state": "exited", "network_mode": "bridge", "ports_configured": bind(tc.appIP, "8080")}},
					{ID: "peer", Kind: "container", Attributes: map[string]string{
						"state": "running", "network_mode": "bridge", "ports_configured": bind("127.0.0.1", tc.peerPort), "ports_live": bind("127.0.0.1", tc.peerPort),
					}},
				},
				Coverage: []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: plannerTopologyObserved, Stale: tc.stale}},
			}
			steps := []PlannerStep{{"app", "stop_container"}}
			if tc.poolOffline {
				graph.Nodes = append(graph.Nodes,
					model.Node{ID: "path", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "verified"}},
					model.Node{ID: "pool", Kind: "pool"},
				)
				graph.Edges = append(graph.Edges,
					model.Edge{From: "peer", To: "path", Relation: "mounts", Confidence: "observed"},
					model.Edge{From: "path", To: "pool", Relation: "hosted_on", Confidence: "observed"},
				)
				graph.Coverage = append(graph.Coverage,
					model.Coverage{Source: "storage-path-resolution", Status: "complete", ObservedAt: plannerTopologyObserved},
					model.Coverage{Source: "unraid-storage", Status: "complete", ObservedAt: plannerTopologyObserved},
				)
				steps = append(steps, PlannerStep{"pool", "offline_pool"})
			}
			if tc.peerStarts {
				graph.Nodes[1].Attributes["state"] = "exited"
				delete(graph.Nodes[1].Attributes, "ports_live")
				steps = append(steps, PlannerStep{"peer", "stop_container"}, PlannerStep{"peer", "start_container"})
			}
			if tc.peerStops {
				steps = append(steps, PlannerStep{"peer", "stop_container"})
			}
			steps = append(steps, PlannerStep{"app", "start_container"})
			last := len(steps) - 1
			preview, timeline, err := SimulateTimeline(graph, steps, last, time.Time{}, true)
			if err != nil || timeline[last].Status != tc.status {
				t.Fatalf("incorrect plan-aware port decision: %+v, %v", timeline, err)
			}
			if tc.reason != "" && !slices.Equal(timeline[last].Blockers, []PlannerBlocker{{"peer", tc.reason, tc.provenance}}) {
				t.Fatalf("port blocker did not identify the competing container and provenance: %+v", timeline[last])
			}
			if overlap := countRule(preview.Report, "IG-NETWORK-002") == 1; overlap != tc.wantReportOverlap {
				t.Fatalf("port warning still describes the original capture instead of the selected step: %+v", preview.Report.Findings)
			}
			if tc.wantReportOverlap {
				var status, source = "unknown", "Maintenance Planner"
				if tc.provenance == plannerBlockerCapture {
					status, source = "observed", "docker inspect"
				}
				if !slices.ContainsFunc(preview.Report.Findings, func(f Finding) bool {
					return f.RuleID == "IG-NETWORK-002" && f.CheckStatus == status && f.Evidence[0].Source == source
				}) {
					t.Fatalf("port finding source or status disagreed with the selected step: %+v", preview.Report.Findings)
				}
			}
		})
	}
}
