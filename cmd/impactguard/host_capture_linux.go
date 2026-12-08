package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/collector"
	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	hostStateDir       = "/run/impactguard"
	minCaptureInterval = 15 * time.Second
)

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
	if len(args) != 0 || os.Geteuid() != 0 {
		return errors.New("native collection requires the Unraid WebGUI worker")
	}
	status, body := refreshInventory(hostStateDir, hostInventoryProviders())
	_, err := fmt.Fprintf(os.Stdout, "%d\n\n%s\n", status, body)
	return err
}

func hostInventoryProviders() inventory.Providers {
	return inventory.Providers{
		Docker:  collector.CollectUnraidDocker,
		Libvirt: collector.CollectLibvirt,
		Storage: func(ctx context.Context, paths []model.Node) (model.Graph, error) {
			return captureStableStorage(ctx, paths, hostevents.ReadMover, collector.CollectStorage)
		},
		DockerTemplates:      collector.CollectDockerTemplates,
		DockerEngine:         collector.CollectDockerEngine,
		OperatorDependencies: collector.CollectOperatorDependencies,
		UnraidAPI:            collector.CollectUnraidGraphQL,
		RefreshDocker:        collector.RefreshUnraidDocker,
		RefreshLibvirt:       collector.RefreshLibvirtDomains,
	}
}

func captureStableStorage(ctx context.Context, paths []model.Node, readMover func() hostevents.Mover,
	collect func(context.Context, []model.Node) (model.Graph, error),
) (model.Graph, error) {
	unstable := errors.New("storage verification deferred during native activity")
	if readMover().State != "idle" {
		return model.Graph{}, unstable
	}
	snapshot, err := collect(ctx, paths)
	if err == nil && readMover().State != "idle" {
		return model.Graph{}, unstable
	}
	return snapshot, err
}

func refreshInventory(dir string, providers inventory.Providers) (int, string) {
	return refreshInventoryScoped(context.Background(), dir, providers, inventory.Scope{Docker: true, Libvirt: true, Storage: true})
}

func refreshInventoryScoped(parent context.Context, dir string, providers inventory.Providers, scope inventory.Scope) (int, string) {
	const unavailable = `{"error":"Unable to publish inventory. Check plugin state and try again."}`
	if err := runtimeDirectory(dir, true); err != nil {
		return 503, unavailable
	}
	lock, err := openRuntimeFile(dir, "capture.lock", syscall.O_RDWR|syscall.O_CREAT, 0)
	if err != nil {
		return 503, unavailable
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return 429, `{"error":"Inventory collection is already running."}`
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
		return 503, unavailable
	}
	if err := inventory.WriteAtomic(dir, "last-attempt", []byte(strconv.FormatInt(now.Unix(), 10))); err != nil {
		return 503, unavailable
	}

	entries := beginCaptureJournal(dir, now)
	outcome, historyOutcome := "failed", "skipped"
	if len(entries) != 0 {
		var measurements []diagnostics.CaptureSource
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
	ctx, cancel := context.WithTimeout(parent, 28*time.Second)
	defer cancel()
	snapshot, err := inventory.CaptureScoped(ctx, dir, providers, now, func(name string, limit int64) (*os.File, error) {
		return openRuntimeFile(dir, name, syscall.O_RDONLY, limit)
	}, scope)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			outcome = "timed_out"
		}
		return 503, unavailable
	}
	outcome = snapshotOutcome(snapshot)
	if _, err := history.NewStore(filepath.Join(dir, "history")).Save(snapshot); err != nil {
		historyOutcome = "failed"
		return 200, `{"status":"ok","warning":"Inventory refreshed. The history copy could not be saved."}`
	}
	historyOutcome = "saved"
	return 200, `{"status":"ok"}`
}
