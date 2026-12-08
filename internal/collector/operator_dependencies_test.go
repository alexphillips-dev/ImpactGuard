package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCollectOperatorDependenciesFeedsImpact(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	docker := operatorDockerGraph()
	docker.Nodes[0].Attributes = map[string]string{"raw": "private metadata"}
	const catalog = `{"version":1,"dependencies":[
		{"from":"consumer","to":"backend","relation":"requires"},
		{"from":"proxy","to":"consumer","relation":"routes_to"},
		{"from":"backend","to":"proxy","relation":"requires"}
	]}`
	g, err := collectOperatorDependencies(context.Background(), docker, now, operatorCatalog(catalog))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 3 || len(g.Edges) != 3 || len(g.Coverage) != 1 || g.Coverage[0].Status != "complete" {
		t.Fatalf("unexpected catalog graph: %+v", g)
	}
	for _, n := range g.Nodes {
		if len(n.Attributes) != 0 {
			t.Fatalf("operator graph copied private details for %q", n.ID)
		}
	}
	for _, edge := range g.Edges {
		if edge.Confidence != "inferred" || len(edge.Evidence) != 1 || edge.Evidence[0].Source != "Operator declaration" || edge.Evidence[0].ObservedAt != g.CollectedAt {
			t.Fatalf("unexpected operator evidence: %+v", edge)
		}
	}
	impact, err := analysis.Analyze(g, "backend-id", "failure")
	if err != nil || impact.ObservedCount != 0 || impact.InferredCount != 2 || impact.Impacts[1].ID != "proxy-id" || impact.Impacts[1].Depth != 2 {
		t.Fatalf("expected inferred direct and downstream impact through cycle, got %+v (%v)", impact, err)
	}
}

func TestCollectOperatorDependenciesHandlesMissingStaleAndAmbiguousNames(t *testing.T) {
	const rule = `{"from":"consumer","to":"backend","relation":"requires"}`
	const unknown = `{"from":"Consumer","to":"backend","relation":"requires"}`
	for _, tc := range []struct {
		name    string
		content string
		readErr error
		change  func(*model.Graph)
		status  string
		edges   int
	}{
		{name: "opt-out", readErr: fs.ErrNotExist},
		{name: "empty", status: "complete"},
		{name: "invalid", content: rule + ",null", status: "unavailable"},
		{name: "unreadable", readErr: errors.New("example private path"), status: "unavailable"},
		{name: "ambiguous", content: rule, status: "partial", change: func(g *model.Graph) {
			g.Nodes = append(g.Nodes, model.Node{ID: "second-consumer", Kind: "container", Name: "consumer"})
		}},
		{name: "stale", content: rule, status: "partial", change: func(g *model.Graph) { g.Coverage[0].Stale = true }},
		{name: "incomplete", content: rule, status: "partial", change: func(g *model.Graph) { g.Coverage[0].Status = "partial" }},
		{name: "missing Docker source", content: rule, status: "partial", change: func(g *model.Graph) { g.Coverage = nil }},
		{name: "case mismatch", content: rule + "," + unknown, status: "partial", edges: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docker := operatorDockerGraph()
			if tc.change != nil {
				tc.change(&docker)
			}
			g, err := collectOperatorDependencies(context.Background(), docker, time.Now(), func(string) ([]byte, error) {
				return []byte(`{"version":1,"dependencies":[` + tc.content + `]}`), tc.readErr
			})
			if err != nil || len(g.Edges) != tc.edges {
				t.Fatalf("unexpected catalog result: %+v (%v)", g, err)
			}
			if tc.status == "" {
				if len(g.Coverage) != 0 {
					t.Fatalf("opt-out should omit source coverage: %+v", g.Coverage)
				}
				return
			}
			if len(g.Coverage) != 1 || g.Coverage[0].Status != tc.status || strings.Contains(g.Coverage[0].Detail, "example private path") {
				t.Fatalf("unexpected source coverage: %+v", g.Coverage)
			}
		})
	}
}

func TestDecodeOperatorCatalogRejectsMalformedRulesAndBounds(t *testing.T) {
	const catalog = `{"version":1,"dependencies":[%s]}`
	for name, input := range map[string]string{
		"version":       `{"version":2,"dependencies":[]}`,
		"null":          `{"version":1,"dependencies":null}`,
		"missing list":  `{"version":1}`,
		"trailing JSON": `{"version":1,"dependencies":[]} []`,
		"invalid bytes": strings.Repeat(" ", maxOperatorCatalogBytes+1),
		"unknown field": strings.Replace(catalog, "%s", `{"from":"a","to":"b","relation":"requires","secret":"example"}`, 1),
		"duplicate key": strings.Replace(catalog, "%s", `{"from":"a","to":"b","relation":"requires","relation":"routes_to"}`, 1),
		"Unicode alias": `{"verſion":1,"dependencies":[]}`,
		"invalid name":  strings.Replace(catalog, "%s", `{"from":"a","to":"https://example.invalid","relation":"routes_to"}`, 1),
		"invalid kind":  strings.Replace(catalog, "%s", `{"from":"a","to":"b","relation":"connects"}`, 1),
		"self edge":     strings.Replace(catalog, "%s", `{"from":"a","to":"a","relation":"requires"}`, 1),
		"duplicates":    strings.Replace(catalog, "%s", `{"from":"a","to":"b","relation":"requires"},{"from":"a","to":"b","relation":"requires"}`, 1),
		"too many":      strings.Replace(catalog, "%s", strings.TrimSuffix(strings.Repeat(`{"from":"a","to":"b","relation":"requires"},`, maxOperatorDependencies+1), ","), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := decodeOperatorCatalog([]byte(input)); ok {
				t.Fatal("accepted invalid operator catalog")
			}
		})
	}
	var catalogObject struct {
		Version      int                  `json:"version"`
		Dependencies []operatorDependency `json:"dependencies"`
	}
	catalogObject.Version = 1
	for i := range maxOperatorDependencies {
		catalogObject.Dependencies = append(catalogObject.Dependencies, operatorDependency{From: "A", To: "B" + strconv.Itoa(i), Relation: "requires"})
	}
	raw, err := json.Marshal(catalogObject)
	if err != nil {
		t.Fatal(err)
	}
	if decoded, ok := decodeOperatorCatalog(raw); !ok || len(decoded.Dependencies) != maxOperatorDependencies {
		t.Fatalf("valid bounded catalog rejected: %d entries", len(decoded.Dependencies))
	}
}

func operatorCatalog(content string) func(string) ([]byte, error) {
	return func(string) ([]byte, error) { return []byte(content), nil }
}

func operatorDockerGraph() model.Graph {
	return model.Graph{
		Nodes: []model.Node{
			{ID: "consumer-id", Name: "consumer", Kind: "container"},
			{ID: "backend-id", Name: "backend", Kind: "container"},
			{ID: "proxy-id", Name: "proxy", Kind: "container"},
		},
		Coverage: []model.Coverage{{Source: "docker", Status: "complete"}},
	}
}
