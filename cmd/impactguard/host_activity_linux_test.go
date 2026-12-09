//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	mountBytes := func() ([32]byte, bool) { return [32]byte{1}, true }
	mount := func() storageMountGeneration { return readStorageMountGeneration(dir, mountBytes) }
	idle := func() hostevents.Mover { return hostevents.Mover{State: "idle", Phase: "idle"} }
	publish := func(at time.Time, health string) error {
		stamp := at.Format(time.RFC3339Nano)
		path := model.Node{ID: "pool:fixture", Name: "Fixture pool", Kind: "pool", Attributes: map[string]string{
			"storage_health": health, "storage_topology_observed_at": stamp,
		}}
		g := model.Graph{SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: stamp, Nodes: []model.Node{path},
			Coverage: []model.Coverage{{Source: "unraid-storage", Status: "complete", ObservedAt: stamp},
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: stamp},
				{Source: "docker", Status: "complete", ObservedAt: stamp},
				{Source: "libvirt", Status: "unavailable", Reason: "vm_manager_disabled"}}}
		g.Normalize()
		raw, err := json.Marshal(g)
		if err != nil {
			return err
		}
		if err := inventory.WriteAtomic(dir, "snapshot.json", raw); err != nil {
			return err
		}
		publishStorageObservation(dir, g, storageObservation{ObservedAt: stamp, Mount: mount()}, mount, idle)
		return nil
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
				return idle()
			},
			mount: mountBytes,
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
	// Snapshot status can advance just before the separately published
	// receipt becomes visible. Wait for the watcher to evaluate that proof.
	deadline := time.After(2 * time.Second)
	for notified := false; !notified; {
		select {
		case finding := <-surfaces:
			notified = finding == "pool-degraded"
		case <-deadline:
			t.Fatal("manual verified degradation did not send an opt-in hint")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("activity watcher did not stop")
	}
	for len(surfaces) > 0 {
		if <-surfaces == "pool-degraded" {
			t.Fatal("manual verified degradation sent a duplicate opt-in hint")
		}
	}
}

func TestActivityRetriesStorageAfterPartialPublication(t *testing.T) {
	t.Run("disk and path proof unavailable", func(t *testing.T) {
		testActivityRetriesStorageAfterPartialPublication(t, false, false)
	})
	t.Run("only shares failed", func(t *testing.T) {
		testActivityRetriesStorageAfterPartialPublication(t, true, false)
	})
	t.Run("shares retries end after persistent failure", func(t *testing.T) {
		testActivityRetriesStorageAfterPartialPublication(t, true, true)
	})
}

