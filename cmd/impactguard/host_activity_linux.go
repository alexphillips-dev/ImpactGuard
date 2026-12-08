//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	hostWatchLock             = "host-watch.lock"
	hostWatchMarker           = "host-watch.stop"
	hostActivityLog           = "host-activity.json"
	hostMountMarker           = "native-mount-event"
	hostDockerMark            = "native-docker-event"
	activityLimit             = 8192
	activityHeartbeatInterval = 8 * time.Second
	activityHeartbeatLimit    = 30 * time.Second
)

type activityStatus struct {
	Mover          string   `json:"mover"`
	MoverPhase     string   `json:"mover_phase"`
	Changes        []string `json:"changes"`
	Generation     string   `json:"generation"`
	SnapshotID     string   `json:"snapshot_id,omitempty"`
	PendingStorage bool     `json:"pending_storage"`
	Refreshing     bool     `json:"refreshing"`
	UpdatedAt      string   `json:"updated_at,omitempty"`
	LastChangeAt   string   `json:"last_change_at,omitempty"`
	Watcher        string   `json:"watcher"`
}

type activityFile struct {
	activityStatus
	MountMarker string `json:"mount_marker,omitempty"`
	MountDigest string `json:"mount_digest,omitempty"`
}

func hostEvent(args []string) error {
	if len(args) != 1 || os.Geteuid() != 0 {
		return errors.New("invalid native lifecycle event request")
	}
	var file string
	switch args[0] {
	case "disks_mounted", "unmounting_disks":
		file = hostMountMarker
	case "docker_started":
		file = hostDockerMark
	default:
		return errors.New("invalid native lifecycle event request")
	}
	if err := runtimeDirectory(hostStateDir, true); err != nil {
		return err
	}
	return inventory.WriteAtomic(hostStateDir, file, []byte(activityTime()))
}

func activityTime() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func readActivity(dir string) activityFile {
	empty := activityFile{activityStatus: activityStatus{
		Mover: "unknown", MoverPhase: "unknown", Changes: []string{}, Watcher: "unavailable",
	}}
	if runtimeDirectory(dir, false) != nil {
		return empty
	}
	file, err := openRuntimeFile(dir, hostActivityLog, syscall.O_RDONLY, activityLimit)
	if err != nil {
		return empty
	}
	defer file.Close()
	var latest activityFile
	if json.NewDecoder(io.LimitReader(file, activityLimit)).Decode(&latest) != nil {
		return empty
	}
	if latest.Changes == nil {
		latest.Changes = []string{}
	}
	if activityExpired(latest, time.Now()) {
		latest.Watcher, latest.Refreshing = "stale", false
	}
	return latest
}

func activityExpired(latest activityFile, now time.Time) bool {
	if latest.UpdatedAt == "" {
		return false
	}
	updated, err := time.Parse(time.RFC3339Nano, latest.UpdatedAt)
	return err != nil || now.Before(updated) || now.Sub(updated) > activityHeartbeatLimit
}

func activityMarker(dir, file string) string {
	input, err := openRuntimeFile(dir, file, syscall.O_RDONLY, 64)
	if err != nil {
		return ""
	}
	defer input.Close()
	value, err := io.ReadAll(io.LimitReader(input, 65))
	if _, parseErr := time.Parse(time.RFC3339Nano, string(value)); err != nil || parseErr != nil {
		return ""
	}
	return string(value)
}

func hostActivity(args []string) error {
	if len(args) != 0 || os.Geteuid() != 0 {
		return errors.New("invalid native activity request")
	}
	latest := readActivity(hostStateDir)
	mover := hostevents.ReadMover()
	latest.Mover, latest.MoverPhase = mover.State, mover.Phase
	latest.PendingStorage = storageInTransition(hostStateDir, latest, mover)
	// Emit only a fixed status record. No file placement, command arguments,
	// host names or raw events cross this native boundary.
	_, err := fmt.Fprint(os.Stdout, "200\n\n")
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(latest.activityStatus)
}

func nativeStorageChanging() bool {
	return storageInTransition(hostStateDir, readActivity(hostStateDir), hostevents.ReadMover())
}

func storageInTransition(dir string, latest activityFile, mover hostevents.Mover) bool {
	if mover.State != "idle" || latest.PendingStorage ||
		latest.Watcher == "stale" || activityMarker(dir, hostMountMarker) != latest.MountMarker {
		return true
	}
	if latest.MountDigest == "" {
		return false
	}
	value, ok := hostevents.MountGeneration()
	return !ok || hex.EncodeToString(value[:]) != latest.MountDigest
}

