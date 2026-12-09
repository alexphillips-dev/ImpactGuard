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

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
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
	maxActivityTargets        = diagnostics.MaxCaptureTargets
	maxActivityRetries        = 3
	watcherStartLimit         = 5 * time.Second
	watcherReadyByte          = 'R'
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
	MountMarker       string               `json:"mount_marker,omitempty"`
	MountDigest       string               `json:"mount_digest,omitempty"`
	StorageObservedAt string               `json:"storage_observed_at,omitempty"`
	StorageSnapshot   activityFileIdentity `json:"storage_snapshot"`
}

type activityResponse struct {
	activityStatus
	StorageRechecking bool `json:"storage_rechecking"`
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
	activity, _ := readActivityState(dir)
	return activity
}

func readActivityState(dir string) (activityFile, string) {
	empty := activityFile{activityStatus: activityStatus{
		Mover: "unknown", MoverPhase: "unknown", Changes: []string{}, Watcher: "unavailable",
	}}
	if err := runtimeDirectory(dir, false); err != nil {
		return empty, runtimeReadState(err)
	}
	file, err := openRuntimeFile(dir, hostActivityLog, syscall.O_RDONLY, activityLimit)
	if err != nil {
		return empty, runtimeReadState(err)
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, activityLimit+1))
	if err != nil || len(raw) > activityLimit || strictjson.Check(raw, "") != nil {
		return empty, "invalid"
	}
	var latest activityFile
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&latest); err != nil {
		return empty, "invalid"
	}
	if latest.Changes == nil {
		latest.Changes = []string{}
	}
	if activityExpired(latest, time.Now()) {
		latest.Watcher, latest.Refreshing = "stale", false
	}
	return latest, "available"
}

func activityExpired(latest activityFile, now time.Time) bool {
	updated, err := time.Parse(time.RFC3339Nano, latest.UpdatedAt)
	return err != nil || now.Before(updated) || now.Sub(updated) > activityHeartbeatLimit
}

func activityMarker(dir, file string) string {
	marker, _ := readActivityMarker(dir, file)
	return marker
}

func readActivityMarker(dir, file string) (string, bool) {
	input, err := openRuntimeFile(dir, file, syscall.O_RDONLY, 64)
	if errors.Is(err, os.ErrNotExist) {
		return "", true
	}
	if err != nil {
		return "", false
	}
	defer input.Close()
	value, err := io.ReadAll(io.LimitReader(input, 65))
	if _, parseErr := time.Parse(time.RFC3339Nano, string(value)); err != nil || parseErr != nil {
		return "", false
	}
	return string(value), true
}

func hostActivity(args []string) error {
	if len(args) != 0 || os.Geteuid() != 0 {
		return errors.New("invalid native activity request")
	}
	latest := readActivity(hostStateDir)
	mover := hostevents.ReadMover()
	snapshot, _ := openSnapshot()
	var info os.FileInfo
	if snapshot != nil {
		defer snapshot.Close()
		info, _ = snapshot.Stat()
	}
	status := activityForDisplay(latest, readStorageObservation(hostStateDir), activityIdentity(info), mover,
		readStorageMountGeneration(hostStateDir, hostevents.MountGeneration), time.Now())
	// Emit only a fixed status record. No file placement, command arguments,
	// host names or raw events cross this native boundary.
	_, err := fmt.Fprint(os.Stdout, "200\n\n")
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(status)
}

func activityForDisplay(latest activityFile, proof storageObservation, snapshot activityFileIdentity,
	mover hostevents.Mover, mount storageMountGeneration, now time.Time,
) activityResponse {
	// Report progress from the live watcher. Missing proof can outlast a
	// capture, so keep it as a separate safety signal for existing clients.
	activeWatcher := latest.Watcher == "active" && !activityExpired(latest, now)
	rechecking := latest.PendingStorage && latest.Refreshing && activeWatcher &&
		mover.State == "idle" && latest.Mover == "idle" && mount.Digest != ""
	status := latest.activityStatus
	status.PendingStorage = storageInTransition(latest, proof, snapshot, mover, mount, now)
	status.Refreshing = status.Refreshing && activeWatcher
	status.Mover, status.MoverPhase = mover.State, mover.Phase
	return activityResponse{activityStatus: status, StorageRechecking: rechecking}
}

