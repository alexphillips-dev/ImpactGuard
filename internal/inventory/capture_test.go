package inventory

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCaptureRetainsLastCompleteSourceOnFailure(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	now := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	var failure atomic.Bool
	providers := Providers{
		Docker: func(context.Context) (model.Graph, error) {
			if failure.Load() {
				return model.Graph{}, errors.New("private error")
			}
			g := testSource("docker", now)
			g.Nodes = []model.Node{{ID: "path", Name: "/mnt/cache/appdata", Kind: "storage_path"}}
			return g, nil
		},
		Libvirt: func(context.Context) (model.Graph, error) {
			g := testSource("libvirt", now)
			if failure.Load() {
				g.Nodes = []model.Node{{ID: "vm", Name: "VM", Kind: "vm"}}
			}
			return g, nil
		},
		Storage: func(_ context.Context, paths []model.Node) (model.Graph, error) {
			g := testSource("unraid-storage", now)
			if len(paths) != 1 || paths[0].ID != "path" {
				return g, errors.New("storage did not receive the retained paths")
			}
			g.Nodes = []model.Node{{ID: "path", Name: "/mnt/cache/appdata", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "verified"}}}
			return g, nil
		},
	}
	first, err := Capture(ctx, dir, providers, now)
	if err != nil || len(first.Nodes) != 1 || first.Nodes[0].Attributes["storage_resolution"] != "verified" {
		t.Fatalf("initial snapshot: %+v, %v", first, err)
	}
	failure.Store(true)
	second, err := Capture(ctx, dir, providers, now.Add(time.Minute))
	if err != nil || len(second.Nodes) != 2 {
		t.Fatalf("partial snapshot: %+v, %v", second, err)
	}
	docker := second.Coverage[0]
	if docker.Source != "docker" || !docker.Stale || docker.Status != "partial" || docker.ObservedAt != now.Format(time.RFC3339) {
		t.Fatalf("previous evidence timestamp did not survive: %+v", docker)
	}
	cache, err := graph.FromFile(dir + "/docker.json")
	if err != nil || cache.Coverage[0].Status != "complete" || cache.Coverage[0].Stale {
		t.Fatalf("last complete cache was overwritten: %+v, %v", cache, err)
	}
}

func testSource(name string, now time.Time) model.Graph {
	return model.Graph{SchemaVersion: "1.0", Origin: name, CollectedAt: now.Format(time.RFC3339),
		Coverage: []model.Coverage{{Source: name, Status: "complete"}}}
}
