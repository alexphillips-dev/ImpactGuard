//go:build linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestStorageCaptureRequiresIdleMoverBeforeAndAfterInspection(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		wantReads           int
		wantSnapshot        bool
	}{
		{"idle", "idle", "idle", 1, true},
		{"already active", "active", "idle", 0, false},
		{"unreadable activity", "unknown", "idle", 0, false},
		{"starts during inspection", "idle", "active", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := tc.before
			storageReads := 0
			graph, err := captureStableStorage(context.Background(), []model.Node{{Name: "/mnt/user/example"}},
				func() hostevents.Mover { return hostevents.Mover{State: state} },
				func(_ context.Context, paths []model.Node) (model.Graph, error) {
					storageReads++
					state = tc.after
					return model.Graph{Nodes: paths}, nil
				})
			if storageReads != tc.wantReads || (err == nil) != tc.wantSnapshot || (len(graph.Nodes) == 1) != tc.wantSnapshot {
				t.Fatalf("storage reads=%d, nodes=%d, error=%v", storageReads, len(graph.Nodes), err)
			}
		})
	}
}

func TestSyntheticActivityPublishesScopedMoverAndManualTransitions(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Date(2026, time.December, 8, 18, 0, 0, 0, time.UTC)
	publish := func(at time.Time, health string) error {
		stamp := at.Format(time.RFC3339Nano)
		path := model.Node{ID: "pool:fixture", Name: "Fixture pool", Kind: "pool", Attributes: map[string]string{
			"storage_health": health, "storage_topology_observed_at": stamp,
		}}
		g := model.Graph{SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: stamp, Nodes: []model.Node{path},
			Coverage: []model.Coverage{{Source: "unraid-storage", Status: "complete", ObservedAt: stamp},
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: stamp}}}
		g.Normalize()
		raw, err := json.Marshal(g)
		if err != nil {
			return err
		}
		return inventory.WriteAtomic(dir, "snapshot.json", raw)
	}
	var moving atomic.Bool
	listener := make(chan func(hostevents.Event), 1)
	captures := make(chan inventory.Scope, 3)
	surfaces := make(chan string, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		observeHostActivity(ctx, dir, inventory.Providers{}, activityRuntime{
			observe: func(_ context.Context, emit func(hostevents.Event)) func() {
				listener <- emit
				return func() {}
			},
			mover: func() hostevents.Mover {
				if moving.Load() {
					return hostevents.Mover{State: "active", Phase: "tracking"}
				}
				return hostevents.Mover{State: "idle", Phase: "idle"}
			},
			mount: func() ([32]byte, bool) { return [32]byte{1}, true },
			refresh: func(_ context.Context, _ string, _ inventory.Providers, scope inventory.Scope) (int, string) {
				captures <- scope
				if publish(start, "healthy") != nil {
					return 503, ""
				}
				return 200, ""
			},
			surface: func(_ context.Context, name string, args ...string) {
				event := name
				if len(args) == 1 {
					event = args[0]
				}
				surfaces <- event
			},
			interval: 10 * time.Millisecond, settle: 15 * time.Millisecond,
		})
	}()
	emit := <-listener
	waitFor := func(check func(activityFile) bool) activityFile {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			latest := readActivity(dir)
			if check(latest) {
				return latest
			}
			if time.Now().After(deadline) {
				t.Fatal("activity did not reach the expected synthetic state")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	first := waitFor(func(status activityFile) bool { return status.UpdatedAt != "" })
	if first.PendingStorage || first.SnapshotID != "" {
		t.Fatal("watcher collected before a synthetic change")
	}
	moving.Store(true)
	emit(hostevents.Event{Kind: "mover"})
	waitFor(func(status activityFile) bool { return status.Mover == "active" && status.PendingStorage })
	select {
	case <-captures:
		t.Fatal("capture ran while Mover was active")
	default:
	}
	moving.Store(false)
	select {
	case scope := <-captures:
		if !scope.Storage || scope.Docker || scope.Libvirt {
			t.Fatalf("Mover transition was not storage-scoped: %+v", scope)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Mover completion did not trigger capture")
	}
	ready := waitFor(func(status activityFile) bool {
		return status.SnapshotID != "" && !status.Refreshing && !status.PendingStorage
	})
	if !slices.Contains(ready.Changes, "mover") {
		t.Fatalf("Mover hint missing: %+v", ready.Changes)
	}
	if err := publish(start.Add(time.Minute), "degraded"); err != nil {
		t.Fatal(err)
	}
	waitFor(func(status activityFile) bool {
		return status.SnapshotID != "" && status.SnapshotID != ready.SnapshotID
	})
	count := 0
	for len(surfaces) > 0 {
		if <-surfaces == "pool-degraded" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("manual verified degradation should send one opt-in hint, got %d", count)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("activity watcher did not stop")
	}
}
