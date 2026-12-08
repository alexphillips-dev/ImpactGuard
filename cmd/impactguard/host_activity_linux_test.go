//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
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
	captures := make(chan nativeCaptureRequest, 3)
	surfaces := make(chan string, 8)
	readyStatus := make(chan activityFile, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = observeHostActivity(ctx, dir, activityRuntime{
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
			ready: func() error {
				readyStatus <- readActivity(dir)
				return nil
			},
			refresh: func(_ context.Context, request nativeCaptureRequest) int {
				captures <- request
				if publish(start, "healthy") != nil {
					return 503
				}
				return 200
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
	select {
	case status := <-readyStatus:
		if status.Watcher != "active" || status.UpdatedAt == "" {
			t.Fatalf("watcher signalled before publishing its initial heartbeat: %+v", status)
		}
	case <-time.After(time.Second):
		t.Fatal("watcher did not acknowledge readiness")
	}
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
		if !scope.Storage || scope.Docker || scope.Libvirt || scope.Trigger != "watcher" || !slices.Contains(scope.Events, "mover") {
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

func TestWatcherLaunchRequiresReadiness(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		timeout      time.Duration
		ready        bool
	}{
		{"ready", "printf R >&3", time.Second, true},
		{"early exit", "exit 1", time.Second, false},
		{"unexpected acknowledgement", "printf X >&3", time.Second, false},
		{"timeout", "exec sleep 10", 100 * time.Millisecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := time.Now()
			err := startWatcherProcess(writeProcessFixture(t, tc.script), tc.timeout)
			if (err == nil) != tc.ready || time.Since(started) > tc.timeout+time.Second {
				t.Fatalf("launcher returned %v after %s", err, time.Since(started))
			}
		})
	}
}

func TestWatcherDoesNotSignalReadinessWhenInitialStatusCannotPublish(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	err := observeHostActivity(context.Background(), dir, activityRuntime{
		observe: func(context.Context, func(hostevents.Event)) func() { return func() {} },
		mover:   func() hostevents.Mover { return hostevents.Mover{State: "idle"} },
		mount:   func() ([32]byte, bool) { return [32]byte{}, false },
		ready: func() error {
			t.Fatal("watcher acknowledged readiness without a valid status file")
			return nil
		},
		interval: time.Second,
	})
	if err == nil {
		t.Fatal("watcher launch succeeded without a status file")
	}
}

func TestWatcherReadinessFailureStopsSubprocesses(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "event-stream.lock")
	started := filepath.Join(dir, "subprocess-started")
	script := fmt.Sprintf("(exec 9>>%q; flock -xn 9; touch %q; exec sleep 30) &\nwait\n", lockPath, started)
	if err := startWatcherProcess(writeProcessFixture(t, script), 750*time.Millisecond); err == nil {
		t.Fatal("watcher started without acknowledgement")
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatalf("fixture subprocess did not start: %v", err)
	}
	lock, err := os.Open(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	waitForCaptureProcess(t, func() bool {
		return syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	})
}
