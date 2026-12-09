package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	hostStateDir                = "/run/impactguard"
	minCaptureInterval          = 15 * time.Second
	captureTimeLimit            = 28 * time.Second
	captureWorkerLimit          = 30 * time.Second
	captureScopeLimit           = 48 << 10
	captureResponseLimit        = 1024
	captureUnavailable          = `{"error":"Unable to publish inventory. Check plugin state and try again."}`
	recheckInvalid              = `{"code":"invalid_selection","error":"Choose a captured user-share path to recheck."}`
	recheckSnapshotChanged      = `{"code":"snapshot_changed","error":"The inventory snapshot changed. Load the latest snapshot to recheck this path."}`
	recheckStorageChanging      = `{"code":"storage_changing","error":"Storage activity prevented a stable path recheck."}`
	recheckPlacementUnavailable = `{"code":"placement_unavailable","error":"The selected path could not be verified in the current inventory."}`
)

type nativeCaptureRequest struct {
	inventory.Scope
	Trigger         string   `json:"trigger,omitempty"`
	Events          []string `json:"events,omitempty"`
	PlannerSnapshot string   `json:"planner_snapshot,omitempty"`
	PlannerPath     string   `json:"planner_path,omitempty"`
}

func runtimeDirectory(path string, create bool) error {
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(stat.Uid) != os.Geteuid() || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("unsafe inventory runtime directory")
	}
	return nil
}

func openRuntimeFile(dir, name string, flags int, limit int64) (*os.File, error) {
	fd, err := syscall.Open(filepath.Join(dir, name), flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	info, err := file.Stat()
	if err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if ok && int(stat.Uid) == os.Geteuid() && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() <= limit {
			return file, nil
		}
	}
	file.Close()
	return nil, errors.New("unsafe inventory runtime file")
}

