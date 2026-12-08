package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestFixedDiagnosticVersions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "version")
	for _, tc := range []struct {
		input, want string
		plugin      bool
	}{
		{"2026.12.07.01\n", "2026.12.07.01", true},
		{"version=\"7.4.1\"\n", "7.4.1", false},
		{"version=7.2.9\n", "7.2.9", false},
		{"version=\"7.4.1\"\nname=secret", "", false},
		{"version=7.4.1\"", "", false},
		{"2026.12.07.01+secret", "", true},
		{strings.Repeat("X", maxInstallVersionBytes+1), "", false},
	} {
		if err := os.WriteFile(path, []byte(tc.input), 0644); err != nil {
			t.Fatal(err)
		}
		pattern := unraidRelease
		if tc.plugin {
			pattern = pluginRelease
		}
		if version := readFixedVersion(path, pattern); version != tc.want {
			t.Fatalf("got %q, want %q", version, tc.want)
		}
	}
	if err := os.WriteFile(path, []byte("2026.12.07.01\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if version := readFixedVersion(filepath.Join(dir, "alias"), pluginRelease); version != "" {
		t.Fatal("accepted symlinked version marker")
	}
	if err := os.Chmod(path, 0664); err != nil {
		t.Fatal(err)
	}
	if version := readFixedVersion(path, pluginRelease); version != "" {
		t.Fatal("accepted group-writable version marker")
	}
}

func TestDiagnosticsInputDoesNotCreateState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	meta, file := diagnosticsInput(dir)
	if file != nil || meta.RuntimeState != "absent" || meta.SnapshotState != "absent" ||
		meta.HistoryState != "absent" || meta.CaptureJournalState != "absent" {
		t.Fatalf("unexpected absent-state result: %+v", meta)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("diagnostics created runtime state")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(dir), "unrelated")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"snapshot.json", "history", captureJournalName} {
		if err := os.Symlink(outside, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	meta, file = diagnosticsInput(dir)
	if file != nil || meta.RuntimeState != "ready" || meta.SnapshotState != "rejected" ||
		meta.HistoryState != "rejected" || meta.CaptureJournalState != "rejected" {
		t.Fatalf("unsafe state was accepted: %+v", meta)
	}
	if entries := beginCaptureJournal(dir, time.Now(), nil); entries != nil {
		t.Fatal("accepted an unsafe journal for replacement")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "private" {
		t.Fatal("unsafe journal attempt affected unrelated data")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatal("diagnostics wrote runtime state")
	}
}

func TestCaptureDiagnosticsRecordsPartialAndRateLimitedRefreshes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	partial := false
	source := func(name string) model.Graph {
		return model.Graph{
			SchemaVersion: "1.0", Origin: name, CollectedAt: time.Now().UTC().Format(time.RFC3339Nano),
			Coverage: []model.Coverage{{Source: name, Status: "complete", Detail: "private-host.got.example"}},
		}
	}
	providers := inventory.Providers{
		Docker: func(context.Context) (model.Graph, error) {
			if partial {
				return model.Graph{}, errors.New("raw collector error contains TEST_SECRET")
			}
			return source("docker"), nil
		},
		Libvirt: func(context.Context) (model.Graph, error) { return source("libvirt"), nil },
		Storage: func(context.Context, []model.Node) (model.Graph, error) {
			g := source("unraid-storage")
			if partial {
				g.Coverage = append(g.Coverage,
					model.Coverage{Source: "unraid-shares", Status: "unavailable"},
					model.Coverage{Source: "storage-path-resolution", Status: "unavailable", Reason: "mountinfo_read_failed"},
				)
			}
			return g, nil
		},
		DockerTemplates: func(context.Context, model.Graph) (model.Graph, error) {
			return source("docker-templates"), nil
		},
		DockerEngine: func(context.Context, model.Graph) (model.Graph, error) {
			return source("docker-engine"), nil
		},
		OperatorDependencies: func(context.Context, model.Graph) (model.Graph, error) {
			return source("operator-dependencies"), nil
		},
	}
	if status, _ := refreshInventory(dir, providers); status != 200 {
		t.Fatalf("first refresh returned %d", status)
	}
	if status, _ := refreshInventory(dir, providers); status != 429 {
		t.Fatalf("repeat refresh returned %d", status)
	}
	first, state := readCaptureJournal(dir)
	if state != "available" || len(first) != 1 || first[0].Outcome != "succeeded" || first[0].HistoryOutcome != "saved" {
		t.Fatalf("unexpected initial journal: %s %#v", state, first)
	}
	if err := inventory.WriteAtomic(dir, "last-attempt", []byte(strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10))); err != nil {
		t.Fatal(err)
	}
	partial = true
	if status, _ := refreshInventory(dir, providers); status != 200 {
		t.Fatalf("partial refresh returned %d", status)
	}
	meta, file := diagnosticsInput(dir)
	if file != nil {
		file.Close()
	}
	if meta.SnapshotState != "available" || meta.HistoryState != "available" || meta.HistorySnapshots != 2 ||
		meta.CaptureJournalState != "available" || len(meta.Captures) != 2 {
		t.Fatalf("unexpected native diagnostics: %#v", meta)
	}
	last := meta.Captures[1]
	if last.Outcome != "partial" || len(last.Sources) != 6 || last.Sources[0].Source != "docker" ||
		last.Sources[0].Outcome != "failed" || last.Sources[1].Outcome != "complete" || last.HistoryOutcome != "saved" ||
		last.Sources[2].Outcome != "partial" || last.Sources[2].Reason != "mountinfo_read_failed" {
		t.Fatalf("partial refresh lost source outcomes: %#v", last)
	}
	for index, source := range []string{"docker-templates", "docker-engine", "operator-dependencies"} {
		if measurement := last.Sources[index+3]; measurement.Source != source || measurement.Outcome != "complete" {
			t.Fatalf("supplemental source measurement missing: %+v", measurement)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, captureJournalName))
	if err != nil || strings.Contains(string(raw), "private-host") || strings.Contains(string(raw), "TEST_SECRET") {
		t.Fatal("journal read failed or contained raw collector input")
	}
}

