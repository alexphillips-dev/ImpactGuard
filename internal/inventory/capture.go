package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type Providers struct {
	Docker  func(context.Context) (model.Graph, error)
	Libvirt func(context.Context) (model.Graph, error)
	Storage func(context.Context, []model.Node) (model.Graph, error)
}

type sourceResult struct {
	id    string
	graph model.Graph
	err   error
}

type stagedSource struct {
	id       string
	graph    model.Graph
	complete bool
}

// Capture assembles independent source snapshots. For a failing primary source,
// its last complete data survives with stale coverage. A newly observed partial
// inventory is retained only when there is no previous complete inventory.
func Capture(ctx context.Context, dir string, providers Providers, captured time.Time) (model.Graph, error) {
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
	for range 2 {
		src := <-results
		first[src.id] = stage(dir, src, src.id, timestamp)
	}
	sources := []stagedSource{first["docker"], first["libvirt"]}
	var paths []model.Node
	for _, src := range sources {
		for _, node := range src.graph.Nodes {
			if node.Kind == "storage_path" {
				paths = append(paths, node)
			}
		}
	}
	storage, err := providers.Storage(ctx, paths)
	sources = append(sources, stage(dir, sourceResult{"storage", storage, err}, "unraid-storage", timestamp))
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
	for _, src := range sources {
		if src.complete {
			if err := writeGraph(dir, src.id+".json", src.graph); err != nil {
				return model.Graph{}, errors.New("unable to save source inventory")
			}
		}
	}
	if err := writeGraph(dir, "snapshot.json", g); err != nil {
		return model.Graph{}, errors.New("unable to publish inventory snapshot")
	}
	return g, nil
}

func stage(dir string, src sourceResult, primary, timestamp string) stagedSource {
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
	last, err := graph.FromFile(filepath.Join(dir, src.id+".json"))
	if err == nil {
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

func writeGraph(dir, name string, g model.Graph) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	if len(raw) > graph.MaxBytes {
		return errors.New("inventory exceeds snapshot size limit")
	}
	return WriteAtomic(dir, name, raw)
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
