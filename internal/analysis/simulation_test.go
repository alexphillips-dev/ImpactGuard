package analysis

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestSimulatePoolTracesExactRelationshipsWithoutChangingSnapshot(t *testing.T) {
	g := fixture()
	g.Nodes = append(g.Nodes,
		model.Node{ID: "template", Kind: "docker_template", Name: "saved template"},
		model.Node{ID: "backup", Kind: "backup", Name: "backup record"},
	)
	g.Edges = append(g.Edges,
		model.Edge{From: "db", To: "pool", Relation: "mounts", Confidence: "inferred"},
		model.Edge{From: "template", To: "pool", Relation: "configured_for", Confidence: "observed"},
		model.Edge{From: "backup", To: "pool", Relation: "protected_by", Confidence: "observed"},
		model.Edge{From: "db", To: "web", Relation: "requires", Confidence: "observed"},
	)
	before, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Simulate(g, "pool", "offline_pool")
	if err != nil {
		t.Fatal(err)
	}
	wantComponents := []SimulationComponent{{"db", "affected"}, {"maybe", "uncertain"}, {"web", "affected"}}
	if !slices.Equal(result.Components, wantComponents) || result.Report.Scenario != "failure" || result.StorageOutcomeUnknown {
		t.Fatalf("unexpected simulated impacts: %+v", result)
	}
	wantConnections := []SimulationRelationship{
		{Hop{"db", "pool", "mounts", "inferred"}, "uncertain"},
		{Hop{"db", "pool", "mounts", "observed"}, "broken"},
		{Hop{"maybe", "web", "requires", "inferred"}, "uncertain"},
		{Hop{"web", "db", "requires", "observed"}, "affected"},
	}
	if !slices.Equal(result.Relationships, wantConnections) {
		t.Fatalf("unexpected simulated relationships: got %+v, want %+v", result.Relationships, wantConnections)
	}
	if len(result.Report.Impacts[0].Evidence) == 0 {
		t.Fatal("simulation lost captured impact evidence")
	}
	after, err := json.Marshal(g)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("snapshot changed during simulation: %v", err)
	}
}

func TestSimulateContainerStopAndRemovalPreserveOtherResources(t *testing.T) {
	g := model.Graph{Nodes: []model.Node{
		{ID: "app", Kind: "container", Name: "app"},
		{ID: "peer", Kind: "container", Name: "peer"},
		{ID: "proxy", Kind: "service", Name: "proxy"},
		{ID: "net", Kind: "network", Name: "net"},
		{ID: "appdata", Kind: "storage_path", Name: "/mnt/cache/appdata/example"},
		{ID: "template", Kind: "docker_template", Name: "saved app template"},
	}, Edges: []model.Edge{
		{From: "app", To: "net", Relation: "attached_to", Confidence: "observed"},
		{From: "app", To: "net", Relation: "configured_for", Confidence: "observed"},
		{From: "app", To: "appdata", Relation: "mounts", Confidence: "observed"},
		{From: "peer", To: "net", Relation: "attached_to", Confidence: "observed"},
		{From: "proxy", To: "app", Relation: "routes_to", Confidence: "inferred"},
		{From: "template", To: "app", Relation: "configured_for", Confidence: "observed"},
	}}
	for _, tc := range []struct {
		action      string
		scenario    string
		connections []SimulationRelationship
	}{
		{"stop_container", "failure", []SimulationRelationship{
			{Hop{"app", "net", "attached_to", "observed"}, "broken"},
			{Hop{"proxy", "app", "routes_to", "inferred"}, "uncertain"},
		}},
		{"remove_container", "remove", []SimulationRelationship{
			{Hop{"app", "appdata", "mounts", "observed"}, "broken"},
			{Hop{"app", "net", "attached_to", "observed"}, "broken"},
			{Hop{"proxy", "app", "routes_to", "inferred"}, "uncertain"},
		}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			result, err := Simulate(g, "app", tc.action)
			if err != nil || result.Action != tc.action || result.Report.Scenario != tc.scenario {
				t.Fatalf("unexpected simulation: %+v, %v", result, err)
			}
			if !slices.Equal(result.Relationships, tc.connections) {
				t.Fatalf("unexpected relationships: got %+v, want %+v", result.Relationships, tc.connections)
			}
			if !slices.Equal(result.Components, []SimulationComponent{{"proxy", "uncertain"}}) {
				t.Fatalf("shared or saved resources were treated as impacted: %+v", result.Components)
			}
		})
	}
}