// The stop marker and watcher use the same private lock. Package operations
// also hold capture.lock before replacing any of the installed files.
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

func hostWatchStart(args []string) error {
	if len(args) != 0 || os.Geteuid() != 0 {
		return errors.New("invalid native watcher start request")
	}
	binary, err := os.Executable()
	if err != nil {
		return errors.New("native inventory watcher is unavailable")
	}
	return startWatcherProcess(binary, watcherStartLimit)
}

func startWatcherProcess(binary string, timeout time.Duration) error {
	failed := errors.New("native inventory watcher did not become ready")
	input, ready, err := os.Pipe()
	if err != nil {
		return failed
	}
	defer input.Close()
	defer ready.Close()
	if err := input.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return failed
	}
	cmd := exec.Command(binary, "host-watch", "--ready")
	cmd.Dir = "/"
	cmd.ExtraFiles = []*os.File{ready}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return failed
	}
	ready.Close()
	var response [1]byte
	if _, err := io.ReadFull(input, response[:]); err != nil || response[0] != watcherReadyByte {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		go cmd.Wait()
		return failed
	}
	return cmd.Process.Release()
}

func hostWatch(args []string) error {
	signalReady := len(args) == 1 && args[0] == "--ready"
	if (len(args) != 0 && !signalReady) || os.Geteuid() != 0 {
		return errors.New("invalid native watcher request")
	}
	var ready func() error
	if signalReady {
		output := os.NewFile(3, "watcher readiness pipe")
		if output == nil {
			return errors.New("native watcher readiness pipe is unavailable")
		}
		defer output.Close()
		if info, err := output.Stat(); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return errors.New("native watcher readiness pipe is unavailable")
		}
		syscall.CloseOnExec(3)
		ready = func() error {
			_, err := output.Write([]byte{watcherReadyByte})
			output.Close()
			return err
		}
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
		if !signalReady && errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	if activityMarker(hostStateDir, hostWatchMarker) != "" {
		if signalReady {
			return errors.New("native watcher shutdown is pending")
		}
		return nil
	}
	ctx, signalStop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer signalStop()
	return observeHostActivity(ctx, hostStateDir, activityRuntime{
		observe: func(ctx context.Context, emit func(hostevents.Event)) func() {
			return hostevents.Observe(ctx, emit, nativeReadCommand)
		},
		mover: hostevents.ReadMover, mount: hostevents.MountGeneration,
		refresh: func(ctx context.Context, request nativeCaptureRequest) int {
			status, _ := superviseHostCapture(ctx, request)
			return status
		},
		surface: runActivitySurface, ready: ready, interval: time.Second, settle: 2 * time.Second,
	})
}

type pendingActivity struct {
	scope       inventory.Scope
	change      map[string]bool
	sharesRetry bool
	retries     int
}