func testActivityRetriesStorageAfterPartialPublication(t *testing.T, sharesOnly, persistent bool) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	mover := func() hostevents.Mover { return hostevents.Mover{State: "idle", Phase: "idle"} }
	mountBytes := func() ([32]byte, bool) { return [32]byte{1}, true }
	mount := func() storageMountGeneration { return readStorageMountGeneration(dir, mountBytes) }
	gate := &captureStorageGate{readMover: mover, sampleMount: mount}
	providers := fixtureHostProviders()
	var storageReads atomic.Int32
	providers.Storage = func(context.Context, []model.Node) (model.Graph, error) {
		shareStatus := "complete"
		read := storageReads.Add(1)
		if read == 1 || persistent && read > 0 {
			if !sharesOnly {
				return model.Graph{}, errors.New("synthetic transient problem")
			}
			shareStatus = "unavailable"
		}
		return model.Graph{SchemaVersion: "1.0", Origin: "fixture-storage", CollectedAt: activityTime(),
			Coverage: []model.Coverage{{Source: "unraid-storage", Status: "complete"},
				{Source: "storage-path-resolution", Status: "complete"}, {Source: "unraid-shares", Status: shareStatus}}}, nil
	}
	providers.Libvirt = func(context.Context) (model.Graph, error) {
		return model.Graph{SchemaVersion: "1.0", Origin: "fixture-vms", CollectedAt: activityTime(),
			Coverage: []model.Coverage{{Source: "libvirt", Status: "unavailable", Reason: "vm_manager_disabled"}}}, nil
	}
	ageCaptureMarker := func() error {
		// The fixture ages only its own rate marker. Capture still runs
		// through the normal admission path and keeps the real cooldown.
		last := strconv.FormatInt(time.Now().Add(-2*minCaptureInterval).Unix(), 10)
		return inventory.WriteAtomic(dir, "last-attempt", []byte(last))
	}
	if sharesOnly {
		storageReads.Store(-1)
		request := nativeCaptureRequest{Scope: inventory.Scope{Storage: true}}
		if status, _ := refreshInventoryScoped(context.Background(), dir, providers, request, gate); status != 200 {
			t.Fatalf("could not seed complete Shares coverage: %d", status)
		}
		if err := ageCaptureMarker(); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	listener := make(chan func(hostevents.Event), 1)
	done := make(chan error, 1)
	type attempt struct {
		scope  nativeCaptureRequest
		status int
		proof  storageObservation
		shares model.Coverage
	}
	attempts := make(chan attempt, 8)
	retryDelay := 150 * time.Millisecond
	if persistent {
		retryDelay = 30 * time.Millisecond
	}
	go func() {
		done <- observeHostActivity(ctx, dir, activityRuntime{
			observe: func(_ context.Context, emit func(hostevents.Event)) func() {
				listener <- emit
				return func() {}
			},
			mover: mover, mount: mountBytes,
			refresh: func(ctx context.Context, scope nativeCaptureRequest) int {
				status, _ := refreshInventoryScoped(ctx, dir, providers, scope, gate)
				if err := ageCaptureMarker(); err != nil {
					status = 503
				}
				current := readActivitySnapshot(dir, activitySnapshot{})
				attempts <- attempt{scope, status, readStorageObservation(dir), activityCoverage(current.graph, "unraid-shares")}
				return status
			},
			surface:  func(context.Context, string, ...string) {},
			interval: 5 * time.Millisecond, settle: 5 * time.Millisecond, retryDelay: retryDelay,
		})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	(<-listener)(hostevents.Event{Kind: "configuration"})
	awaitAttempt := func() attempt {
		t.Helper()
		select {
		case actual := <-attempts:
			return actual
		case <-time.After(2 * time.Second):
			t.Fatal("pending activity did not trigger capture")
			return attempt{}
		}
	}
	first := awaitAttempt()
	if first.status != 200 || !first.scope.Storage || !first.scope.Docker || !first.scope.Libvirt ||
		(first.proof.ObservedAt != "") != sharesOnly || sharesOnly && !first.shares.Stale {
		t.Fatalf("initial incomplete publication: %+v", first)
	}
	waitForCaptureProcess(t, func() bool {
		latest := readActivity(dir)
		return latest.SnapshotID != "" && latest.PendingStorage == !sharesOnly && !latest.Refreshing
	})
	retries := 1
	if persistent {
		retries = maxActivityRetries
	}
	var last attempt
	for range retries {
		last = awaitAttempt()
		if last.status != 200 || !last.scope.Storage || last.scope.Docker || last.scope.Libvirt ||
			last.proof.Snapshot.Inode == 0 || activitySharesComplete(last.shares) != !persistent {
			t.Fatalf("retry did not preserve the expected Shares coverage and storage proof: %+v", last)
		}
	}
	waitForCaptureProcess(t, func() bool {
		latest := readActivity(dir)
		return !latest.PendingStorage && !latest.Refreshing && latest.StorageSnapshot == last.proof.Snapshot
	})
	select {
	case extra := <-attempts:
		t.Fatalf("unexpected capture after successful retry: %+v", extra)
	case <-time.After(325 * time.Millisecond):
	}
}

func TestActivitySourceFailuresAreBoundedAndBusyDoesNotUseRetry(t *testing.T) {
	for _, mover := range []string{"idle", "unknown"} {
		t.Run(mover, func(t *testing.T) {
			testBoundedActivityRetries(t, mover)
		})
	}
}

func testBoundedActivityRetries(t *testing.T, mover string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	listener := make(chan func(hostevents.Event), 1)
	exits := make(chan error, 1)
	calls := make(chan nativeCaptureRequest, 12)
	go func() {
		var attempt int
		exits <- observeHostActivity(ctx, dir, activityRuntime{
			observe: func(_ context.Context, emit func(hostevents.Event)) func() {
				listener <- emit
				return func() {}
			},
			mover: func() hostevents.Mover { return hostevents.Mover{State: mover} },
			mount: func() ([32]byte, bool) { return [32]byte{1}, true },
			refresh: func(_ context.Context, scope nativeCaptureRequest) int {
				calls <- scope
				attempt++
				if attempt == 1 {
					return 429
				}
				return 503
			},
			surface:  func(context.Context, string, ...string) {},
			interval: 5 * time.Millisecond, settle: 5 * time.Millisecond, retryDelay: 20 * time.Millisecond,
		})
	}()
	defer func() {
		cancel()
		if err := <-exits; err != nil {
			t.Error(err)
		}
	}()
	(<-listener)(hostevents.Event{Kind: "docker", Target: "fixture-docker-id"})
	for range 2 + maxActivityRetries {
		select {
		case scope := <-calls:
			if !slices.Equal(scope.DockerIDs, []string{"fixture-docker-id"}) || scope.Libvirt ||
				scope.Storage || scope.DeferStorage != (mover == "unknown") {
				t.Fatalf("retry changed pending workload scope: %+v", scope)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("busy admission spent a retry or a failed attempt was discarded")
		}
	}
	select {
	case <-calls:
		t.Fatal("persistent failure caused an unbounded automatic retry")
	case <-time.After(180 * time.Millisecond):
	}
}

func TestStorageStaysUnverifiedAfterRetriesUntilNewReceipt(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	mover := func() hostevents.Mover { return hostevents.Mover{State: "idle", Phase: "idle"} }
	mountBytes := func() ([32]byte, bool) { return [32]byte{1}, true }
	mount := func() storageMountGeneration { return readStorageMountGeneration(dir, mountBytes) }
	publish := func(at string) model.Graph {
		t.Helper()
		g := model.Graph{SchemaVersion: "1.0", Origin: "fixture", CollectedAt: at,
			Coverage: []model.Coverage{
				{Source: "unraid-storage", Status: "complete", ObservedAt: at},
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: at},
			}}
		g.Normalize()
		raw, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		if err := inventory.WriteAtomic(dir, "snapshot.json", raw); err != nil {
			t.Fatal(err)
		}
		return g
	}
	initial := publish(activityTime())
	publishStorageObservation(dir, initial, storageObservation{ObservedAt: initial.CollectedAt, Mount: mount()}, mount, mover)
	ctx, cancel := context.WithCancel(context.Background())
	exits := make(chan error, 1)
	var attempts atomic.Int32
	go func() {
		exits <- observeHostActivity(ctx, dir, activityRuntime{
			observe: func(_ context.Context, emit func(hostevents.Event)) func() {
				emit(hostevents.Event{Kind: "storage"})
				return func() {}
			},
			mover: mover, mount: mountBytes,
			refresh: func(context.Context, nativeCaptureRequest) int {
				attempts.Add(1)
				return 503
			},
			surface:  func(context.Context, string, ...string) {},
			interval: 5 * time.Millisecond, settle: 5 * time.Millisecond, retryDelay: 15 * time.Millisecond,
		})
	}()
	defer func() {
		cancel()
		if err := <-exits; err != nil {
			t.Error(err)
		}
	}()
	waitForCaptureProcess(t, func() bool {
		status := readActivity(dir)
		return attempts.Load() == 1+maxActivityRetries && status.PendingStorage && !status.Refreshing
	})
	info := readActivitySnapshot(dir, activitySnapshot{}).info
	if current := activityForDisplay(readActivity(dir), readStorageObservation(dir), activityIdentity(info), mover(), mount(), time.Now()); !current.PendingStorage {
		t.Fatal("the old receipt bypassed the exhausted storage-revalidation fence")
	}
	updated := publish(activityTime())
	waitForCaptureProcess(t, func() bool {
		status := readActivity(dir)
		return status.StorageObservedAt == updated.CollectedAt && status.PendingStorage
	})
	// The watcher may observe the file before its receipt is written.
	publishStorageObservation(dir, updated, storageObservation{ObservedAt: updated.CollectedAt, Mount: mount()}, mount, mover)
	waitForCaptureProcess(t, func() bool {
		status := readActivity(dir)
		return status.StorageObservedAt == updated.CollectedAt && !status.PendingStorage && !status.Refreshing
	})
	if attempts.Load() != 1+maxActivityRetries {
		t.Fatalf("foreground verification triggered another retry: %d", attempts.Load())
	}
}

func TestActivityRetriesUnreadableSavedVMOnlyWhenAttempted(t *testing.T) {
	previous := activitySnapshot{graph: model.Graph{Coverage: []model.Coverage{
		{Source: "libvirt-dependencies", Status: "partial", ObservedAt: "earlier"},
	}}}
	complete := []model.Coverage{
		{Source: "docker", Status: "complete"},
		{Source: "libvirt", Status: "complete"},
	}
	const unreadable = "Some VM definitions or status fields were unavailable or could not be validated."
	const unsupported = "Some VM disk backing or network types cannot be resolved from the supported metadata."
	for _, tt := range []struct {
		name, detail, at string
		asked, want      bool
	}{
		{"explicitly attempted", unreadable, "earlier", true, true},
		{"implicit fallback", unreadable, "newer", false, true},
		{"reused from prior capture", unreadable, "earlier", false, false},
		{"unsupported dependency", unsupported, "newer", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			finished := pendingActivity{scope: inventory.Scope{Libvirt: tt.asked, DeferStorage: true}}
			current := activitySnapshot{graph: model.Graph{Coverage: append(slices.Clone(complete),
				model.Coverage{Source: "libvirt-dependencies", Status: "partial", Detail: tt.detail, ObservedAt: tt.at})}}
			retry := unverifiedActivityWork("", finished, previous, current, activityRuntime{}, false)
			if retry.scope.Libvirt != tt.want || retry.scope.Docker || retry.scope.Storage {
				t.Fatalf("unexpected retry scope: %+v", retry.scope)
			}
		})
	}
}