// The stop marker and worker use the same private lock. Successful shutdown
// confirms that all native watchers and an in-flight capture have terminated.
func hostWatchStop(args []string) error {
	if len(args) > 0 || os.Geteuid() != 0 {
		return errors.New("invalid native watcher stop request")
	}
	if err := runtimeDirectory(hostStateDir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	lock, err := openRuntimeFile(hostStateDir, hostWatchLock, syscall.O_RDWR|syscall.O_CREAT, 0)
	if err != nil {
		return err
	}
	defer lock.Close()
	marker := filepath.Join(hostStateDir, hostWatchMarker)
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		return clearStopMarker(marker)
	} else if !errors.Is(err, syscall.EWOULDBLOCK) {
		return err
	}
	if err := inventory.WriteAtomic(hostStateDir, hostWatchMarker, []byte(activityTime())); err != nil {
		return err
	}
	deadline := time.Now().Add(31 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return clearStopMarker(marker)
		} else if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("native watcher did not stop within its shutdown window")
}

func clearStopMarker(marker string) error {
	if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func hostWatch(args []string) error {
	if len(args) > 0 || os.Geteuid() != 0 {
		return errors.New("invalid native watcher request")
	}
	if err := runtimeDirectory(hostStateDir, true); err != nil {
		return err
	}
	lock, err := openRuntimeFile(hostStateDir, hostWatchLock, syscall.O_RDWR|syscall.O_CREAT, 0)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	if activityMarker(hostStateDir, hostWatchMarker) != "" {
		return nil
	}
	ctx, signalStop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer signalStop()
	runHostActivity(ctx, hostStateDir, hostInventoryProviders())
	return nil
}

type pendingActivity struct {
	scope  inventory.Scope
	change map[string]bool
}

func addTarget(ids []string, target string) ([]string, bool) {
	if target == "" || len(ids) >= 24 {
		return nil, true
	}
	if !slices.Contains(ids, target) {
		ids = append(ids, target)
	}
	return ids, false
}

func (pending *pendingActivity) apply(event hostevents.Event) bool {
	if pending.change == nil {
		pending.change = make(map[string]bool)
	}
	pending.change[event.Kind] = true
	switch event.Kind {
	case "mover", "storage", "hardware":
		pending.scope.Storage = true
	case "docker":
		if !pending.scope.Docker {
			pending.scope.DockerIDs, pending.scope.Docker = addTarget(pending.scope.DockerIDs, event.Target)
		}
	case "libvirt":
		if !pending.scope.Libvirt {
			pending.scope.LibvirtNames, pending.scope.Libvirt = addTarget(pending.scope.LibvirtNames, event.Target)
		}
	case "network":
		pending.scope.Docker, pending.scope.Libvirt = true, true
	case "configuration":
		pending.scope.Docker, pending.scope.Libvirt, pending.scope.Storage = true, true, true
	default:
		return false
	}
	return true
}

func (pending pendingActivity) needsCapture() bool {
	return pending.scope.Storage || pending.needsWorkloadCapture()
}

func (pending pendingActivity) needsWorkloadCapture() bool {
	return pending.scope.Docker || pending.scope.Libvirt ||
		len(pending.scope.DockerIDs) > 0 || len(pending.scope.LibvirtNames) > 0
}

func (pending pendingActivity) labels() []string {
	labels := make([]string, 0, len(pending.change))
	for label := range pending.change {
		labels = append(labels, label)
	}
	slices.Sort(labels)
	return labels
}

func (pending *pendingActivity) retain(previous pendingActivity) {
	for label := range previous.change {
		if label != "docker" && label != "libvirt" {
			pending.apply(hostevents.Event{Kind: label})
		}
	}
	for _, item := range []struct {
		kind string
		full bool
		ids  []string
	}{
		{"docker", previous.scope.Docker, previous.scope.DockerIDs},
		{"libvirt", previous.scope.Libvirt, previous.scope.LibvirtNames},
	} {
		if item.full {
			pending.apply(hostevents.Event{Kind: item.kind})
		} else {
			for _, target := range item.ids {
				pending.apply(hostevents.Event{Kind: item.kind, Target: target})
			}
		}
	}
}

type activitySnapshot struct {
	info  os.FileInfo
	graph model.Graph
	id    string
}

func readActivitySnapshot(dir string, previous activitySnapshot) activitySnapshot {
	file, err := openRuntimeFile(dir, "snapshot.json", syscall.O_RDONLY, graph.MaxBytes)
	if err != nil {
		return activitySnapshot{}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return activitySnapshot{}
	}
	if previous.info != nil && os.SameFile(previous.info, info) && previous.info.ModTime() == info.ModTime() &&
		previous.info.Size() == info.Size() {
		return previous
	}
	snapshot, err := graph.Decode(file)
	if err != nil {
		return activitySnapshot{}
	}
	_, raw, err := history.Canonical(snapshot)
	if err != nil {
		return activitySnapshot{}
	}
	return activitySnapshot{info: info, graph: snapshot, id: history.ID(raw)}
}

type activityRuntime struct {
	observe  func(context.Context, func(hostevents.Event)) func()
	mover    func() hostevents.Mover
	mount    func() ([32]byte, bool)
	refresh  func(context.Context, string, inventory.Providers, inventory.Scope) (int, string)
	surface  func(context.Context, string, ...string)
	interval time.Duration
	settle   time.Duration
}

func runHostActivity(ctx context.Context, dir string, providers inventory.Providers) {
	observeHostActivity(ctx, dir, providers, activityRuntime{
		observe: hostevents.Observe, mover: hostevents.ReadMover, mount: hostevents.MountGeneration,
		refresh: refreshInventoryScoped, surface: runActivitySurface,
		interval: time.Second, settle: 2 * time.Second,
	})
}

func observeHostActivity(ctx context.Context, dir string, providers inventory.Providers, runtime activityRuntime) {
	ctx, cancel := context.WithCancel(ctx)
	events := make(chan hostevents.Event, 64)
	var overflow atomic.Bool
	waitWatchers := runtime.observe(ctx, func(event hostevents.Event) {
		select {
		case events <- event:
		default:
			overflow.Store(true)
		}
	})
	defer func() {
		cancel()
		waitWatchers()
	}()
	ticker := time.NewTicker(runtime.interval)
	defer ticker.Stop()

	var pending pendingActivity
	snapshot := readActivitySnapshot(dir, activitySnapshot{})
	old := readActivity(dir)
	mover := runtime.mover()
	if snapshot.id != "" {
		// An inactive watcher cannot guarantee delivery of runtime events
		// from either daemon, so rebuild those sources after a restart.
		pending.apply(hostevents.Event{Kind: "docker"})
		pending.apply(hostevents.Event{Kind: "libvirt"})
	}
	if old.PendingStorage || old.Mover == "active" || mover.State == "active" {
		pending.apply(hostevents.Event{Kind: "mover"})
	}
	mountMark := activityMarker(dir, hostMountMarker)
	if mountMark != old.MountMarker {
		pending.apply(hostevents.Event{Kind: "storage"})
	}
	dockerMark := activityMarker(dir, hostDockerMark)
	mountDigest, mountKnown := runtime.mount()
	if old.MountDigest != "" && (!mountKnown || hex.EncodeToString(mountDigest[:]) != old.MountDigest) {
		pending.apply(hostevents.Event{Kind: "storage"})
	}

	var inflight pendingActivity
	var refreshing bool
	var lastChanges []string
	var nextCapture time.Time
	var lastHeartbeat time.Time
	var lastChangeAt string
	var lastState []byte
	completion := make(chan int, 1)
	updateSnapshot := func() {
		current := readActivitySnapshot(dir, snapshot)
		if current.id == snapshot.id {
			return
		}
		for _, finding := range verifiedActivityFindings(snapshot.graph, current.graph) {
			runtime.surface(ctx, "impactguard-notify", finding)
		}
		snapshot = current
	}
	writeStatus := func() {
		now := time.Now()
		changes := pending.labels()
		if len(changes) == 0 {
			changes = lastChanges
		}
		if changes == nil {
			changes = []string{}
		}
		record := activityFile{activityStatus: activityStatus{
			Mover: mover.State, MoverPhase: mover.Phase, SnapshotID: snapshot.id, Changes: changes,
			Refreshing: refreshing, Watcher: "active",
			PendingStorage: pending.scope.Storage || inflight.scope.Storage || mover.State != "idle",
		}, MountMarker: mountMark}
		if mountKnown {
			record.MountDigest = hex.EncodeToString(mountDigest[:])
		}
		state, err := json.Marshal(record)
		if err != nil {
			return
		}
		if !bytes.Equal(lastState, state) {
			lastChangeAt = now.UTC().Format(time.RFC3339Nano)
		} else if now.Sub(lastHeartbeat) < activityHeartbeatInterval {
			return
		}
		record.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
		record.Generation, record.LastChangeAt = lastChangeAt, lastChangeAt
		if raw, err := json.Marshal(record); err == nil && inventory.WriteAtomic(dir, hostActivityLog, raw) == nil {
			lastHeartbeat, lastState = now, state
		}
	}
	writeStatus()

	for {
		select {
		case <-ctx.Done():
			if refreshing {
				<-completion
			}
			return
		case event := <-events:
			if pending.apply(event) && nextCapture.Before(time.Now()) {
				nextCapture = time.Now().Add(runtime.settle)
			}
			if event.Kind == "mover" || event.Kind == "storage" || event.Kind == "hardware" {
				writeStatus()
			}
		case status := <-completion:
			finished := inflight
			refreshing = false
			inflight = pendingActivity{}
			if status == 200 {
				lastChanges = finished.labels()
				updateSnapshot()
				nextCapture = time.Now().Add(runtime.settle)
			} else {
				pending.retain(finished)
				nextCapture = time.Now().Add(minCaptureInterval)
			}
			writeStatus()
			if status == 200 {
				runtime.surface(ctx, "impactguard-signal")
			}
		case <-ticker.C:
			if activityMarker(dir, hostWatchMarker) != "" {
				cancel()
				continue
			}
			changed := len(pending.change) != 0
			moverStarted := false
			if overflow.Swap(false) {
				pending.apply(hostevents.Event{Kind: "configuration"})
				changed = true
			}
			if current := runtime.mover(); current != mover {
				if current.State != mover.State {
					pending.apply(hostevents.Event{Kind: "mover"})
					nextCapture = time.Now().Add(runtime.settle)
					moverStarted = current.State == "active"
				}
				mover = current
				changed = true
			}
			if mark := activityMarker(dir, hostMountMarker); mark != mountMark {
				mountMark, changed = mark, true
				pending.apply(hostevents.Event{Kind: "storage"})
			}
			if mark := activityMarker(dir, hostDockerMark); mark != dockerMark {
				dockerMark, changed = mark, true
				pending.apply(hostevents.Event{Kind: "docker"})
			}
			if digest, known := runtime.mount(); known != mountKnown || known && digest != mountDigest {
				mountDigest, mountKnown, changed = digest, known, true
				pending.apply(hostevents.Event{Kind: "storage"})
			}
			previousID := snapshot.id
			updateSnapshot()
			changed = changed || previousID != snapshot.id
			allowed := mover.State == "idle" || mover.State == "unknown" && pending.needsWorkloadCapture()
			if !refreshing && pending.needsCapture() && allowed && !time.Now().Before(nextCapture) {
				inflight, pending = pending, pendingActivity{}
				if mover.State == "unknown" {
					inflight.scope.Storage, inflight.scope.DeferStorage = false, true
					pending.apply(hostevents.Event{Kind: "mover"})
				}
				refreshing, changed = true, true
				go func(scope inventory.Scope) {
					status, _ := runtime.refresh(ctx, dir, providers, scope)
					completion <- status
				}(inflight.scope)
			} else if !pending.needsCapture() && len(pending.change) != 0 {
				lastChanges, pending = pending.labels(), pendingActivity{}
			}
			if changed || time.Since(lastHeartbeat) >= activityHeartbeatInterval {
				writeStatus()
			}
			if moverStarted {
				runtime.surface(ctx, "impactguard-signal")
			}
		}
	}
}

func runActivitySurface(ctx context.Context, name string, args ...string) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/local/emhttp/plugins/impactguard/scripts/"+name, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.WaitDelay = 250 * time.Millisecond
	_ = cmd.Run()
}