func TestCaptureJournalRetentionAndMalformedInput(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for i := 0; i < captureJournalLimit+4; i++ {
		beginCaptureJournal(dir, now.Add(time.Duration(i)*time.Second), nil)
	}
	entries, state := readCaptureJournal(dir)
	if state != "available" || len(entries) != captureJournalLimit || !entries[0].At.Equal(now.Add(4*time.Second)) ||
		entries[len(entries)-1].Outcome != "in_progress" {
		t.Fatalf("journal retention or pending state failed: %s %d", state, len(entries))
	}
	if err := os.WriteFile(filepath.Join(dir, captureJournalName), []byte(`{"version":1,"captures":[],"unknown":"private"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if entries, state := readCaptureJournal(dir); state != "invalid" || len(entries) != 0 {
		t.Fatal("malformed journal was accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, captureJournalName), []byte(`{"version":1,"captures":[{"At":"2026-12-07T00:00:00Z","DurationMS":15,"Outcome":"partial","HistoryOutcome":"saved","Sources":[{"Source":"libvirt","Outcome":"unavailable","DurationMS":3,"Reason":"arbitrary private text"}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if entries, state := readCaptureJournal(dir); state != "invalid" || len(entries) != 0 {
		t.Fatal("journal allowed an arbitrary collector reason")
	}
}

func TestDiagnosticRuntimeObservesSafeFilesWithoutOpeningTheirContents(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := runtimeDirectory(dir, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	put := func(name, data string) {
		t.Helper()
		if err := inventory.WriteAtomic(dir, name, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	heartbeat := now.Add(-time.Minute).Format(time.RFC3339Nano)
	put(hostActivityLog, `{"watcher":"active","updated_at":"`+heartbeat+
		`","last_change_at":"private-fixture","pending_storage":true,"refreshing":true,"changes":["docker","private-fixture","docker"]}`)
	put("capture.lock", "")
	put("capture-generations.json", "private-fixture")
	put("last-attempt", strconv.FormatInt(now.Unix(), 10))
	if err := os.Symlink(filepath.Join(dir, "capture.lock"), filepath.Join(dir, hostWatchLock)); err != nil {
		t.Fatal(err)
	}
	raw := runtimeDetails(dir, now)
	if raw.ActivityFile != "available" || raw.WatcherState != "stale" || raw.HeartbeatAt != heartbeat ||
		raw.LastChangeAt != "" || raw.Refreshing || !raw.StoragePending || strings.Join(raw.Events, ",") != "docker" ||
		raw.CaptureLock != "available" || raw.WatcherLock != "rejected" || raw.GenerationFile != "available" ||
		raw.RateLimitFile != "available" || !raw.RateLimited {
		t.Fatalf("unexpected diagnostics metadata: %+v", raw)
	}
	put(hostActivityLog, `{} {}`)
	put("last-attempt", "private-fixture")
	raw = runtimeDetails(dir, now)
	if raw.ActivityFile != "invalid" || raw.RateLimitFile != "invalid" || raw.RateLimited {
		t.Fatalf("malformed runtime files were not reported safely: %+v", raw)
	}
}

func TestCaptureJournalKeepsScopeCountsAndPublishedSourceDisposition(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	fallback := false
	source := func(name string) model.Graph {
		return model.Graph{SchemaVersion: "1.0", Origin: name, CollectedAt: time.Now().UTC().Format(time.RFC3339Nano),
			Coverage: []model.Coverage{{Source: name, Status: "complete"}}}
	}
	providers := inventory.Providers{
		Docker:  func(context.Context) (model.Graph, error) { return source("docker"), nil },
		Libvirt: func(context.Context) (model.Graph, error) { return source("libvirt"), nil },
		Storage: func(context.Context, []model.Node) (model.Graph, error) {
			if fallback {
				return model.Graph{}, errStorageChanging
			}
			return source("unraid-storage"), nil
		},
		RefreshDocker: func(_ context.Context, cached model.Graph, _ []string) (model.Graph, error) {
			if fallback {
				return model.Graph{}, errors.New("targeted fixture failed")
			}
			return cached, nil
		},
	}
	if status, _ := refreshInventory(dir, providers); status != 200 {
		t.Fatalf("first capture returned %d", status)
	}
	old := strconv.FormatInt(time.Now().Add(-time.Minute).Unix(), 10)
	if err := inventory.WriteAtomic(dir, "last-attempt", []byte(old)); err != nil {
		t.Fatal(err)
	}
	request := nativeCaptureRequest{
		Scope:   inventory.Scope{DockerIDs: []string{"private-container-target"}, DeferStorage: true},
		Trigger: "watcher", Events: []string{"docker", "mover"},
	}
	if status, _ := refreshInventoryScoped(context.Background(), dir, providers, request, nil); status != 200 {
		t.Fatalf("scoped capture returned %d", status)
	}
	if err := inventory.WriteAtomic(dir, "last-attempt", []byte(old)); err != nil {
		t.Fatal(err)
	}
	fallback = true
	request.DeferStorage, request.Storage = false, true
	if status, _ := refreshInventoryScoped(context.Background(), dir, providers, request, nil); status != 200 {
		t.Fatalf("fallback capture returned %d", status)
	}
	entries, state := readCaptureJournal(dir)
	if state != "available" || len(entries) != 3 {
		t.Fatalf("missing journal: %s", state)
	}
	first, second, third := entries[0], entries[1], entries[2]
	if first.Scope == nil || first.Scope.Trigger != "webgui" || first.Scope.Docker != "full" || first.Sources[0].Mode != "observed" ||
		second.Scope == nil || second.Scope.Trigger != "watcher" || second.Scope.DockerTargets != 1 || second.Scope.Docker != "targeted" ||
		second.Scope.Libvirt != "reuse_if_current" || second.Scope.Storage != "deferred" ||
		second.Sources[0].Mode != "targeted" || second.Sources[1].Mode != "reused" ||
		second.Sources[2].Mode != "deferred" || !second.Sources[2].Retained {
		t.Fatalf("unexpected collection provenance: %+v %+v", first, second)
	}
	if third.Sources[0].Mode != "fallback_full" || third.Sources[0].Outcome != "complete" ||
		third.Sources[2].Mode != "deferred" || !third.Sources[2].Retained {
		t.Fatalf("fallback or runtime deferral provenance missing: %+v", third.Sources)
	}
	raw, err := os.ReadFile(filepath.Join(dir, captureJournalName))
	if err != nil || strings.Contains(string(raw), "private-container-target") {
		t.Fatal("journal contains a targeted workload identity or is missing")
	}
}

func TestCaptureJournalReadsLegacyAndKeepsDetailedFrameWithinLimit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := runtimeDirectory(dir, true); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 7, 12, 30, 0, 0, time.UTC)
	legacy := `{"version":1,"captures":[{"At":"2026-12-07T12:30:00Z","DurationMS":1,"Outcome":"partial","HistoryOutcome":"saved","Sources":[]}]}`
	if err := inventory.WriteAtomic(dir, captureJournalName, []byte(legacy)); err != nil {
		t.Fatal(err)
	}
	entries, state := readCaptureJournal(dir)
	if state != "available" || len(entries) != 1 || entries[0].Scope != nil {
		t.Fatal("legacy capture journal was incompatible")
	}
	scope := &diagnostics.CaptureScope{Trigger: "watcher", Docker: "targeted", DockerTargets: 24, Libvirt: "targeted",
		LibvirtTargets: 24, Storage: "reuse_if_current",
		EventKinds: []string{"array-log", "configuration", "docker", "hardware", "libvirt", "mover", "network", "storage", "storage-log"}}
	sources := []diagnostics.CaptureSource{}
	for _, source := range []string{"docker", "libvirt", "unraid-storage", "docker-templates", "docker-engine", "operator-dependencies", "unraid-api"} {
		sources = append(sources, diagnostics.CaptureSource{Source: source, Mode: "targeted", Retained: true, Outcome: "unavailable",
			Reason: "storage_backing_unresolved", DurationMS: maxCaptureDurationMS})
	}
	measurements := make([]diagnostics.Capture, captureJournalLimit)
	for i := range measurements {
		measurements[i] = diagnostics.Capture{At: now.Add(time.Duration(i) * time.Second), Scope: scope, Outcome: "partial",
			HistoryOutcome: "saved", DurationMS: maxCaptureDurationMS, Sources: sources}
	}
	saveCaptureJournal(dir, measurements)
	native, _ := diagnosticsInput(dir)
	raw, err := json.Marshal(native)
	if err != nil || len(raw) > nativeDiagnosticsMax || native.CaptureJournalState != "available" || len(native.Captures) < 12 ||
		!native.Captures[len(native.Captures)-1].At.Equal(measurements[len(measurements)-1].At) {
		t.Fatalf("detailed journal did not preserve bounded recent captures: bytes=%d entries=%d state=%s", len(raw), len(native.Captures), native.CaptureJournalState)
	}
}

func TestInterruptedCaptureJournalSettlesWithoutSpeculatingAboutHistory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := runtimeDirectory(dir, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	saveCaptureJournal(dir, []diagnostics.Capture{
		{At: now.Add(-captureWorkerLimit), Outcome: "in_progress", HistoryOutcome: "unknown"},
		{At: now.Add(-time.Second), Outcome: "in_progress", HistoryOutcome: "unknown"},
	})
	meta, _ := diagnosticsInput(dir)
	if len(meta.Captures) != 2 || meta.Captures[0].Outcome != "timed_out" || meta.Captures[1].Outcome != "in_progress" {
		t.Fatalf("diagnostic read must project only the expired capture: %+v", meta.Captures)
	}
	entries, _ := readCaptureJournal(dir)
	if entries[0].Outcome != "in_progress" {
		t.Fatal("diagnostics changed the on-disk capture journal")
	}
	beginCaptureJournal(dir, now, nil)
	entries, _ = readCaptureJournal(dir)
	if len(entries) != 3 || entries[0].Outcome != "timed_out" || entries[0].DurationMS != captureWorkerLimit.Milliseconds() ||
		entries[1].Outcome != "failed" || entries[1].DurationMS != 0 || entries[2].Outcome != "in_progress" {
		t.Fatalf("new capture did not reconcile interrupted attempts: %+v", entries)
	}
	for _, entry := range entries {
		if entry.HistoryOutcome != "unknown" {
			t.Fatalf("an interrupted attempt cannot establish the history outcome: %+v", entry)
		}
	}
}

func TestDiagnosticReadsSeeAnInFlightCapture(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	started, release := make(chan struct{}), make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	source := func(name string) model.Graph {
		return model.Graph{SchemaVersion: "1.0", Origin: name, CollectedAt: time.Now().UTC().Format(time.RFC3339),
			Coverage: []model.Coverage{{Source: name, Status: "complete"}}}
	}
	stop := release
	providers := inventory.Providers{
		Docker: func(context.Context) (model.Graph, error) {
			close(started)
			<-stop
			return source("docker"), nil
		},
		Libvirt: func(context.Context) (model.Graph, error) { return source("libvirt"), nil },
		Storage: func(context.Context, []model.Node) (model.Graph, error) { return source("unraid-storage"), nil },
	}
	finished := make(chan int, 1)
	go func() {
		status, _ := refreshInventory(dir, providers)
		finished <- status
	}()
	select {
	case <-started:
	case status := <-finished:
		t.Fatalf("capture returned before its provider started: %d", status)
	case <-time.After(5 * time.Second):
		t.Fatal("capture did not start")
	}
	if status, _ := refreshInventory(dir, providers); status != 429 {
		t.Fatalf("concurrent refresh returned %d", status)
	}
	meta, _ := diagnosticsInput(dir)
	if len(meta.Captures) != 1 || meta.Captures[0].Outcome != "in_progress" {
		t.Fatalf("diagnostic read hid or changed the running attempt: %#v", meta.Captures)
	}
	close(release)
	release = nil
	select {
	case status := <-finished:
		if status != 200 {
			t.Fatalf("capture returned %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("capture did not complete")
	}
	entries, state := readCaptureJournal(dir)
	if state != "available" || len(entries) != 1 || entries[0].Outcome != "succeeded" {
		t.Fatalf("running journal entry was not finalized: %s %#v", state, entries)
	}
}

func TestReusedCaptureMeasurementsPreserveRelatedCoverageGaps(t *testing.T) {
	steps := []diagnostics.CaptureSource{{Source: "docker"}, {Source: "libvirt"}, {Source: "unraid-storage"}}
	completeCaptureMeasurements(steps, inventory.Scope{}, []model.Coverage{
		{Source: "docker", Status: "complete"},
		{Source: "libvirt", Status: "complete"},
		{Source: "libvirt-dependencies", Status: "partial"},
		{Source: "unraid-storage", Status: "complete"},
		{Source: "unraid-shares", Status: "partial", Stale: true},
		{Source: "storage-path-resolution", Status: "partial", Reason: "mountinfo_partial"},
	})
	want := []diagnostics.CaptureSource{
		{Source: "docker", Mode: "reused", Outcome: "complete"},
		{Source: "libvirt", Mode: "reused", Outcome: "partial"},
		{Source: "unraid-storage", Mode: "reused", Outcome: "partial", Reason: "mountinfo_partial", Retained: true},
	}
	if !slices.Equal(steps, want) {
		t.Fatalf("reused steps lost related coverage: %+v", steps)
	}
}