func addTarget(ids []string, target string) ([]string, bool) {
	if target == "" || len(ids) >= maxActivityTargets {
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
	pending.retries = 0
	return true
}

func (pending pendingActivity) needsCapture() bool {
	return pending.scope.Storage || pending.sharesRetry || pending.needsWorkloadCapture()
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
	// Merge the remaining work. Event labels describe why it was queued,
	// and replaying them would invalidate sources that already succeeded.
	if pending.change == nil {
		pending.change = make(map[string]bool)
	}
	for label := range previous.change {
		pending.change[label] = true
	}
	pending.scope.Storage = pending.scope.Storage || previous.scope.Storage
	pending.sharesRetry = pending.sharesRetry || previous.sharesRetry
	pending.scope.DockerIDs, pending.scope.Docker = mergeActivityTargets(pending.scope.DockerIDs, pending.scope.Docker, previous.scope.DockerIDs, previous.scope.Docker)
	pending.scope.LibvirtNames, pending.scope.Libvirt = mergeActivityTargets(pending.scope.LibvirtNames, pending.scope.Libvirt, previous.scope.LibvirtNames, previous.scope.Libvirt)
}

func mergeActivityTargets(current []string, full bool, previous []string, priorFull bool) ([]string, bool) {
	if full || priorFull {
		return nil, true
	}
	for _, id := range previous {
		if current, full = addTarget(current, id); full {
			return nil, true
		}
	}
	return current, false
}

func activityWorkloadComplete(g model.Graph, source string) bool {
	for _, row := range g.Coverage {
		if row.Source == source && (!row.Stale && row.Status == "complete" ||
			source == "libvirt" && row.Reason == "vm_manager_disabled") {
			return true
		}
		if source == "docker" && row.Source == "docker-engine" && row.Status == "complete" && !row.Stale &&
			row.Detail == "Docker is disabled in Unraid settings." {
			return true
		}
	}
	return false
}

func activityCoverage(g model.Graph, source string) model.Coverage {
	for _, row := range g.Coverage {
		if row.Source == source {
			return row
		}
	}
	return model.Coverage{}
}

func activitySharesComplete(row model.Coverage) bool {
	return row.Status == "complete" && !row.Stale
}

func activityStorageVerified(dir string, snapshot activitySnapshot, runtime activityRuntime, requireExactReceipt bool) bool {
	at, valid := activityStorageCoverage(snapshot.graph)
	if !valid {
		return false
	}
	proof := readStorageObservation(dir)
	mount := readStorageMountGeneration(dir, runtime.mount)
	return mount.Digest != "" && proof.Mount == mount && proof.ObservedAt == at &&
		(!requireExactReceipt || proof.Snapshot == activityIdentity(snapshot.info)) && runtime.mover().State == "idle"
}

func unverifiedActivityWork(dir string, finished pendingActivity, previous, current activitySnapshot, runtime activityRuntime, requireStorageReceipt bool) pendingActivity {
	// Each capture either observes the primary workload source or reuses a
	// complete source. Missing or retained inventory needs a full retry,
	// including when the capture had to fall back outside its requested scope.
	retry := pendingActivity{scope: inventory.Scope{
		Docker:  !activityWorkloadComplete(current.graph, "docker"),
		Libvirt: !activityWorkloadComplete(current.graph, "libvirt"),
	}, change: finished.change, retries: finished.retries}
	savedVM := activityCoverage(current.graph, "libvirt-dependencies")
	if savedVM.Status == "partial" && !savedVM.Stale &&
		savedVM.Detail == "Some VM definitions or status fields were unavailable or could not be validated." &&
		(finished.scope.Libvirt || len(finished.scope.LibvirtNames) > 0 ||
			savedVM.ObservedAt != activityCoverage(previous.graph, savedVM.Source).ObservedAt) {
		retry.scope.Libvirt = true
	}
	if !finished.scope.DeferStorage {
		// A storage-scoped request must publish a receipt for the exact
		// snapshot. Other requests may reuse its unchanged observation.
		retry.scope.Storage = !activityStorageVerified(dir, current, runtime,
			finished.scope.Storage || finished.sharesRetry || requireStorageReceipt)
		shares := activityCoverage(current.graph, "unraid-shares")
		storageAt := activityCoverage(current.graph, "unraid-storage").ObservedAt
		// A share listing can fail while disk and path verification succeeds.
		// Retry a failed listing only when this capture attempted storage.
		retry.sharesRetry = !retry.scope.Storage && shares.Status != "" && !activitySharesComplete(shares) &&
			(finished.scope.Storage || finished.sharesRetry || storageAt != activityCoverage(previous.graph, "unraid-storage").ObservedAt)
	}
	return retry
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
	observe    func(context.Context, func(hostevents.Event)) func()
	mover      func() hostevents.Mover
	mount      func() ([32]byte, bool)
	refresh    func(context.Context, nativeCaptureRequest) int
	surface    func(context.Context, string, ...string)
	ready      func() error
	interval   time.Duration
	settle     time.Duration
	retryDelay time.Duration
}

func observeHostActivity(ctx context.Context, dir string, runtime activityRuntime) error {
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
		shares := activityCoverage(snapshot.graph, "unraid-shares")
		pending.sharesRetry = shares.Status != "" && !activitySharesComplete(shares)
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
	if at, usable := activityStorageCoverage(snapshot.graph); usable {
		proof := readStorageObservation(dir)
		if !mountKnown || proof.ObservedAt != at || proof.Mount.Digest != hex.EncodeToString(mountDigest[:]) || proof.Mount.Marker != mountMark {
			pending.apply(hostevents.Event{Kind: "storage"})
		}
	}

	var inflight pendingActivity
	var beforeCapture activitySnapshot
	var refreshing bool
	var storageNeedsReceipt bool
	var unconfirmedSnapshot string
	var lastChanges []string
	var nextCapture time.Time
	var lastHeartbeat time.Time
	var lastChangeAt string
	var lastState []byte
	var alerts activityAlertBaseline
	completion := make(chan int, 1)
	retryDelay := runtime.retryDelay
	if retryDelay <= 0 {
		retryDelay = minCaptureInterval
	}
	updateAlerts := func() {
		at, verified := activityStorageCoverage(snapshot.graph)
		when, _ := time.Parse(time.RFC3339Nano, at)
		if !verified || !when.After(alerts.observedAt) || !activityStorageVerified(dir, snapshot, runtime, false) {
			return
		}
		for _, finding := range alerts.observe(snapshot.graph, at, when) {
			runtime.surface(ctx, "impactguard-notify", finding)
		}
	}
	updateAlerts()
	updateSnapshot := func() {
		snapshot = readActivitySnapshot(dir, snapshot)
		// A foreground capture can commit its snapshot before its receipt.
		// Revisit the same snapshot on the next poll until its proof arrives.
		updateAlerts()
	}
	writeStatus := func() error {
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
			PendingStorage: pending.scope.Storage || inflight.scope.Storage || storageNeedsReceipt || mover.State != "idle",
		}, MountMarker: mountMark}
		if observed, usable := activityStorageCoverage(snapshot.graph); usable {
			record.StorageObservedAt = observed
			record.StorageSnapshot = activityIdentity(snapshot.info)
		}
		if mountKnown {
			record.MountDigest = hex.EncodeToString(mountDigest[:])
		}
		state, err := json.Marshal(record)
		if err != nil {
			return err
		}
		if !bytes.Equal(lastState, state) {
			lastChangeAt = now.UTC().Format(time.RFC3339Nano)
		} else if now.Sub(lastHeartbeat) < activityHeartbeatInterval {
			return nil
		}
		record.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
		record.Generation, record.LastChangeAt = lastChangeAt, lastChangeAt
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		if err := inventory.WriteAtomic(dir, hostActivityLog, raw); err != nil {
			return err
		}
		lastHeartbeat, lastState = now, state
		return nil
	}
	if err := writeStatus(); err != nil {
		return errors.New("native watcher could not publish its initial status")
	}
	if runtime.ready != nil {
		if err := runtime.ready(); err != nil {
			return errors.New("native watcher could not signal readiness")
		}
	}

	for {
		select {
		case <-ctx.Done():
			if refreshing {
				<-completion
			}
			return nil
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
			now := time.Now()
			nextCapture = now.Add(runtime.settle)
			switch status {
			case 200:
				lastChanges = finished.labels()
				updateSnapshot()
				deferred := finished.scope.DeferStorage
				finished = unverifiedActivityWork(dir, finished, beforeCapture, snapshot, runtime, storageNeedsReceipt)
				if !deferred {
					storageNeedsReceipt = finished.scope.Storage
					unconfirmedSnapshot = snapshot.id
				}
			case 429:
				// A foreground capture or the shared cooldown prevented an
				// attempt. Retain the scope without spending a retry.
				freshWork := pending.needsCapture()
				pending.retain(finished)
				if !freshWork {
					pending.retries = finished.retries
				}
				nextCapture = now.Add(retryDelay)
				finished = pendingActivity{}
			default:
				if finished.scope.Storage {
					storageNeedsReceipt = true
					unconfirmedSnapshot = beforeCapture.id
				}
			}
			beforeCapture = activitySnapshot{}
			if finished.needsCapture() && finished.retries < maxActivityRetries {
				freshWork := pending.needsCapture()
				pending.retain(finished)
				if !freshWork {
					pending.retries = finished.retries + 1
					nextCapture = now.Add(retryDelay << finished.retries)
				}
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
			// A foreground capture can supply the missing receipt after
			// auto-retries have stopped. Only retire queued storage retries;
			// fresh native events still require their own reconciliation.
			if storageNeedsReceipt && !refreshing && unconfirmedSnapshot != snapshot.id &&
				activityStorageVerified(dir, snapshot, runtime, true) {
				storageNeedsReceipt = false
				changed = true
				if pending.retries > 0 {
					pending.scope.Storage = false
				}
			}
			if pending.sharesRetry && activitySharesComplete(activityCoverage(snapshot.graph, "unraid-shares")) {
				pending.sharesRetry = false
			}
			allowed := mover.State == "idle" || mover.State == "unknown" && pending.needsWorkloadCapture()
			if !refreshing && pending.needsCapture() && allowed && !time.Now().Before(nextCapture) {
				// A later native event opens another chance to repair
				// storage that exhausted its previous retry budget.
				pending.scope.Storage = pending.scope.Storage || storageNeedsReceipt
				inflight, pending = pending, pendingActivity{}
				beforeCapture = snapshot
				if mover.State == "unknown" {
					inflight.scope.Storage, inflight.scope.DeferStorage = false, true
					inflight.sharesRetry = false
					// Keep storage fenced. An actual Mover transition to
					// idle will queue the storage scope independently.
					storageNeedsReceipt = true
					unconfirmedSnapshot = snapshot.id
				}
				refreshing, changed = true, true
				request := nativeCaptureRequest{Scope: inflight.scope, Trigger: "watcher", Events: inflight.labels()}
				request.Scope.Storage = request.Scope.Storage || inflight.sharesRetry
				go func() {
					completion <- runtime.refresh(ctx, request)
				}()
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

type activityAlertNode struct {
	name, kind, state string
}

type activityAlertBaseline struct {
	observedAt time.Time
	topology   map[string]activityAlertNode
	paths      map[string]activityAlertNode
}

func (baseline *activityAlertBaseline) observe(current model.Graph, at string, when time.Time) []string {
	if !when.After(baseline.observedAt) {
		return nil
	}
	next := activityAlertBaseline{observedAt: when, topology: make(map[string]activityAlertNode), paths: make(map[string]activityAlertNode)}
	findings := make(map[string]bool)
	for _, node := range current.Nodes {
		previousSource, nextSource := baseline.topology, next.topology
		if node.Kind == "storage_path" {
			previousSource, nextSource = baseline.paths, next.paths
		}
		before := previousSource[node.ID]
		if before.kind != node.Kind || before.name != node.Name {
			before = activityAlertNode{}
		}
		state := activityAlertState(node, at)
		if state == "" {
			// An unresolved check does not erase a decisive observation for
			// a component still present in the inventory.
			if before.state != "" {
				nextSource[node.ID] = before
			}
			continue
		}
		nextSource[node.ID] = activityAlertNode{name: node.Name, kind: node.Kind, state: state}
		switch {
		case before.state == "healthy" && state == "degraded":
			findings["pool-degraded"] = true
		case before.state == "direct" && state == "emulated":
			findings["array-emulated"] = true
		case before.state == "verified" && (state == "path-missing" || state == "mount-missing"):
			findings[state] = true
		}
	}
	*baseline = next
	var result []string
	for finding := range findings {
		result = append(result, finding)
	}
	slices.Sort(result)
	return result
}

func activityAlertState(node model.Node, at string) string {
	if node.Kind == "storage_path" {
		resolution := node.Attributes["storage_resolution"]
		switch {
		case resolution == "verified":
			return "verified"
		case model.IsObservedMissingStoragePath(node):
			return "path-missing"
		case resolution == "unresolved" && node.Attributes[model.StorageUnresolvedReasonAttribute] == model.StorageMountNotFound:
			return "mount-missing"
		}
		return ""
	}
	if node.Attributes["storage_topology_observed_at"] != at {
		return ""
	}
	switch node.Kind {
	case "pool":
		if health := node.Attributes["storage_health"]; health == "healthy" || health == "degraded" {
			return health
		}
	case "disk":
		if access := node.Attributes["storage_array_access"]; access == "direct" || access == "emulated" {
			return access
		}
	}
	return ""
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
			if disk || c.Status != "complete" {
				return "", false
			}
			disk = true
		case "storage-path-resolution":
			if paths || c.Status != "complete" && c.Status != "partial" {
				return "", false
			}
			paths = true
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(at)); err != nil {
		return "", false
	}
	return at, disk && paths
}
