package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	captureJournalName     = "capture-diagnostics.json"
	captureJournalBytes    = 24 << 10
	captureJournalLimit    = diagnostics.MaxCaptures
	maxCaptureDurationMS   = 10 * 60 * 1000
	installedVersionFile   = "/usr/local/libexec/impactguard/version"
	unraidVersionFile      = "/etc/unraid-version"
	maxInstallVersionBytes = 128
)

var (
	pluginRelease = regexp.MustCompile(`^([0-9]{4}\.[0-9]{2}\.[0-9]{2}\.[0-9]{2})$`)
	unraidRelease = regexp.MustCompile(`^version=(?:"([0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,3})"|([0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,3}))$`)
)

func readFixedVersion(path string, pattern *regexp.Regexp) string {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return ""
	}
	file := os.NewFile(uintptr(fd), "")
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > maxInstallVersionBytes {
		return ""
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(file, maxInstallVersionBytes+1))
	if err != nil || len(data) > maxInstallVersionBytes {
		return ""
	}
	matches := pattern.FindStringSubmatch(strings.TrimSpace(string(data)))
	if len(matches) < 2 {
		return ""
	}
	for _, match := range matches[1:] {
		if match != "" {
			return match
		}
	}
	return ""
}

func diagnosticsInput(dir string) (diagnostics.Native, *os.File) {
	result := diagnostics.Native{
		RuntimeState: "unknown", SnapshotState: "unknown", CaptureJournalState: "unknown", HistoryState: "unknown",
		PluginVersion: readFixedVersion(installedVersionFile, pluginRelease),
		UnraidVersion: readFixedVersion(unraidVersionFile, unraidRelease),
	}
	if err := runtimeDirectory(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			result.RuntimeState, result.SnapshotState, result.CaptureJournalState, result.HistoryState = "absent", "absent", "absent", "absent"
		} else {
			result.RuntimeState, result.SnapshotState, result.CaptureJournalState, result.HistoryState = "rejected", "rejected", "rejected", "rejected"
		}
		return result, nil
	}
	result.RuntimeState = "ready"
	file, err := openRuntimeFile(dir, "snapshot.json", syscall.O_RDONLY, graph.MaxBytes)
	switch {
	case errors.Is(err, os.ErrNotExist):
		result.SnapshotState = "absent"
	case err != nil:
		result.SnapshotState = "rejected"
	default:
		result.SnapshotState = "available"
	}
	result.Captures, result.CaptureJournalState = readCaptureJournal(dir)
	settleInterruptedCaptures(result.Captures, time.Now(), false)
	result.HistorySnapshots, result.HistoryUnavailable, err = history.NewStore(filepath.Join(dir, "history")).DiagnosticFileCounts()
	switch {
	case err == nil:
		result.HistoryState = "available"
	case errors.Is(err, os.ErrNotExist):
		result.HistoryState = "absent"
	case errors.Is(err, history.ErrBusy):
		result.HistoryState = "busy"
	case errors.Is(err, history.ErrUnsafe):
		result.HistoryState = "rejected"
	default:
		result.HistoryState = "unavailable"
	}
	return result, file
}

type journalContents struct {
	Version  int                   `json:"version"`
	Captures []diagnostics.Capture `json:"captures"`
}

