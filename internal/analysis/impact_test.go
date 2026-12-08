package analysis

import (
	"slices"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func fixture() model.Graph {
	ev := []model.Evidence{{Source: "test", Detail: "observed reference"}}
	return model.Graph{SchemaVersion: "1.0", Nodes: []model.Node{
		{ID: "pool", Kind: "pool", Name: "cache_apps"},
		{ID: "db", Kind: "container", Name: "db"},
		{ID: "web", Kind: "container", Name: "web"},
		{ID: "maybe", Kind: "service", Name: "maybe"},
		{ID: "other", Kind: "container", Name: "unrelated"},
	}, Edges: []model.Edge{
		{From: "db", To: "pool", Relation: "mounts", Confidence: "observed", Evidence: ev},
		{From: "web", To: "db", Relation: "requires", Confidence: "observed", Evidence: ev},
		{From: "maybe", To: "web", Relation: "requires", Confidence: "inferred", Evidence: ev},
	}}
}
func TestReverseAndTransitive(t *testing.T) {
	rep, err := Analyze(fixture(), "pool", "failure")
	if err != nil {
		t.Fatal(err)
	}
	if rep.ObservedCount != 2 || rep.InferredCount != 1 {
		t.Fatalf("wrong classification: %+v", rep)
	}
	if rep.Impacts[0].ID != "db" || rep.Impacts[1].ID != "web" {
		t.Fatalf("unexpected order %+v", rep.Impacts)
	}
	if rep.Impacts[1].Depth != 2 {
		t.Fatalf("transitive path missing: %+v", rep.Impacts[1])
	}
}
func TestInferredDoesNotHideObserved(t *testing.T) {
	g := fixture()
	g.Edges = append(g.Edges, model.Edge{From: "maybe", To: "pool", Relation: "mounts", Confidence: "observed", Evidence: []model.Evidence{{Source: "test", Detail: "test"}}})
	rep, err := Analyze(g, "pool", "failure")
	if err != nil {
		t.Fatal(err)
	}
	if rep.ObservedCount != 3 || rep.InferredCount != 0 {
		t.Fatalf("observed path should win: %+v", rep)
	}
}

func TestActiveEngineAndDeclaredRoutesExcludeSavedStorageFromLiveImpact(t *testing.T) {
	g := fixture()
	g.Nodes = append(g.Nodes,
		model.Node{ID: "engine", Name: "Docker engine", Kind: "service"},
		model.Node{ID: "template", Name: "Example", Kind: "docker_template"},
		model.Node{ID: "saved-only", Name: "/mnt/cache/saved", Kind: "storage_path"},
	)
	g.Edges = []model.Edge{
		{From: "template", To: "pool", Relation: "configured_for", Confidence: "observed"},
		{From: "engine", To: "saved-only", Relation: "configured_for", Confidence: "observed"},
		{From: "engine", To: "pool", Relation: "hosted_on", Confidence: "observed"},
		{From: "db", To: "engine", Relation: "requires", Confidence: "observed"},
		{From: "web", To: "db", Relation: "routes_to", Confidence: "inferred"},
	}
	report, err := Analyze(g, "pool", "failure")
	if err != nil || report.ObservedCount != 2 || report.InferredCount != 1 || countRule(report, "IG-NETWORK-001") != 0 {
		t.Fatalf("unexpected live impact or saved configuration finding: %+v, %v", report, err)
	}
	saved, err := Analyze(g, "saved-only", "failure")
	if err != nil || len(saved.Impacts) != 0 || countRule(saved, "IG-NETWORK-001") != 0 {
		t.Fatalf("saved path reported as an active outage or a network assignment: %+v, %v", saved, err)
	}
}

func TestImpactReportsExactHopForParallelRelationships(t *testing.T) {
	g := fixture()
	g.Edges = append(g.Edges, model.Edge{From: "db", To: "pool", Relation: "hosted_on", Confidence: "inferred"})
	report, err := Analyze(g, "pool", "failure")
	if err != nil {
		t.Fatal(err)
	}
	expected := []Hop{
		{From: "maybe", To: "web", Relation: "requires", Confidence: "inferred"},
		{From: "web", To: "db", Relation: "requires", Confidence: "observed"},
		{From: "db", To: "pool", Relation: "mounts", Confidence: "observed"},
	}
	if !slices.Equal(report.Impacts[2].Hops, expected) {
		t.Fatalf("reported wrong parallel relationship: %+v", report.Impacts[2].Hops)
	}
}
func TestCycleTerminates(t *testing.T) {
	g := fixture()
	g.Edges = append(g.Edges, model.Edge{From: "db", To: "web", Relation: "cycle", Confidence: "observed", Evidence: []model.Evidence{{Source: "test", Detail: "test"}}})
	rep, err := Analyze(g, "pool", "failure")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Impacts) != 3 {
		t.Fatalf("cycle problem: %+v", rep)
	}
}
func TestInvalidScenarioAndNode(t *testing.T) {
	if _, err := Analyze(fixture(), "pool", "drop-table"); err == nil {
		t.Fatal("accepted invalid scenario")
	}
	if _, err := Analyze(fixture(), "missing", "failure"); err == nil {
		t.Fatal("accepted missing node")
	}
	if _, err := Analyze(fixture(), "db", "network_change"); err == nil {
		t.Fatal("accepted invalid pair")
	}
}
func TestNoDependencyIsNotSafety(t *testing.T) {
	rep, err := Analyze(fixture(), "other", "failure")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Warnings) == 0 {
		t.Fatal("missing coverage warning")
	}
}
func TestNoPeerDependencyFromSharedNetwork(t *testing.T) {
	ev := []model.Evidence{{Source: "docker", Detail: "attached"}}
	g := model.Graph{SchemaVersion: "1.0", Nodes: []model.Node{{ID: "a", Kind: "container", Name: "A"}, {ID: "b", Kind: "container", Name: "B"}, {ID: "n", Kind: "network", Name: "N"}}, Edges: []model.Edge{{From: "a", To: "n", Relation: "attached_to", Confidence: "observed", Evidence: ev}, {From: "b", To: "n", Relation: "attached_to", Confidence: "observed", Evidence: ev}}}
	rep, _ := Analyze(g, "a", "failure")
	if rep.ObservedCount != 0 {
		t.Fatalf("false peer dependency: %+v", rep)
	}
	net, _ := Analyze(g, "n", "failure")
	if net.ObservedCount != 2 {
		t.Fatalf("network loss should affect both attachments: %+v", net)
	}
}
