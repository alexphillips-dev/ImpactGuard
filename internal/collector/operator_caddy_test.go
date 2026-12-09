package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const caddyCatalogFixture = `{
  "version": 1,
  "dependencies": [{"from":"consumer","to":"backend","relation":"requires"}],
  "caddy": {"container":"proxy","file":"example-routes.json"}
}`

const caddyRouteFixture = `{
  "admin": {"listen":"example-private-address"},
  "apps": {"http": {"servers": {"private-server": {"routes": [{
    "match":[{"host":["example-private-site.invalid"]}],
    "handle":[{"handler":"subroute","routes":[{"handle":[
      {"handler":"reverse_proxy","upstreams":[{"dial":"consumer:80"},{"dial":"consumer:8080"}],
       "headers":{"request":{"set":{"Authorization":["example-private-value"]}}}}
    ]}]}]
  }]}}}}
}`

func TestCollectOperatorCaddyReadsExplicitConfigAndOnlyMatchesLocalUpstreams(t *testing.T) {
	const networkID = "docker-network:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, tc := range []struct {
		name    string
		docker  func(*model.Graph)
		config  string
		readErr error
		status  string
		edges   int
	}{
		{name: "nested and repeated upstream", config: caddyRouteFixture, status: "complete", edges: 2},
		{name: "uppercase DNS label", config: strings.ReplaceAll(caddyRouteFixture, "consumer:", "CONSUMER:"), status: "complete", edges: 2},
		{name: "absolute single-label DNS name", config: strings.ReplaceAll(caddyRouteFixture, "consumer:", "consumer.:"), status: "complete", edges: 2},
		{name: "absolute localhost remains external to inventory", config: strings.ReplaceAll(caddyRouteFixture, "consumer:", "LOCALHOST.:"), status: "partial", edges: 1},
		{name: "missing file keeps manual dependency", readErr: fs.ErrNotExist, status: "partial", edges: 1},
		{name: "malformed route keeps manual dependency", config: `{"apps":{"http":{}}}`, status: "partial", edges: 1},
		{name: "unsupported endpoint keeps other routes", config: strings.Replace(caddyRouteFixture, "consumer:8080", "{http.request.host}:80", 1), status: "partial", edges: 2},
		{name: "external host", config: strings.ReplaceAll(caddyRouteFixture, "consumer:", "remote.example.invalid:"), status: "partial", edges: 1},
		{name: "inactive endpoint", config: caddyRouteFixture, status: "partial", edges: 1, docker: func(g *model.Graph) {
			g.Edges[1].Relation = "configured_for"
		}},
		{name: "different network", config: caddyRouteFixture, status: "partial", edges: 1, docker: func(g *model.Graph) {
			g.Edges = g.Edges[:1]
		}},
		{name: "default bridge", config: caddyRouteFixture, status: "partial", edges: 1, docker: func(g *model.Graph) {
			g.Nodes[3].Name = "bridge"
		}},
		{name: "multiple proxy networks", config: caddyRouteFixture, status: "partial", edges: 1, docker: func(g *model.Graph) {
			second := "docker-network:" + strings.Repeat("b", 64)
			g.Nodes = append(g.Nodes, model.Node{ID: second, Kind: "network", Name: "other", Attributes: map[string]string{"namespace": "docker"}})
			g.Edges = append(g.Edges, model.Edge{From: "proxy-id", To: second, Relation: "attached_to", Confidence: "observed"})
		}},
		{name: "case collision", config: strings.ReplaceAll(caddyRouteFixture, "consumer:", "CONSUMER.:"), status: "partial", edges: 1, docker: func(g *model.Graph) {
			g.Nodes = append(g.Nodes, model.Node{ID: "alternate", Kind: "container", Name: "Consumer"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docker := operatorDockerGraph()
			docker.Nodes = append(docker.Nodes, model.Node{ID: networkID, Kind: "network", Name: "applications", Attributes: map[string]string{"namespace": "docker"}})
			docker.Edges = []model.Edge{
				{From: "proxy-id", To: networkID, Relation: "attached_to", Confidence: "observed"},
				{From: "consumer-id", To: networkID, Relation: "attached_to", Confidence: "observed"},
			}
			if tc.docker != nil {
				tc.docker(&docker)
			}
			var opened []string
			read := func(name string) ([]byte, error) {
				opened = append(opened, name)
				switch name {
				case operatorDependenciesFile:
					return []byte(caddyCatalogFixture), nil
				case "example-routes.json":
					return []byte(tc.config), tc.readErr
				default:
					return nil, errors.New("read of unapproved file")
				}
			}
			g, err := collectOperatorDependencies(context.Background(), docker, time.Now(), read)
			if err != nil || len(g.Edges) != tc.edges || g.Coverage[0].Status != tc.status || !slices.Equal(opened, []string{operatorDependenciesFile, "example-routes.json"}) {
				t.Fatalf("unexpected config result: %+v (%v) %v", g, err, opened)
			}
			if tc.edges == 2 {
				edge := g.Edges[1]
				if edge.From != "proxy-id" || edge.To != "consumer-id" || edge.Relation != "routes_to" || edge.Confidence != "inferred" || edge.Evidence[0].Source != "Caddy route configuration" {
					t.Fatalf("unexpected route edge: %+v", edge)
				}
			}
			raw, err := json.Marshal(g)
			if err != nil || strings.Contains(string(raw), "example-private") || strings.Contains(string(raw), "example-routes.json") || strings.Contains(string(raw), "private-server") || strings.Contains(string(raw), "consumer:80") {
				t.Fatal("Caddy configuration details entered the graph")
			}
		})
	}
}

func TestCaddyDNSNormalizationPreservesExactManualCatalogNames(t *testing.T) {
	docker := operatorDockerGraph()
	for i := range docker.Nodes {
		if docker.Nodes[i].ID == "consumer-id" {
			docker.Nodes[i].Name = "Consumer"
		}
	}
	const network = "docker-network:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	docker.Nodes = append(docker.Nodes, model.Node{ID: network, Kind: "network", Name: "applications", Attributes: map[string]string{"namespace": "docker"}})
	docker.Edges = []model.Edge{
		{From: "proxy-id", To: network, Relation: "attached_to", Confidence: "observed"},
		{From: "consumer-id", To: network, Relation: "attached_to", Confidence: "observed"},
	}
	g, err := collectOperatorDependencies(context.Background(), docker, time.Now(), func(name string) ([]byte, error) {
		if name == operatorDependenciesFile {
			return []byte(caddyCatalogFixture), nil
		}
		return []byte(caddyRouteFixture), nil
	})
	if err != nil || len(g.Edges) != 1 || g.Coverage[0].Status != "partial" ||
		g.Edges[0].Relation != "routes_to" || g.Edges[0].To != "consumer-id" {
		t.Fatalf("Caddy DNS normalization changed a manual catalog reference: %+v, %v", g, err)
	}
}

func TestOperatorCaddyConfigBoundsAndRejectsUnsafeFileNames(t *testing.T) {
	for _, name := range []string{"/boot/misc.json", "../misc.json", "private/subfile.json", "private\\subfile.json", "dependencies.json", ".hidden.json", "example.yaml"} {
		config := strings.Replace(caddyCatalogFixture, "example-routes.json", strings.ReplaceAll(name, "\\", "\\\\"), 1)
		if _, ok := decodeOperatorCatalog([]byte(config)); ok {
			t.Fatalf("accepted unsafe Caddy filename %q", name)
		}
	}
	deepRoute := `[{"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"consumer:80"}]}]}]`
	for range maxCaddyRouteDepth + 1 {
		deepRoute = `[{"handle":[{"handler":"subroute","routes":` + deepRoute + `}]}]`
	}
	for _, config := range []string{
		strings.Repeat(" ", maxOperatorCatalogBytes+1),
		`{"apps":{"http":{"servers":{"s":{"routes":` + deepRoute + `}}}}}`,
		`{"apps":{"http":{"servers":null}}}`,
		strings.Replace(caddyRouteFixture, `"dial":"consumer:80"`, `"dial":"consumer:80","DIAL":"other:80"`, 1),
		strings.Replace(caddyRouteFixture, `"dial":"consumer:80"`, `"dial":"consumer:80","dial":"other:80"`, 1),
	} {
		if _, _, valid := parseCaddyUpstreams([]byte(config)); valid {
			t.Fatal("accepted malformed or oversized Caddy configuration")
		}
	}
	const dynamic = `{"apps":{"http":{"servers":{"s":{"routes":[{"handle":[
	  {"handler":"reverse_proxy","dynamic_upstreams":{"source":"a","name":"ignored"},"upstreams":[{"dial":"consumer:80"}]},
	  {"handler":"third_party","routes":[{"handle":[{"handler":"reverse_proxy","upstreams":[{"dial":"consumer:81"}]}]}]}
	]}]}}}}}`
	if hosts, unsupported, valid := parseCaddyUpstreams([]byte(dynamic)); len(hosts) != 0 || !unsupported || !valid {
		t.Fatalf("expected no recognized host from dynamic and nonstandard routes: %v %t %t", hosts, unsupported, valid)
	}
	nonASCII := strings.ReplaceAll(caddyRouteFixture, "consumer:", "Konsumer:")
	if hosts, unsupported, valid := parseCaddyUpstreams([]byte(nonASCII)); len(hosts) != 0 || !unsupported || !valid {
		t.Fatalf("DNS normalization accepted a non-ASCII label: %v %t %t", hosts, unsupported, valid)
	}
}
