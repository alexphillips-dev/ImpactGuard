package inventory

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestScopedCaptureRetainsUntouchedSourceTimes(t *testing.T) {
	dir := t.TempDir()
	open := fixtureOpener(dir)
	ctx := context.Background()
	begin := time.Date(2026, time.December, 8, 18, 0, 0, 0, time.UTC)
	now := begin
	pathName := "/mnt/user/test-share"
	var dockerCalls, vmCalls, storageCalls, targeted atomic.Int32
	path := func() model.Node { return model.Node{ID: "path", Kind: "storage_path", Name: pathName} }
	providers := Providers{
		Docker: func(context.Context) (model.Graph, error) {
			dockerCalls.Add(1)
			g := testSource("docker", now)
			g.Nodes = []model.Node{path()}
			return g, nil
		},
		Libvirt: func(context.Context) (model.Graph, error) {
			vmCalls.Add(1)
			return testSource("libvirt", now), nil
		},
		Storage: func(_ context.Context, paths []model.Node) (model.Graph, error) {
			storageCalls.Add(1)
			g := testSource("unraid-storage", now)
			g.Nodes = paths
			return g, nil
		},
		RefreshDocker: func(_ context.Context, cached model.Graph, ids []string) (model.Graph, error) {
			targeted.Add(1)
			if !slices.Equal(ids, []string{"fixture"}) {
				return model.Graph{}, errors.New("targeted fixture was not passed through")
			}
			cached.CollectedAt = now.Format(time.RFC3339Nano)
			cached.Nodes = []model.Node{path()}
			return cached, nil
		},
	}
	if _, err := Capture(ctx, dir, providers, now, open); err != nil {
		t.Fatal(err)
	}
	now = begin.Add(30 * time.Second)
	storage, err := CaptureScoped(ctx, dir, providers, now, open, Scope{Storage: true})
	if err != nil || dockerCalls.Load() != 1 || vmCalls.Load() != 1 || storageCalls.Load() != 2 {
		t.Fatalf("Mover refresh should use only storage collection: %v (%d, %d, %d)",
			err, dockerCalls.Load(), vmCalls.Load(), storageCalls.Load())
	}
	for _, row := range storage.Coverage {
		if row.Source != "unraid-storage" && (row.ObservedAt != begin.Format(time.RFC3339Nano) || row.Stale) {
			t.Fatalf("source timestamp changed without observation: %+v", row)
		}
	}
	now = begin.Add(time.Minute)
	if _, err := CaptureScoped(ctx, dir, providers, now, open, Scope{DockerIDs: []string{"fixture"}}); err != nil ||
		targeted.Load() != 1 || dockerCalls.Load() != 1 || vmCalls.Load() != 1 || storageCalls.Load() != 2 {
		t.Fatalf("workload-only update should preserve file proof: %v", err)
	}
	pathName = "/mnt/user/new-test-share"
	now = begin.Add(90 * time.Second)
	if _, err := CaptureScoped(ctx, dir, providers, now, open, Scope{DockerIDs: []string{"fixture"}}); err != nil ||
		targeted.Load() != 2 || storageCalls.Load() != 3 {
		t.Fatalf("changed storage roots require a fresh storage capture: %v", err)
	}
	now = begin.Add(5*time.Minute + 15*time.Second)
	if _, err := CaptureScoped(ctx, dir, providers, now, open, Scope{}); err != nil ||
		dockerCalls.Load() != 2 || vmCalls.Load() != 2 || storageCalls.Load() != 3 {
		t.Fatalf("expired independent observations must refresh: %v", err)
	}
	now = begin.Add(7 * time.Minute)
	if _, err := CaptureScoped(ctx, dir, providers, now, open, Scope{}); err != nil ||
		dockerCalls.Load() != 2 || vmCalls.Load() != 2 || storageCalls.Load() != 4 {
		t.Fatalf("storage should retain its own observation expiry: %v", err)
	}
	now = begin.Add(7*time.Minute + 15*time.Second)
	deferred, err := CaptureScoped(ctx, dir, providers, now, open, Scope{DeferStorage: true})
	if err != nil || storageCalls.Load() != 4 || !slices.ContainsFunc(deferred.Coverage, func(row model.Coverage) bool {
		return row.Source == "unraid-storage" && row.Stale
	}) {
		t.Fatalf("deferred storage must mark matching cached observations stale: %v", err)
	}
}