func TestActivityNotificationsDistinguishMissingMountAndMissingEntry(t *testing.T) {
	fixture := func(at, resolution, reasonKey, reason string) model.Graph {
		return model.Graph{
			Nodes: []model.Node{{ID: "synthetic-path", Kind: "storage_path", Name: "/mnt/example/app", Attributes: map[string]string{
				"storage_resolution": resolution, reasonKey: reason,
			}}},
			Coverage: []model.Coverage{
				{Source: "unraid-storage", Status: "complete", ObservedAt: at},
				{Source: "storage-path-resolution", Status: "partial", ObservedAt: at},
			},
		}
	}
	const previous = "2026-12-08T11:00:00Z"
	const current = "2026-12-08T11:15:00Z"
	verified := fixture(previous, "verified", model.StorageUnresolvedReasonAttribute, "")
	for _, tt := range []struct {
		name, at, resolution, reasonKey, reason string
		want                                    []string
	}{
		{"no covering mount", current, "unresolved", model.StorageUnresolvedReasonAttribute, model.StorageMountNotFound, []string{"mount-missing"}},
		{"verified direct absence", current, "missing", model.StorageUnresolvedReasonAttribute, "", []string{"path-missing"}},
		{"verified share entry absence", current, "virtual_share", model.StorageShareBackingReasonAttribute, model.StoragePathMissing, []string{"path-missing"}},
		{"unknown physical backing", current, "unresolved", model.StorageUnresolvedReasonAttribute, model.StorageMountScopeUncertain, nil},
		{"unchanged observation", previous, "missing", model.StorageUnresolvedReasonAttribute, "", nil},
		{"older observation", "2026-12-08T10:00:00Z", "missing", model.StorageUnresolvedReasonAttribute, "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var baseline activityAlertBaseline
			before, _ := time.Parse(time.RFC3339Nano, previous)
			baseline.observe(verified, previous, before)
			when, _ := time.Parse(time.RFC3339Nano, tt.at)
			got := baseline.observe(fixture(tt.at, tt.resolution, tt.reasonKey, tt.reason), tt.at, when)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("notifications: got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestActivityNotificationsKeepVerifiedBaselinesAcrossStaleCaptures(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	mover := func() hostevents.Mover { return hostevents.Mover{State: "idle", Phase: "idle"} }
	mountBytes := func() ([32]byte, bool) { return [32]byte{1}, true }
	mount := func() storageMountGeneration { return readStorageMountGeneration(dir, mountBytes) }
	publish := func(captured, observed, resolution, health string, stale bool) model.Graph {
		t.Helper()
		g := model.Graph{SchemaVersion: "1.0", Origin: "fixture", CollectedAt: captured,
			Nodes: []model.Node{
				{ID: "synthetic-path", Kind: "storage_path", Name: "/mnt/example/app", Attributes: map[string]string{"storage_resolution": resolution}},
				{ID: "synthetic-path2", Kind: "storage_path", Name: "/mnt/example/app2", Attributes: map[string]string{"storage_resolution": resolution}},
				{ID: "synthetic-pool", Kind: "pool", Name: "example", Attributes: map[string]string{"storage_health": health, "storage_topology_observed_at": observed}},
			},
			Coverage: []model.Coverage{
				{Source: "unraid-storage", Status: "complete", ObservedAt: observed, Stale: stale},
				{Source: "storage-path-resolution", Status: "partial", ObservedAt: observed, Stale: stale},
			}}
		g.Normalize()
		raw, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		if err := inventory.WriteAtomic(dir, "snapshot.json", raw); err != nil {
			t.Fatal(err)
		}
		return g
	}
	certify := func(snapshot model.Graph) {
		at, ok := activityStorageCoverage(snapshot)
		if !ok {
			t.Fatal("cannot certify fixture storage coverage")
		}
		publishStorageObservation(dir, snapshot, storageObservation{ObservedAt: at, Mount: mount()}, mount, mover)
	}
	const original = "2026-12-08T11:00:00Z"
	certify(publish(original, original, "verified", "healthy", false))
	ctx, cancel := context.WithCancel(context.Background())
	exits := make(chan error, 1)
	alerts := make(chan string, 12)
	ready := make(chan struct{})
	go func() {
		exits <- observeHostActivity(ctx, dir, activityRuntime{
			observe: func(context.Context, func(hostevents.Event)) func() { return func() {} },
			mover:   mover, mount: mountBytes,
			refresh: func(context.Context, nativeCaptureRequest) int { return 503 },
			surface: func(_ context.Context, name string, args ...string) {
				if name == "impactguard-notify" {
					alerts <- args[0]
				}
			},
			ready:    func() error { close(ready); return nil },
			interval: 5 * time.Millisecond, settle: time.Minute, retryDelay: time.Minute,
		})
	}()
	defer func() {
		cancel()
		if err := <-exits; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("watcher did not become ready")
	}
	waitForObservation := func() {
		t.Helper()
		expected := readActivitySnapshot(dir, activitySnapshot{}).id
		if expected == "" {
			t.Fatal("fixture snapshot was not decoded")
		}
		waitForCaptureProcess(t, func() bool { return readActivity(dir).SnapshotID == expected })
	}
	assertNoAlert := func() {
		t.Helper()
		select {
		case finding := <-alerts:
			t.Fatalf("unexpected alert: %s", finding)
		case <-time.After(30 * time.Millisecond):
		}
	}
	publish("2026-12-08T11:01:00Z", original, "verified", "healthy", true)
	waitForObservation()
	assertNoAlert()
	const recovered = "2026-12-08T11:02:00Z"
	failure := publish(recovered, recovered, "missing", "degraded", false)
	waitForObservation()
	assertNoAlert()
	certify(failure)
	for _, want := range []string{"path-missing", "pool-degraded"} {
		select {
		case got := <-alerts:
			if got != want {
				t.Fatalf("alert: got %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing alert: %s", want)
		}
	}
	publish("2026-12-08T11:03:00Z", recovered, "missing", "degraded", false)
	waitForObservation()
	const repeated = "2026-12-08T11:04:00Z"
	certify(publish(repeated, repeated, "missing", "degraded", false))
	waitForObservation()
	assertNoAlert()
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