func TestSimulateDiskConditionsDependOnArraySlotAvailability(t *testing.T) {
	g := model.Graph{Nodes: []model.Node{
		{ID: "disk", Kind: "disk", Name: "disk1"},
		{ID: "pool", Kind: "pool", Name: "cache"},
		{ID: "direct", Kind: "storage_path", Name: "/mnt/disk1/example", Attributes: map[string]string{"storage_resolution": "verified"}},
		{ID: "virtual", Kind: "storage_path", Name: "/mnt/user/example", Attributes: map[string]string{"storage_resolution": "virtual_share"}},
		{ID: "app", Kind: "container", Name: "app"},
	}, Edges: []model.Edge{
		{From: "app", To: "direct", Relation: "mounts", Confidence: "observed"},
		{From: "direct", To: "disk", Relation: "hosted_on", Confidence: "observed"},
		{From: "virtual", To: "disk", Relation: "hosted_on", Confidence: "inferred"},
	}, Coverage: []model.Coverage{
		{Source: "unraid-storage", Status: "complete"},
		{Source: "storage-path-resolution", Status: "partial", Reason: "storage_backing_unresolved"},
	}}
	failed, err := Simulate(g, "disk", "fail_disk")
	if err != nil || !failed.StorageOutcomeUnknown || failed.Report.CoverageState != "partial" {
		t.Fatalf("failed disk uncertainty was lost: %+v, %v", failed, err)
	}
	for _, item := range failed.Components {
		if item.State != "uncertain" {
			t.Fatalf("disk failure asserted certain loss of %s", item.ID)
		}
	}
	for _, item := range failed.Relationships {
		if item.State != "uncertain" {
			t.Fatalf("disk failure asserted certain loss of %+v", item)
		}
	}
	removed, err := Simulate(g, "disk", "remove_disk")
	if err != nil || !removed.StorageOutcomeUnknown || removed.Report.Scenario != "remove" {
		t.Fatalf("disk removal lost its scenario or uncertainty: %+v, %v", removed, err)
	}
	want := []SimulationRelationship{
		{Hop{"app", "direct", "mounts", "observed"}, "affected"},
		{Hop{"direct", "disk", "hosted_on", "observed"}, "broken"},
		{Hop{"virtual", "disk", "hosted_on", "inferred"}, "uncertain"},
	}
	if !slices.Equal(removed.Relationships, want) {
		t.Fatalf("unexpected disk removal simulation: got %+v, want %+v", removed.Relationships, want)
	}
}

func TestSimulateOverlayDoesNotDependOnDetailedReportLimits(t *testing.T) {
	g := model.Graph{Nodes: []model.Node{{ID: "pool", Kind: "pool", Name: "cache"}}}
	const depth = maxDetailedImpacts + 10
	parent := "pool"
	for i := range depth {
		id := fmt.Sprintf("service-%03d", i)
		g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: "service", Name: id})
		g.Edges = append(g.Edges, model.Edge{From: id, To: parent, Relation: "requires", Confidence: "observed"})
		parent = id
	}
	result, err := Simulate(g, "pool", "offline_pool")
	if err != nil || !result.Report.DetailsLimited || len(result.Report.Impacts) != maxDetailedImpacts ||
		len(result.Components) != depth || len(result.Relationships) != depth {
		t.Fatalf("large overlay was incomplete: components=%d relationships=%d report=%d, %v", len(result.Components), len(result.Relationships), len(result.Report.Impacts), err)
	}
}

func TestSimulateRejectsUnknownActionTargetOrUnsupportedKind(t *testing.T) {
	for _, tc := range []struct{ action, id string }{
		{"failure", "db"}, {"stop_container", "missing"}, {"remove_disk", "pool"}, {"offline_pool", "db"},
	} {
		if _, err := Simulate(fixture(), tc.id, tc.action); err == nil {
			t.Errorf("accepted %s for %s", tc.action, tc.id)
		}
	}
	result, err := Simulate(fixture(), "other", "stop_container")
	if err != nil || result.Components == nil || result.Relationships == nil || len(result.Components)+len(result.Relationships) != 0 {
		t.Fatalf("unexpected empty overlay: %+v, %v", result, err)
	}
}
