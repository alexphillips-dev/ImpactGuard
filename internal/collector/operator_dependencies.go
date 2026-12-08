package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	operatorDependenciesSource = "operator-dependencies"
	operatorDependenciesDir    = "/boot/config/plugins/impactguard"
	operatorDependenciesFile   = "dependencies.json"
	maxOperatorCatalogBytes    = 64 << 10
	maxOperatorDependencies    = 256
)

var operatorContainerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)

type operatorDependency struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"`
}

type operatorCatalogConfig struct {
	Version      int                  `json:"version"`
	Dependencies []operatorDependency `json:"dependencies"`
	Caddy        *operatorCaddyConfig `json:"caddy,omitempty"`
}

// CollectOperatorDependencies reads an optional operator-managed catalog and
// any reviewed Caddy route file named by it in the ImpactGuard boot-config
// directory. It uses only the current Docker graph to resolve names.
func CollectOperatorDependencies(ctx context.Context, docker model.Graph) (model.Graph, error) {
	return collectOperatorDependencies(ctx, docker, time.Now(), func(name string) ([]byte, error) {
		return readOperatorDependencyFile(operatorDependenciesDir, name)
	})
}

func collectOperatorDependencies(ctx context.Context, docker model.Graph, now time.Time, read func(string) ([]byte, error)) (model.Graph, error) {
	if err := ctx.Err(); err != nil {
		return model.Graph{}, err
	}
	when := now.UTC().Format(time.RFC3339Nano)
	g := model.Graph{
		SchemaVersion: "1.0", CollectedAt: when, Origin: operatorDependenciesSource,
	}
	finish := func(status, detail string) (model.Graph, error) {
		g.Coverage = []model.Coverage{{Source: operatorDependenciesSource, Status: status, Detail: detail, ObservedAt: when}}
		g.Normalize()
		return g, g.Validate()
	}
	data, err := read(operatorDependenciesFile)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return model.Graph{}, ctxErr
	}
	if errors.Is(err, fs.ErrNotExist) {
		g.Normalize()
		return g, nil
	}
	if err != nil {
		return finish("unavailable", "The operator dependency catalog could not be read.")
	}
	catalog, ok := decodeOperatorCatalog(data)
	if !ok {
		return finish("unavailable", "The operator dependency catalog is invalid.")
	}
	if (len(catalog.Dependencies) != 0 || catalog.Caddy != nil) && !canMatchOperatorDependencies(docker) {
		return finish("partial", "No operator dependencies could be matched because current Docker inventory was unavailable.")
	}

	names := make(map[string]model.Node)
	for _, n := range docker.Nodes {
		if n.Kind != "container" {
			continue
		}
		if _, duplicate := names[n.Name]; duplicate {
			names[n.Name] = model.Node{}
			continue
		}
		names[n.Name] = model.Node{ID: n.ID, Kind: n.Kind, Name: n.Name}
	}
	nodes := make(map[string]model.Node)
	add := func(from, to model.Node, relation, source, detail string) {
		nodes[from.ID], nodes[to.ID] = from, to
		g.Edges = append(g.Edges, model.Edge{
			From: from.ID, To: to.ID, Relation: relation, Confidence: "inferred",
			Evidence: []model.Evidence{{Source: source, Detail: detail, ObservedAt: when}},
		})
	}
	unmatched := false
	for _, rule := range catalog.Dependencies {
		from, to := names[rule.From], names[rule.To]
		if from.ID == "" || to.ID == "" || from.ID == to.ID {
			unmatched = true
			continue
		}
		detail := "The operator declared this application dependency."
		if rule.Relation == "routes_to" {
			detail = "The operator declared this proxy route."
		}
		add(from, to, rule.Relation, "Operator declaration", detail)
	}
	caddyUnreadable, caddyUnmatched := false, false
	if caddy := catalog.Caddy; caddy != nil {
		caddyData, err := read(caddy.File)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return model.Graph{}, ctxErr
		}
		hosts, unsupported, valid := parseCaddyUpstreams(caddyData)
		caddyUnreadable = err != nil || !valid
		if !caddyUnreadable {
			from := names[caddy.Container]
			targets, unresolved := matchCaddyUpstreams(docker, from, hosts, names)
			caddyUnmatched = unsupported || unresolved
			for _, to := range targets {
				add(from, to, "routes_to", "Caddy route configuration", "An explicit Caddy upstream matches a named container on the same Docker network.")
			}
		}
	}
	for _, n := range nodes {
		g.Nodes = append(g.Nodes, n)
	}
	switch {
	case caddyUnreadable:
		return finish("partial", "The Caddy route configuration could not be read.")
	case caddyUnmatched:
		return finish("partial", "Some Caddy upstreams could not be matched to uniquely named containers on a shared Docker network.")
	case unmatched:
		return finish("partial", "Some operator dependencies could not be matched to uniquely named installed containers.")
	case catalog.Caddy != nil:
		return finish("complete", "The operator dependency catalog and Caddy route configuration were read.")
	}
	return finish("complete", "The operator dependency catalog was read.")
}

func canMatchOperatorDependencies(docker model.Graph) bool {
	complete := false
	for _, c := range docker.Coverage {
		if c.Source == "docker" {
			if c.Status != "complete" || c.Stale {
				return false
			}
			complete = true
		}
	}
	return complete
}

func decodeOperatorCatalog(data []byte) (operatorCatalogConfig, bool) {
	if len(data) > maxOperatorCatalogBytes || graph.CheckDocument(data) != nil {
		return operatorCatalogConfig{}, false
	}
	var catalog operatorCatalogConfig
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&catalog); err != nil || catalog.Version != 1 || catalog.Dependencies == nil || len(catalog.Dependencies) > maxOperatorDependencies {
		return operatorCatalogConfig{}, false
	}
	if catalog.Caddy != nil && !catalog.Caddy.valid() {
		return operatorCatalogConfig{}, false
	}
	seen := map[operatorDependency]struct{}{}
	for _, rule := range catalog.Dependencies {
		if !operatorContainerName.MatchString(rule.From) || !operatorContainerName.MatchString(rule.To) || rule.From == rule.To ||
			(rule.Relation != "requires" && rule.Relation != "routes_to") {
			return operatorCatalogConfig{}, false
		}
		if _, duplicate := seen[rule]; duplicate {
			return operatorCatalogConfig{}, false
		}
		seen[rule] = struct{}{}
	}
	return catalog, true
}