func openSnapshot() (*os.File, error) {
	if err := runtimeDirectory(hostStateDir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	snapshot, err := openRuntimeFile(hostStateDir, "snapshot.json", syscall.O_RDONLY, graph.MaxBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return snapshot, err
}

func captureHost(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("native collection requires the Unraid WebGUI worker")
	}
	request := nativeCaptureRequest{Scope: fullCaptureScope(), Trigger: "webgui"}
	if len(args) != 0 {
		if len(args) != 2 || !history.ValidID(args[0]) || !validPathRecheckID(args[1]) {
			return writeCaptureResult(os.Stdout, 400, recheckInvalid)
		}
		request = nativeCaptureRequest{Scope: inventory.Scope{Storage: true}, Trigger: "webgui", PlannerSnapshot: args[0], PlannerPath: args[1]}
	}
	status, body := superviseHostCapture(context.Background(), request)
	return writeCaptureResult(os.Stdout, status, body)
}

func validPathRecheckID(id string) bool {
	digest, ok := strings.CutPrefix(id, "mount:")
	return ok && history.ValidID(digest)
}

func writeCaptureResult(output io.Writer, status int, body string) error {
	_, err := fmt.Fprintf(output, "%d\n\n%s\n", status, body)
	return err
}

func hostCaptureWorker(args []string) error {
	if len(args) != 0 || os.Geteuid() != 0 {
		return errors.New("invalid native collection request")
	}
	request, err := readCaptureScope(os.Stdin)
	if err != nil {
		return err
	}
	gate := &captureStorageGate{
		sampleMount: func() storageMountGeneration {
			return readStorageMountGeneration(hostStateDir, hostevents.MountGeneration)
		},
		readMover: hostevents.ReadMover,
		readPath: func(ctx context.Context, paths []model.Node, id string) (model.Graph, error) {
			return nativeProvider(ctx, "storage", providerInput{Paths: paths, PathRecheck: id})
		},
	}
	status, body := refreshInventoryScoped(context.Background(), hostStateDir, hostInventoryProviders(), request, gate)
	return writeCaptureResult(os.Stdout, status, body)
}

func readCaptureScope(input io.Reader) (nativeCaptureRequest, error) {
	invalid := errors.New("invalid native capture scope")
	var scope *nativeCaptureRequest
	raw, err := io.ReadAll(io.LimitReader(input, captureScopeLimit+1))
	if err != nil || len(raw) > captureScopeLimit {
		return nativeCaptureRequest{}, invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&scope); err != nil || scope == nil || decoder.Decode(new(any)) != io.EOF ||
		len(scope.DockerIDs) > maxActivityTargets || len(scope.LibvirtNames) > maxActivityTargets || !validCaptureEvents(scope.Events) {
		return nativeCaptureRequest{}, invalid
	}
	if scope.Trigger != "" && scope.Trigger != "watcher" && scope.Trigger != "webgui" ||
		scope.Trigger != "watcher" && len(scope.Events) != 0 {
		return nativeCaptureRequest{}, invalid
	}
	if scope.PlannerSnapshot != "" || scope.PlannerPath != "" {
		if !history.ValidID(scope.PlannerSnapshot) || !validPathRecheckID(scope.PlannerPath) || scope.Trigger != "webgui" ||
			!scope.Storage || scope.Docker || scope.Libvirt || scope.DeferStorage || len(scope.DockerIDs) != 0 || len(scope.LibvirtNames) != 0 {
			return nativeCaptureRequest{}, invalid
		}
	}
	for _, targets := range [][]string{scope.DockerIDs, scope.LibvirtNames} {
		for _, target := range targets {
			if target == "" || len(target) > 256 || strings.ContainsAny(target, "\x00\r\n") {
				return nativeCaptureRequest{}, invalid
			}
		}
	}
	return *scope, nil
}

func superviseHostCapture(parent context.Context, request nativeCaptureRequest) (int, string) {
	binary, err := os.Executable()
	if err != nil {
		return 503, captureUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, captureWorkerLimit)
	defer cancel()
	return runCaptureProcess(ctx, binary, request)
}

// A mounted filesystem can keep a metadata syscall blocked after cancellation.
// Keep the deadline outside that worker. Any kernel-blocked worker keeps the
// capture lock until it exits, preventing a second writer from taking over.
func runCaptureProcess(ctx context.Context, binary string, request nativeCaptureRequest) (int, string) {
	wire, err := json.Marshal(request)
	if err != nil || len(wire) > captureScopeLimit {
		return 503, captureUnavailable
	}
	cmd := exec.CommandContext(ctx, binary, "host-capture-worker")
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "TZ=UTC", "GOMEMLIMIT=192MiB"}
	cmd.Stdin = bytes.NewReader(wire)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	stop := sync.OnceValue(func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	})
	cmd.Cancel = stop
	cmd.WaitDelay = 250 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return 503, captureUnavailable
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		// Request termination before the foreground capture command can exit.
		_ = stop()
		return 503, captureUnavailable
	case err := <-done:
		if err != nil || ctx.Err() != nil || output.Len() > captureResponseLimit {
			return 503, captureUnavailable
		}
	}
	status, body, ok := strings.Cut(output.String(), "\n\n")
	if !ok || (status != "200" && status != "400" && status != "409" && status != "429" && status != "503") || !json.Valid([]byte(body)) {
		return 503, captureUnavailable
	}
	code, _ := strconv.Atoi(status)
	return code, strings.TrimSpace(body)
}

func hostInventoryProviders() inventory.Providers {
	full := func(source string) func(context.Context) (model.Graph, error) {
		return func(ctx context.Context) (model.Graph, error) {
			return nativeProvider(ctx, source, providerInput{})
		}
	}
	withGraph := func(source string) func(context.Context, model.Graph) (model.Graph, error) {
		return func(ctx context.Context, g model.Graph) (model.Graph, error) {
			return nativeProvider(ctx, source, providerInput{Graph: &g})
		}
	}
	refresh := func(source string) func(context.Context, model.Graph, []string) (model.Graph, error) {
		return func(ctx context.Context, g model.Graph, targets []string) (model.Graph, error) {
			return nativeProvider(ctx, source, providerInput{Graph: &g, Targets: targets})
		}
	}
	return inventory.Providers{
		Docker:  full("docker"),
		Libvirt: full("libvirt"),
		Storage: func(ctx context.Context, paths []model.Node) (model.Graph, error) {
			return nativeProvider(ctx, "storage", providerInput{Paths: paths})
		},
		DockerTemplates:      withGraph("docker-templates"),
		DockerEngine:         withGraph("docker-engine"),
		OperatorDependencies: withGraph("operator-dependencies"),
		UnraidAPI:            withGraph("unraid-api"),
		RefreshDocker:        refresh("docker-refresh"),
		RefreshLibvirt:       refresh("libvirt-refresh"),
	}
}

