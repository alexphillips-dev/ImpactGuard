package inventory

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	UnraidAPI            func(context.Context, model.Graph) (model.Graph, error)
	RefreshDocker        func(context.Context, model.Graph, []string) (model.Graph, error)
	RefreshLibvirt       func(context.Context, model.Graph, []string) (model.Graph, error)
}

// Scope selects sources invalidated by native event hints. A missing or stale
// cached source always falls back to its complete collection.
type Scope struct {
	Docker, Libvirt, Storage bool
	DockerIDs, LibvirtNames  []string
	DeferStorage             bool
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
	return CaptureScoped(ctx, dir, providers, captured, open, Scope{Docker: true, Libvirt: true, Storage: true})
}

// CaptureScoped assembles a new generation and keeps existing observations
// for unaffected sources. An existing plan can continue to pin its snapshot.
func CaptureScoped(ctx context.Context, dir string, providers Providers, captured time.Time, open stateFileOpener, scope Scope) (model.Graph, error) {
	previous, err := loadGeneration(open)
	if err != nil {
		return model.Graph{}, err
	}
	results := make(chan sourceResult, 2)
	type workload struct {
		name  string
		dirty bool
		ids   []string
		full  func(context.Context) (model.Graph, error)
		part  func(context.Context, model.Graph, []string) (model.Graph, error)
	}
	for _, item := range []workload{
		{"docker", scope.Docker, scope.DockerIDs, providers.Docker, providers.RefreshDocker},
		{"libvirt", scope.Libvirt, scope.LibvirtNames, providers.Libvirt, providers.RefreshLibvirt},
	} {
		go func() {
			cached, usable := currentSource(previous, item.name, item.name, captured)
			if usable && !item.dirty && len(item.ids) == 0 {
				results <- sourceResult{id: item.name, graph: cached}
				return
			}
			if usable && !item.dirty && item.part != nil && len(item.ids) > 0 {
				if g, err := item.part(ctx, cached, item.ids); err == nil && g.Validate() == nil &&
					hasCurrentCoverage(g, item.name) {
					// A targeted update must not extend the lifetime of the
					// complete identity/relationship census. Its new edges
					// retain their own independent observations.
					g.CollectedAt = cached.CollectedAt
					results <- sourceResult{id: item.name, graph: g}
					return
				}
			}
			g, err := item.full(ctx)
			results <- sourceResult{id: item.name, graph: g, err: err}
		}()
	}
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
	pathAliases := storagePathAliases(paths)
	paths = slices.DeleteFunc(paths, func(node model.Node) bool {
		if pathAliases[node.ID] == "" {
			return false
		}
		delete(currentPaths, node.ID)
		return true
	})
	storage, available := currentSource(previous, "storage", "unraid-storage", captured)
	if scope.DeferStorage {
		storage, err = model.Graph{}, errors.New("storage verification deferred during native activity")
	} else if scope.Storage || !available || !sameStoragePaths(storage, currentPaths) {
		storage, err = providers.Storage(ctx, paths)
	}
	stagedStorage := stage(previous, sourceResult{"storage", storage, err}, "unraid-storage", timestamp)
	if !stagedStorage.cache {
		carryRetainedStoragePaths(&stagedStorage.graph, currentPaths)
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
	if providers.UnraidAPI != nil {
		g.Normalize()
		mergeUnraidAPI(ctx, &g, providers.UnraidAPI)
	}
	reconcileIdentities(&g, pathAliases)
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

const maxScopedSourceAge = 5 * time.Minute

func currentSource(previous sourceGeneration, source, primary string, captured time.Time) (model.Graph, bool) {
	raw := previous.Sources[source]
	row := previous.visible[primary]
	if len(raw) == 0 || row.Stale || row.Status != "complete" {
		return model.Graph{}, false
	}
	when, err := time.Parse(time.RFC3339Nano, row.ObservedAt)
	if err != nil || captured.Before(when) || captured.Sub(when) >= maxScopedSourceAge {
		return model.Graph{}, false
	}
	g, err := graph.Decode(bytes.NewReader(raw))
	return g, err == nil && g.CollectedAt == row.ObservedAt && hasCurrentCoverage(g, primary)
}

func hasCurrentCoverage(g model.Graph, source string) bool {
	return slices.ContainsFunc(g.Coverage, func(row model.Coverage) bool {
		return row.Source == source && row.Status == "complete" && !row.Stale
	})
}

func sameStoragePaths(storage model.Graph, paths map[string]string) bool {
	var count int
	for _, node := range storage.Nodes {
		if node.Kind != "storage_path" {
			continue
		}
		count++
		if paths[node.ID] != node.Name {
			return false
		}
	}
	return count == len(paths)
}

func mergeUnraidAPI(ctx context.Context, g *model.Graph, collect func(context.Context, model.Graph) (model.Graph, error)) {
	extra, err := collect(ctx, *g)
	if err != nil || extra.SchemaVersion != "" && extra.Validate() != nil {
		g.Coverage = append(g.Coverage, model.Coverage{Source: "unraid-api", Status: "unavailable",
			Detail: "Unraid API status could not be read."})
		return
	}
	for _, row := range extra.Coverage {
		if row.Source == "unraid-api" {
			g.Coverage = append(g.Coverage, row)
		}
	}
	for _, observed := range extra.Nodes {
		i, found := slices.BinarySearchFunc(g.Nodes, observed.ID, func(node model.Node, id string) int {
			return strings.Compare(node.ID, id)
		})
		if !found || g.Nodes[i].Kind != observed.Kind || g.Nodes[i].Name != observed.Name {
			continue
		}
		node := &g.Nodes[i]
		for key, value := range observed.Attributes {
			if !strings.HasPrefix(key, "unraid_api_") || len(value) > 256 {
				continue
			}
			if node.Attributes == nil {
				node.Attributes = make(map[string]string)
			}
			if _, exists := node.Attributes[key]; !exists {
				node.Attributes[key] = value
			}
		}
	}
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
