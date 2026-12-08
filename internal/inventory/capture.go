package inventory

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type Providers struct {
	Docker  func(context.Context) (model.Graph, error)
	Libvirt func(context.Context) (model.Graph, error)
	Storage func(context.Context, []model.Node) (model.Graph, error)

	DockerTemplates      func(context.Context, model.Graph) (model.Graph, error)
	DockerEngine         func(context.Context, model.Graph) (model.Graph, error)
	OperatorDependencies func(context.Context, model.Graph) (model.Graph, error)
}

type sourceResult struct {
	id    string
	graph model.Graph
	err   error
}

type stagedSource struct {
	id    string
	graph model.Graph
	cache bool
}

// Capture assembles independent source snapshots. For a failing primary source,
// its last complete data survives with stale coverage. A newly observed partial
// inventory is retained only when there is no previous complete inventory. A
// share inventory failure permits fresh disk and path observations.
// The caller provides a verified private directory and serializes captures.
func Capture(ctx context.Context, dir string, providers Providers, captured time.Time, open stateFileOpener) (model.Graph, error) {
	previous, err := loadGeneration(open)
	if err != nil {
		return model.Graph{}, err
	}
	results := make(chan sourceResult, 2)
	go func() {
		g, err := providers.Docker(ctx)
		results <- sourceResult{"docker", g, err}
	}()
	go func() {
		g, err := providers.Libvirt(ctx)
		results <- sourceResult{"libvirt", g, err}
	}()
	timestamp := captured.UTC().Format(time.RFC3339Nano)
	first := make(map[string]stagedSource, 2)
	var freshDocker model.Graph
	for range 2 {
		src := <-results
		if src.id == "docker" && src.err == nil && src.graph.Validate() == nil {
			freshDocker = src.graph
		}
		first[src.id] = stage(previous, src, src.id, timestamp)
	}
	sources := []stagedSource{first["docker"], first["libvirt"]}
	dockerForLinks := freshDocker
	for _, row := range first["docker"].graph.Coverage {
		if row.Source == "docker" && row.Stale {
			// Metadata may still be collected, but no supplemental
			// links can reintroduce identities from a discarded inventory.
			dockerForLinks.Nodes, dockerForLinks.Edges = nil, nil
			break
		}
	}
	for _, supplement := range []struct {
		name    string
		collect func(context.Context, model.Graph) (model.Graph, error)
		docker  model.Graph
	}{
		{"docker-templates", providers.DockerTemplates, freshDocker},
		{"docker-engine", providers.DockerEngine, dockerForLinks},
		{"operator-dependencies", providers.OperatorDependencies, dockerForLinks},
	} {
		if supplement.collect == nil {
			continue
		}
		graph, err := supplement.collect(ctx, supplement.docker)
		extra := stage(sourceGeneration{}, sourceResult{supplement.name, graph, err}, supplement.name, timestamp)
		// Supplemental results can refer to the exact installed container
		// IDs for this generation. Retaining them would resurrect removed
		// containers or operator declarations.
		extra.cache = false
		sources = append(sources, extra)
	}
	var paths []model.Node
	currentPaths := map[string]string{}
	for _, src := range sources {
		for _, node := range src.graph.Nodes {
			if node.Kind == "storage_path" && currentPaths[node.ID] != node.Name {
				paths = append(paths, node)
				currentPaths[node.ID] = node.Name
			}
		}
	}
	storage, err := providers.Storage(ctx, paths)
	stagedStorage := stage(previous, sourceResult{"storage", storage, err}, "unraid-storage", timestamp)
	if !stagedStorage.cache {
		pruneOldStoragePaths(&stagedStorage.graph, currentPaths)
	}
	sources = append(sources, stagedStorage)
	if err := ctx.Err(); err != nil {
		return model.Graph{}, err
	}

	g := model.Graph{SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: timestamp}
	nodes := map[string]model.Node{}
	for _, src := range sources {
		for _, n := range src.graph.Nodes {
			old, exists := nodes[n.ID]
			if !exists {
				nodes[n.ID] = n
				continue
			}
			// Storage enriches the same path identity described by a workload.
			if old.Kind == n.Kind && old.Name == n.Name {
				attributes := make(map[string]string, len(old.Attributes)+len(n.Attributes))
				for k, v := range old.Attributes {
					attributes[k] = v
				}
				for k, v := range n.Attributes {
					if _, found := attributes[k]; !found {
						attributes[k] = v
					}
				}
				old.Attributes = attributes
				nodes[n.ID] = old
			} else {
				return model.Graph{}, errors.New("conflicting inventory identities")
			}
		}
		g.Edges = append(g.Edges, src.graph.Edges...)
		g.Coverage = append(g.Coverage, src.graph.Coverage...)
		g.Warnings = append(g.Warnings, src.graph.Warnings...)
	}
	for _, n := range nodes {
		g.Nodes = append(g.Nodes, n)
	}
	g.Normalize()
	if err := g.Validate(); err != nil {
		return model.Graph{}, errors.New("combined inventory validation failed")
	}
	if err := publishGeneration(g, previous, sources, func(name string, raw []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return WriteAtomic(dir, name, raw)
	}); err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return model.Graph{}, canceled
		}
		return model.Graph{}, err
	}
	return g, nil
}