func refreshInventory(dir string, providers inventory.Providers) (int, string) {
	return refreshInventoryScoped(context.Background(), dir, providers, nativeCaptureRequest{Scope: fullCaptureScope(), Trigger: "webgui"}, nil)
}

func fullCaptureScope() inventory.Scope {
	return inventory.Scope{Docker: true, Libvirt: true, Storage: true}
}

type captureStorageGate struct {
	sampleMount func() storageMountGeneration
	readMover   func() hostevents.Mover
	readPath    func(context.Context, []model.Node, string) (model.Graph, error)
}

func refreshInventoryScoped(parent context.Context, dir string, providers inventory.Providers, request nativeCaptureRequest, gate *captureStorageGate) (int, string) {
	if err := runtimeDirectory(dir, true); err != nil {
		return 503, captureUnavailable
	}
	lock, err := openRuntimeFile(dir, "capture.lock", syscall.O_RDWR|syscall.O_CREAT, 0)
	if err != nil {
		return 503, captureUnavailable
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return 429, `{"error":"Inventory collection is already running."}`
	}
	var selected model.Node
	if request.PlannerPath != "" {
		var status int
		var body string
		selected, status, body = selectPathRecheck(dir, request)
		if status != 200 {
			return status, body
		}
		if gate == nil || gate.readPath == nil {
			return 503, captureUnavailable
		}
		if gate.readMover().State != "idle" || gate.sampleMount().Digest == "" {
			return 409, recheckStorageChanging
		}
	}

	now := time.Now()
	last, err := openRuntimeFile(dir, "last-attempt", syscall.O_RDONLY, 32)
	if err == nil {
		raw, readErr := io.ReadAll(io.LimitReader(last, 32))
		last.Close()
		if at, parseErr := strconv.ParseInt(string(raw), 10, 64); readErr == nil && parseErr == nil {
			if age := now.Sub(time.Unix(at, 0)); age >= 0 && age < minCaptureInterval {
				return 429, `{"error":"Wait 15 seconds between inventory refreshes."}`
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 503, captureUnavailable
	}
	if err := inventory.WriteAtomic(dir, "last-attempt", []byte(strconv.FormatInt(now.Unix(), 10))); err != nil {
		return 503, captureUnavailable
	}

	scope := request.Scope
	entries := beginCaptureJournal(dir, now, captureScopeDetail(request))
	outcome, historyOutcome := "failed", "skipped"
	var measurements []diagnostics.CaptureSource
	var storageProof storageObservation
	ctx, cancel := context.WithTimeout(parent, captureTimeLimit)
	defer cancel()
	var recheckFailure string
	if selected.ID != "" {
		providers.Storage = func(ctx context.Context, paths []model.Node) (model.Graph, error) {
			if !slices.ContainsFunc(paths, func(node model.Node) bool {
				return node.ID == selected.ID && node.Name == selected.Name && node.Kind == selected.Kind
			}) {
				return model.Graph{}, errors.New("the selected storage path is no longer configured")
			}
			observed, err := gate.readPath(ctx, paths, selected.ID)
			if err == nil && !usableRecheckedPlacement(observed, selected) {
				return model.Graph{}, errors.New("the selected storage path has no new placement observation")
			}
			return observed, err
		}
	}
	if gate != nil {
		collect := providers.Storage
		providers.Storage = func(ctx context.Context, paths []model.Node) (model.Graph, error) {
			snapshot, proof, err := captureStableStorage(ctx, paths, gate.sampleMount, gate.readMover, collect)
			if selected.ID != "" && err != nil && ctx.Err() == nil {
				recheckFailure = recheckPlacementUnavailable
				if errors.Is(err, errStorageChanging) {
					recheckFailure = recheckStorageChanging
				}
				// Do not replace the pinned snapshot with a cached or incomplete
				// collection when the requested evidence could not be obtained.
				cancel()
			}
			storageProof = proof
			return snapshot, err
		}
	}
	if len(entries) != 0 {
		providers, measurements = instrumentCaptureProviders(providers)
		defer func() {
			record := &entries[len(entries)-1]
			record.Outcome = outcome
			record.HistoryOutcome = historyOutcome
			record.DurationMS = measuredDuration(now)
			record.Sources = measurements
			saveCaptureJournal(dir, entries)
		}()
	}
	snapshot, err := inventory.CaptureScoped(ctx, dir, providers, now, func(name string, limit int64) (*os.File, error) {
		return openRuntimeFile(dir, name, syscall.O_RDONLY, limit)
	}, scope)
	if err != nil {
		if recheckFailure != "" {
			return 409, recheckFailure
		}
		if errors.Is(err, context.DeadlineExceeded) {
			outcome = "timed_out"
		}
		return 503, captureUnavailable
	}
	outcome = snapshotOutcome(snapshot)
	var receiptErr error
	if storageProof.ObservedAt != "" {
		receiptErr = publishStorageObservation(dir, snapshot, storageProof, gate.sampleMount, gate.readMover)
	}
	completeCaptureMeasurements(measurements, scope, snapshot.Coverage)
	_, historyErr := history.NewStore(filepath.Join(dir, "history")).Save(snapshot)
	if historyErr != nil {
		historyOutcome = "failed"
	} else {
		historyOutcome = "saved"
	}
	// A late change can reject the receipt after the snapshot was committed.
	// Keep the capture history, but do not report a verified placement recheck.
	if selected.ID != "" && (receiptErr != nil || storageProof.ObservedAt == "") {
		outcome = "failed"
		if errors.Is(receiptErr, errStorageChanging) {
			return 409, recheckStorageChanging
		}
		return 409, recheckPlacementUnavailable
	}
	if historyErr != nil {
		return 200, `{"status":"ok","warning":"Inventory refreshed. The history copy could not be saved."}`
	}
	return 200, `{"status":"ok"}`
}

func selectPathRecheck(dir string, request nativeCaptureRequest) (model.Node, int, string) {
	file, err := openRuntimeFile(dir, "snapshot.json", syscall.O_RDONLY, graph.MaxBytes)
	if errors.Is(err, os.ErrNotExist) {
		return model.Node{}, 409, recheckSnapshotChanged
	}
	if err != nil {
		return model.Node{}, 503, captureUnavailable
	}
	defer file.Close()
	g, err := graph.Decode(file)
	if err != nil {
		return model.Node{}, 503, captureUnavailable
	}
	_, canonical, err := history.Canonical(g)
	if err != nil {
		return model.Node{}, 503, captureUnavailable
	}
	if history.ID(canonical) != request.PlannerSnapshot {
		return model.Node{}, 409, recheckSnapshotChanged
	}
	for _, node := range g.Nodes {
		if node.ID == request.PlannerPath && node.Kind == "storage_path" && node.Attributes["storage_resolution"] == "virtual_share" &&
			strings.HasPrefix(node.Name, "/mnt/user/") && path.Clean(node.Name) == node.Name {
			return node, 200, ""
		}
	}
	return model.Node{}, 400, recheckInvalid
}

func usableRecheckedPlacement(g model.Graph, selected model.Node) bool {
	if g.Validate() != nil || !slices.ContainsFunc(g.Coverage, func(row model.Coverage) bool {
		return row.Source == "unraid-storage" && row.Status == "complete" && !row.Stale
	}) || !slices.ContainsFunc(g.Coverage, func(row model.Coverage) bool {
		return row.Source == "storage-path-resolution" && (row.Status == "complete" || row.Status == "partial") && !row.Stale
	}) {
		return false
	}
	for _, node := range g.Nodes {
		if node.ID != selected.ID || node.Name != selected.Name || node.Kind != selected.Kind {
			continue
		}
		if node.Attributes["storage_resolution"] == "verified" {
			return true
		}
		placement, ok := model.DecodeStorageFileVerification(node.Attributes[model.StorageFileVerificationAttribute])
		return ok && placement.ObservedAt == g.CollectedAt &&
			(placement.Complete || placement.Verified > 0 || placement.MultipleLocations > 0)
	}
	return false
}