func readCaptureJournal(dir string) ([]diagnostics.Capture, string) {
	file, err := openRuntimeFile(dir, captureJournalName, syscall.O_RDONLY, captureJournalBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "absent"
	}
	if err != nil {
		return nil, "rejected"
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, "rejected"
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return nil, "rejected"
	}
	raw, err := io.ReadAll(io.LimitReader(file, captureJournalBytes+1))
	if err != nil || len(raw) > captureJournalBytes {
		return nil, "rejected"
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var journal journalContents
	if err := decoder.Decode(&journal); err != nil || journal.Version != 1 || !validCaptures(journal.Captures) {
		return nil, "invalid"
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, "invalid"
	}
	return journal.Captures, "available"
}

func validCaptures(entries []diagnostics.Capture) bool {
	if len(entries) == 0 || len(entries) > captureJournalLimit {
		return false
	}
	for _, capture := range entries {
		if capture.At.IsZero() || capture.DurationMS < 0 || capture.DurationMS > maxCaptureDurationMS || len(capture.Sources) > 7 {
			return false
		}
		switch capture.Outcome {
		case "succeeded", "partial", "unavailable", "failed", "timed_out", "in_progress":
		default:
			return false
		}
		switch capture.HistoryOutcome {
		case "saved", "failed", "skipped", "unknown":
		default:
			return false
		}
		seen := map[string]bool{}
		for _, source := range capture.Sources {
			switch source.Source {
			case "docker", "libvirt", "unraid-storage", "docker-templates", "docker-engine", "operator-dependencies", "unraid-api":
			default:
				return false
			}
			if seen[source.Source] || source.DurationMS < 0 || source.DurationMS > maxCaptureDurationMS || !model.KnownCoverageReason(source.Reason) {
				return false
			}
			seen[source.Source] = true
			switch source.Outcome {
			case "complete", "partial", "unavailable", "failed", "timed_out", "unknown":
			default:
				return false
			}
		}
	}
	return true
}

func saveCaptureJournal(dir string, entries []diagnostics.Capture) {
	if !validCaptures(entries) {
		return
	}
	raw, err := json.Marshal(journalContents{Version: 1, Captures: entries})
	if err == nil && len(raw) <= captureJournalBytes {
		// Diagnostics recording is best effort. A journal failure must not
		// interrupt capture or prevent publication of the inventory snapshot.
		_ = inventory.WriteAtomic(dir, captureJournalName, raw)
	}
}

func beginCaptureJournal(dir string, start time.Time) []diagnostics.Capture {
	entries, state := readCaptureJournal(dir)
	if state == "rejected" {
		return nil
	}
	// The caller holds the capture lock. An unfinished attempt here cannot
	// belong to a running worker, even if it stopped before its deadline.
	settleInterruptedCaptures(entries, start, true)
	if len(entries) == captureJournalLimit {
		entries = entries[1:]
	}
	entries = append(entries, diagnostics.Capture{At: start.UTC(), Outcome: "in_progress", HistoryOutcome: "unknown"})
	saveCaptureJournal(dir, entries)
	return entries
}

func settleInterruptedCaptures(entries []diagnostics.Capture, now time.Time, lockHeld bool) {
	for i := range entries {
		entry := &entries[i]
		if entry.Outcome != "in_progress" {
			continue
		}
		if now.Sub(entry.At) >= captureWorkerLimit {
			entry.DurationMS = captureWorkerLimit.Milliseconds()
			entry.Outcome = "timed_out"
		} else if lockHeld {
			entry.Outcome = "failed"
		}
	}
}

func measuredDuration(start time.Time) int64 {
	return min(max(time.Since(start).Milliseconds(), 0), maxCaptureDurationMS)
}

func observeProvider(ctx context.Context, name string, started time.Time, g model.Graph, err error) diagnostics.CaptureSource {
	outcome := "unknown"
	reason := ""
	for _, source := range g.Coverage {
		if source.Source == name {
			outcome = source.Status
			reason = source.Reason
			break
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		outcome = "timed_out"
	case err != nil:
		outcome = "failed"
	default:
		switch outcome {
		case "complete", "partial", "unavailable":
		default:
			outcome = "unknown"
		}
		for _, source := range g.Coverage {
			if source.Status == "complete" && !source.Stale {
				continue
			}
			if outcome == "complete" {
				outcome = "partial"
				reason = ""
			}
			if reason == "" && model.KnownCoverageReason(source.Reason) {
				reason = source.Reason
			}
		}
	}
	if !model.KnownCoverageReason(reason) {
		reason = ""
	}
	return diagnostics.CaptureSource{Source: name, Outcome: outcome, DurationMS: measuredDuration(started), Reason: reason}
}

func instrumentCaptureProviders(providers inventory.Providers) (inventory.Providers, []diagnostics.CaptureSource) {
	sources := make([]diagnostics.CaptureSource, 0, 7)
	sources = append(sources,
		diagnostics.CaptureSource{Source: "docker", Outcome: "unknown"},
		diagnostics.CaptureSource{Source: "libvirt", Outcome: "unknown"},
		diagnostics.CaptureSource{Source: "unraid-storage", Outcome: "unknown"},
	)
	// The coordinator waits for both concurrent providers before returning.
	// Each provider owns a separate array element for its measurement.
	result := inventory.Providers{
		Docker: func(ctx context.Context) (model.Graph, error) {
			started := time.Now()
			g, err := providers.Docker(ctx)
			sources[0] = observeProvider(ctx, "docker", started, g, err)
			return g, err
		},
		Libvirt: func(ctx context.Context) (model.Graph, error) {
			started := time.Now()
			g, err := providers.Libvirt(ctx)
			sources[1] = observeProvider(ctx, "libvirt", started, g, err)
			return g, err
		},
		Storage: func(ctx context.Context, paths []model.Node) (model.Graph, error) {
			started := time.Now()
			g, err := providers.Storage(ctx, paths)
			sources[2] = observeProvider(ctx, "unraid-storage", started, g, err)
			return g, err
		},
	}
	wrap := func(name string, collect func(context.Context, model.Graph) (model.Graph, error)) func(context.Context, model.Graph) (model.Graph, error) {
		if collect == nil {
			return nil
		}
		index := len(sources)
		sources = append(sources, diagnostics.CaptureSource{Source: name, Outcome: "unknown"})
		return func(ctx context.Context, docker model.Graph) (model.Graph, error) {
			started := time.Now()
			g, err := collect(ctx, docker)
			sources[index] = observeProvider(ctx, name, started, g, err)
			return g, err
		}
	}
	result.DockerTemplates = wrap("docker-templates", providers.DockerTemplates)
	result.DockerEngine = wrap("docker-engine", providers.DockerEngine)
	result.OperatorDependencies = wrap("operator-dependencies", providers.OperatorDependencies)
	result.UnraidAPI = wrap("unraid-api", providers.UnraidAPI)
	wrapRefresh := func(index int, name string, refresh func(context.Context, model.Graph, []string) (model.Graph, error)) func(context.Context, model.Graph, []string) (model.Graph, error) {
		if refresh == nil {
			return nil
		}
		return func(ctx context.Context, baseline model.Graph, ids []string) (model.Graph, error) {
			started := time.Now()
			g, err := refresh(ctx, baseline, ids)
			sources[index] = observeProvider(ctx, name, started, g, err)
			return g, err
		}
	}
	result.RefreshDocker = wrapRefresh(0, "docker", providers.RefreshDocker)
	result.RefreshLibvirt = wrapRefresh(1, "libvirt", providers.RefreshLibvirt)
	return result, sources
}

func snapshotOutcome(snapshot model.Graph) string {
	available, partial := false, false
	for _, source := range snapshot.Coverage {
		available = available || source.Status == "complete" || source.Status == "partial"
		partial = partial || source.Status != "complete" || source.Stale
	}
	if !available {
		return "unavailable"
	}
	if partial {
		return "partial"
	}
	return "succeeded"
}