func stage(previous sourceGeneration, src sourceResult, primary, timestamp string) stagedSource {
	valid := src.err == nil && src.graph.Validate() == nil
	if !valid {
		src.graph = model.Graph{SchemaVersion: "1.0", CollectedAt: timestamp, Origin: src.id,
			Coverage: []model.Coverage{{Source: primary, Status: "unavailable", Detail: "Collector unavailable. Check component state and permissions."}}}
	}
	src.graph.Normalize()
	complete := false
	shareInventoryComplete := true
	for i := range src.graph.Coverage {
		c := &src.graph.Coverage[i]
		if c.Status == "complete" || c.Status == "partial" {
			c.ObservedAt = src.graph.CollectedAt
		}
		if c.Source == primary && c.Status == "complete" {
			complete = true
		}
		if src.id == "storage" && c.Source == "unraid-shares" && c.Status != "complete" {
			shareInventoryComplete = false
		}
	}
	if complete && shareInventoryComplete {
		return stagedSource{src.id, src.graph, true}
	}
	var last model.Graph
	var cached bool
	if raw := previous.Sources[src.id]; len(raw) > 0 {
		decoded, err := graph.Decode(bytes.NewReader(raw))
		if err == nil {
			last, cached = decoded, true
		}
	}
	if src.id == "storage" && complete {
		if cached {
			retainShareInventory(&src.graph, last)
		}
		return stagedSource{src.id, src.graph, true}
	}
	if cached {
		current := make(map[string]model.Coverage, len(src.graph.Coverage))
		for _, c := range src.graph.Coverage {
			if c.Status != "complete" {
				current[c.Source] = c
			}
		}
		retained := make(map[string]bool, len(last.Coverage))
		for i := range last.Coverage {
			c := &last.Coverage[i]
			retained[c.Source] = true
			c.Stale = true
			c.Reason = ""
			attempted, failed := current[c.Source]
			if failed {
				c.Reason = attempted.Reason
			}
			if c.Source == primary || failed {
				c.Status = "partial"
				c.Detail = "Latest collection was incomplete. Showing the last complete observation."
			}
		}
		for _, attempted := range src.graph.Coverage {
			if !retained[attempted.Source] && attempted.Status != "complete" {
				last.Coverage = append(last.Coverage, attempted)
			}
		}
		return stagedSource{src.id, last, false}
	}
	return stagedSource{src.id, src.graph, false}
}

// A failed share listing does not invalidate disk state or path probes.
// Retain only last-known share inventory. Physical backing comes from the
// current probes, which have not used those retained share settings.
func retainShareInventory(current *model.Graph, last model.Graph) {
	const source = "unraid-shares"
	row := slices.IndexFunc(last.Coverage, func(c model.Coverage) bool {
		return c.Source == source && (c.Status == "complete" || c.Stale)
	})
	latest := slices.IndexFunc(current.Coverage, func(c model.Coverage) bool {
		return c.Source == source && c.Status != "complete"
	})
	if row < 0 || latest < 0 {
		return
	}
	coverage := last.Coverage[row]
	coverage.Stale, coverage.Status = true, "partial"
	coverage.Reason = current.Coverage[latest].Reason
	coverage.Detail = "Latest collection was incomplete. Showing the last complete observation."
	current.Coverage[latest] = coverage

	positions := make(map[string]int, len(current.Nodes))
	for i, node := range current.Nodes {
		positions[node.ID] = i
	}
	for _, node := range last.Nodes {
		if node.Kind != "share" || node.Attributes["inventory"] != "listed" {
			continue
		}
		if i, exists := positions[node.ID]; !exists {
			current.Nodes = append(current.Nodes, node)
		} else if live := current.Nodes[i]; live.Kind == node.Kind && live.Name == node.Name && live.Attributes["inventory"] == "reference_only" {
			current.Nodes[i] = node
		}
	}
	current.Normalize()
}

func pruneOldStoragePaths(storage *model.Graph, current map[string]string) {
	removed := make(map[string]bool)
	storage.Nodes = slices.DeleteFunc(storage.Nodes, func(node model.Node) bool {
		if node.Kind == "storage_path" && current[node.ID] != node.Name {
			removed[node.ID] = true
			return true
		}
		return false
	})
	storage.Edges = slices.DeleteFunc(storage.Edges, func(edge model.Edge) bool {
		return removed[edge.From] || removed[edge.To]
	})
	virtual := slices.ContainsFunc(storage.Nodes, func(node model.Node) bool {
		return node.Kind == "storage_path" && node.Attributes["storage_resolution"] == "virtual_share"
	})
	if !virtual {
		storage.Warnings = slices.DeleteFunc(storage.Warnings, func(warning string) bool {
			return warning == model.VirtualShareBackingWarning
		})
	}
}

// WriteAtomic publishes a private file in a previously verified directory.
func WriteAtomic(dir, name string, data []byte) error {
	temp, err := os.CreateTemp(dir, ".capture-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.Write(data); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(dir, name))
}