func verifiedActivityFindings(previous, current model.Graph) []string {
	previousAt, previousOK := activityStorageCoverage(previous)
	currentAt, currentOK := activityStorageCoverage(current)
	if !previousOK || !currentOK || previousAt == currentAt {
		return nil
	}
	old := make(map[string]model.Node, len(previous.Nodes))
	for _, node := range previous.Nodes {
		old[node.ID] = node
	}
	findings := make(map[string]bool)
	for _, node := range current.Nodes {
		before, exists := old[node.ID]
		if !exists || before.Kind != node.Kind || before.Name != node.Name {
			continue
		}
		if node.Attributes["storage_topology_observed_at"] == currentAt &&
			before.Attributes["storage_topology_observed_at"] == previousAt {
			if node.Kind == "pool" && node.Attributes["storage_health"] == "degraded" &&
				before.Attributes["storage_health"] == "healthy" {
				findings["pool-degraded"] = true
			}
			if node.Kind == "disk" && node.Attributes["storage_array_access"] == "emulated" &&
				before.Attributes["storage_array_access"] == "direct" {
				findings["array-emulated"] = true
			}
		}
		if node.Kind == "storage_path" && before.Attributes["storage_resolution"] == "verified" &&
			node.Attributes[model.StorageUnresolvedReasonAttribute] == model.StorageMountNotFound {
			findings["mount-missing"] = true
		}
	}
	var result []string
	for finding := range findings {
		result = append(result, finding)
	}
	slices.Sort(result)
	return result
}

func activityStorageCoverage(g model.Graph) (string, bool) {
	var at string
	disk, paths := false, false
	for _, c := range g.Coverage {
		if c.Source != "unraid-storage" && c.Source != "storage-path-resolution" {
			continue
		}
		if c.Stale || c.ObservedAt == "" || at != "" && at != c.ObservedAt {
			return "", false
		}
		at = c.ObservedAt
		switch c.Source {
		case "unraid-storage":
			disk = c.Status == "complete"
		case "storage-path-resolution":
			paths = c.Status == "complete" || c.Status == "partial"
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(at)); err != nil {
		return "", false
	}
	return at, disk && paths
}
