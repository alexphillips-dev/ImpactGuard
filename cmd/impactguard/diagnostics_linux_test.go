package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	if entries := beginCaptureJournal(dir, time.Now()); entries != nil {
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
		beginCaptureJournal(dir, now.Add(time.Duration(i)*time.Second))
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
	beginCaptureJournal(dir, now)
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
