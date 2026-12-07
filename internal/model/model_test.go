package model

import "testing"

func TestValidation(t *testing.T) {
	g := Graph{SchemaVersion: "1.0", CollectedAt: "2026-10-15T08:00:00Z", Origin: "test", Nodes: []Node{{ID: "n", Name: "node", Kind: "container"}}}
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	g.Nodes = append(g.Nodes, g.Nodes[0])
	if err := g.Validate(); err == nil {
		t.Fatal("duplicate accepted")
	}
}
func TestMissingEvidence(t *testing.T) {
	g := Graph{SchemaVersion: "1.0", CollectedAt: "2026-10-15T08:00:00Z", Origin: "test", Nodes: []Node{{ID: "a", Kind: "container", Name: "a"}, {ID: "b", Kind: "pool", Name: "b"}}, Edges: []Edge{{From: "a", To: "b", Relation: "mounts", Confidence: "observed"}}}
	if err := g.Validate(); err == nil {
		t.Fatal("accepted edge without evidence")
	}
}

func TestStableIDSeparatesTuples(t *testing.T) {
	a := StableID("mount", "x:y", "/z")
	if a != StableID("mount", "x:y", "/z") || a == StableID("mount", "x", "y:/z") {
		t.Fatal("stable identity does not preserve tuple boundaries")
	}
}
