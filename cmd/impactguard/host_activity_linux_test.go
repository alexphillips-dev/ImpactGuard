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
			graph, _, err := captureStableStorage(context.Background(), []model.Node{{Name: "/mnt/user/example"}},
				func() storageMountGeneration { return storageMountGeneration{Digest: "stable"} },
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

func TestStorageCaptureRejectsUnknownOrChangedMountGeneration(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		called              bool
	}{
		{"unreadable at start", "", "available", false},
		{"unreadable at end", "available", "", true},
		{"remounted during collection", "before", "after", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			digest := tc.before
			var called bool
			graph, receipt, err := captureStableStorage(context.Background(), nil,
				func() storageMountGeneration { return storageMountGeneration{Digest: digest} },
				func() hostevents.Mover { return hostevents.Mover{State: "idle"} },
				func(context.Context, []model.Node) (model.Graph, error) {
					called, digest = true, tc.after
					return model.Graph{CollectedAt: activityTime()}, nil
				})
			if called != tc.called || err != errStorageChanging || graph.CollectedAt != "" || receipt.ObservedAt != "" {
				t.Fatalf("stale storage escaped a generation fence: %v %v", called, err)
			}
		})
	}
}

func TestStorageReceiptRequiresFreshWatcherForTheOpenedSnapshot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := inventory.WriteAtomic(dir, "snapshot.json", []byte("old")); err != nil {
		t.Fatal(err)
	}
	first, err := os.Open(filepath.Join(dir, "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	firstInfo, err := first.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := inventory.WriteAtomic(dir, "snapshot.json", []byte("new")); err != nil {
		t.Fatal(err)
	}
	secondInfo, err := os.Stat(filepath.Join(dir, "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	observed := now.Add(-time.Minute).Format(time.RFC3339Nano)
	mount := storageMountGeneration{Digest: "stable", Marker: "last mount event"}
	watcher := activityFile{activityStatus: activityStatus{
		Watcher: "active", SnapshotID: fmt.Sprintf("%064x", 1), UpdatedAt: now.Format(time.RFC3339Nano), Mover: "idle",
	}, MountDigest: mount.Digest, MountMarker: mount.Marker, StorageObservedAt: observed, StorageSnapshot: activityIdentity(firstInfo)}
	proof := storageObservation{ObservedAt: observed, Mount: mount}
	check := func(latest activityFile, receipt storageObservation, file os.FileInfo, live storageMountGeneration) bool {
		return storageInTransition(latest, receipt, activityIdentity(file), hostevents.Mover{State: "idle"}, live, now)
	}
	if check(watcher, proof, firstInfo, mount) {
		t.Fatal("fresh exact storage receipt was not accepted")
	}
	if !check(watcher, proof, secondInfo, mount) || !check(watcher, storageObservation{}, firstInfo, mount) ||
		!check(watcher, proof, firstInfo, storageMountGeneration{Digest: mount.Digest, Marker: "new mount event"}) {
		t.Fatal("snapshot replacement, absent receipt, or changed mount was accepted")
	}
	committedWhileWatcherWasIdle := storageObservation{ObservedAt: now.Add(-time.Second).Format(time.RFC3339Nano),
		Mount: mount, Snapshot: activityIdentity(secondInfo)}
	if check(watcher, committedWhileWatcherWasIdle, secondInfo, mount) {
		t.Fatal("foreground capture could not use a newer receipt before the idle watcher sampled the exact committed file")
	}
	if !check(watcher, committedWhileWatcherWasIdle, firstInfo, mount) ||
		!check(watcher, committedWhileWatcherWasIdle, secondInfo, storageMountGeneration{Digest: mount.Digest, Marker: "later"}) {
		t.Fatal("a foreground receipt verified the wrong snapshot or mount")
	}
	pending := watcher
	pending.PendingStorage = true
	activeMover := watcher
	activeMover.Mover = "active"
	if !check(pending, committedWhileWatcherWasIdle, secondInfo, mount) || !check(activeMover, committedWhileWatcherWasIdle, secondInfo, mount) ||
		!storageInTransition(watcher, committedWhileWatcherWasIdle, activityIdentity(secondInfo), hostevents.Mover{State: "active"}, mount, now) {
		t.Fatal("a foreground receipt bypassed pending storage or Mover activity")
	}
	for _, invalid := range []string{observed, now.Add(-time.Minute).Format(time.RFC3339Nano), now.Add(time.Second).Format(time.RFC3339Nano), "malformed"} {
		badReceipt := committedWhileWatcherWasIdle
		badReceipt.ObservedAt = invalid
		if !check(watcher, badReceipt, secondInfo, mount) {
			t.Fatal("a foreground capture accepted stale or invalid receipt time")
		}
	}
	for _, modify := range []func(*activityFile){
		func(w *activityFile) { w.Watcher = "unavailable" },
		func(w *activityFile) { w.UpdatedAt = "" },
		func(w *activityFile) { w.UpdatedAt = now.Add(-time.Minute).Format(time.RFC3339Nano) },
		func(w *activityFile) { w.MountDigest = "" },
		func(w *activityFile) { w.StorageObservedAt = now.Format(time.RFC3339Nano) },
	} {
		copy := watcher
		modify(&copy)
		if !check(copy, proof, firstInfo, mount) {
			t.Fatalf("incomplete watcher opened the storage gate: %+v", copy)
		}
	}
}

func TestStorageMountGenerationFailsClosedOnBadOrChangingMarker(t *testing.T) {
	dir := t.TempDir()
	readMount := func() ([32]byte, bool) { return [32]byte{1}, true }
	if result := readStorageMountGeneration(dir, readMount); result.Digest == "" {
		t.Fatal("missing optional marker disabled host mount generation")
	}
	if err := inventory.WriteAtomic(dir, hostMountMarker, []byte("invalid")); err != nil {
		t.Fatal(err)
	}
	if result := readStorageMountGeneration(dir, readMount); result.Digest != "" {
		t.Fatal("bad marker was treated as absent")
	}
	if err := inventory.WriteAtomic(dir, hostMountMarker, []byte(time.Unix(1, 0).UTC().Format(time.RFC3339Nano))); err != nil {
		t.Fatal(err)
	}
	if result := readStorageMountGeneration(dir, func() ([32]byte, bool) {
		if err := inventory.WriteAtomic(dir, hostMountMarker, []byte(time.Unix(2, 0).UTC().Format(time.RFC3339Nano))); err != nil {
			t.Fatal(err)
		}
		return readMount()
	}); result.Digest != "" {
		t.Fatal("marker changed while computing the mount digest")
	}
}

func TestActivitySeparatesStorageProgressFromUnconfirmedEvidence(t *testing.T) {
	now := time.Now()
	watcher := activityFile{activityStatus: activityStatus{
		Watcher: "active", Mover: "idle", UpdatedAt: now.Format(time.RFC3339Nano),
	}}
	idle := hostevents.Mover{State: "idle", Phase: "idle"}
	mount := storageMountGeneration{Digest: "stable"}
	missingProof := storageObservation{}
	snapshot := activityFileIdentity{Inode: 42}
	check := func(watcher activityFile, mover hostevents.Mover, mount storageMountGeneration, rechecking bool) {
		t.Helper()
		status := activityForDisplay(watcher, missingProof, snapshot, mover, mount, now)
		if !status.PendingStorage || status.StorageRechecking != rechecking || status.Mover != mover.State {
			t.Fatalf("unexpected activity status: %+v", status)
		}
	}
	// A completed partial capture may never produce a receipt. Planner must
	// stay conservative without presenting that gap as work in progress.
	check(watcher, idle, mount, false)
	watcher.PendingStorage = true
	check(watcher, idle, mount, false) // Queued work or backoff, no active recheck.
	watcher.Refreshing = true
	check(watcher, idle, mount, true)
	check(watcher, idle, storageMountGeneration{}, false)
	check(watcher, hostevents.Mover{State: "unknown", Phase: "unknown"}, mount, false)
	watcher.UpdatedAt = now.Add(-time.Minute).Format(time.RFC3339Nano)
	check(watcher, idle, mount, false)

	// The query gate uses the unmodified watcher state and the current Mover.
	// Ending Mover before the watcher has sampled it leaves proof unconfirmed.
	at := now.Add(-time.Second).Format(time.RFC3339Nano)
	watcher = activityFile{activityStatus: activityStatus{
		Watcher: "active", UpdatedAt: now.Format(time.RFC3339Nano), Mover: "active", SnapshotID: fmt.Sprintf("%064x", 1),
	}, MountDigest: mount.Digest, StorageSnapshot: snapshot, StorageObservedAt: at}
	validProof := storageObservation{ObservedAt: at, Mount: mount}
	status := activityForDisplay(watcher, validProof, snapshot, idle, mount, now)
	if status.Mover != "idle" || !status.PendingStorage || status.StorageRechecking {
		t.Fatalf("live Mover hid the unsettled watcher state: %+v", status)
	}
	watcher.Mover = "idle"
	status = activityForDisplay(watcher, validProof, snapshot, idle, mount, now)
	if status.PendingStorage || status.StorageRechecking {
		t.Fatalf("valid storage proof was treated as unconfirmed: %+v", status)
	}
}

func TestStorageReceiptPublishesOnlyStableCommittedObservation(t *testing.T) {
	dir := t.TempDir()
	if err := inventory.WriteAtomic(dir, "snapshot.json", []byte("committed fixture")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	at := activityTime()
	snapshot := model.Graph{Coverage: []model.Coverage{
		{Source: "unraid-storage", Status: "complete", ObservedAt: at},
		{Source: "storage-path-resolution", Status: "partial", ObservedAt: at},
	}}
	proof := storageObservation{ObservedAt: at, Mount: storageMountGeneration{Digest: "verified"}}
	mount := storageMountGeneration{Digest: "replaced"}
	sample := func() storageMountGeneration { return mount }
	mover := func() hostevents.Mover { return hostevents.Mover{State: "idle"} }
	publishStorageObservation(dir, snapshot, proof, sample, mover)
	if readStorageObservation(dir) != (storageObservation{}) {
		t.Fatal("published an obsolete mount receipt")
	}
	mount = proof.Mount
	snapshot.Coverage[1].Stale = true
	publishStorageObservation(dir, snapshot, proof, sample, mover)
	if readStorageObservation(dir) != (storageObservation{}) {
		t.Fatal("published a receipt for stale coverage")
	}
	snapshot.Coverage[1].Stale = false
	publishStorageObservation(dir, snapshot, proof, sample, mover)
	proof.Snapshot = activityIdentity(info)
	if record := readStorageObservation(dir); record != proof {
		t.Fatalf("did not publish the current storage observation: %+v", record)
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
