package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestNativeRuntimeProjectionDropsRawIdentifiersAndTimes(t *testing.T) {
	now := time.Date(2026, time.December, 7, 12, 30, 0, 0, time.UTC)
	sentinel := "fixture-private.diagnostic.example"
	heartbeat := now.Add(-10 * time.Second).Format(time.RFC3339Nano)
	g := model.Graph{Origin: "unavailable"}
	native := Native{
		CaptureJournalState: "available",
		RuntimeDetail: &NativeRuntimeDetail{
			ActivityFile: "available", WatcherState: "stale", MoverState: "active", MoverPhase: sentinel,
			HeartbeatAt: heartbeat, LastChangeAt: sentinel, StoragePending: true, Refreshing: true,
			Events:      []string{sentinel, "storage", "storage", "storage-log"},
			CaptureLock: "available", WatcherLock: sentinel, GenerationFile: "rejected", RateLimitFile: "available",
			LastAttemptAt: now.Add(-4 * time.Second), RateLimited: true,
		},
		Captures: []Capture{{
			At: now.Add(-20 * time.Second), Outcome: "partial",
			Scope: &CaptureScope{
				Trigger: "watcher", Docker: "targeted", DockerTargets: 1000, Libvirt: sentinel, LibvirtTargets: 1000,
				Storage: "deferred", EventKinds: []string{sentinel, "mover", "docker", "docker"},
			},
			Sources: []CaptureSource{{Source: "docker", Mode: sentinel}, {Source: "unraid-storage", Mode: "deferred", Retained: true}},
		}},
	}
	bundle := Build(g, &native, 0, now)
	watcher, files := bundle.RuntimeDetail.Watcher, bundle.RuntimeDetail.Files
	if watcher.State != "stale" || watcher.HeartbeatAge != "under_1m" || watcher.LastChangeAge != "unknown" || watcher.MoverPhase != "unknown" ||
		watcher.Refreshing || !watcher.StoragePending || strings.Join(watcher.EventKinds, ",") != "storage,storage-log" ||
		files.LastAcceptedCaptureAge != "under_1m" || !files.RateLimited || files.WatcherLock != "unknown" {
		t.Fatalf("unexpected runtime projection: %+v %+v", watcher, files)
	}
	attempt := bundle.Discovery.Attempts[0]
	if attempt.Scope == nil || attempt.Scope.DockerTargets != MaxCaptureTargets || attempt.Scope.LibvirtTargets != 0 ||
		strings.Join(attempt.Scope.EventKinds, ",") != "docker,mover" || attempt.Sources[0].Mode != "" ||
		attempt.Sources[1].Mode != "deferred" || !attempt.Sources[1].Retained {
		t.Fatalf("unexpected capture projection: %+v", attempt)
	}
	raw, err := json.Marshal(bundle)
	if err != nil || strings.Contains(string(raw), sentinel) || strings.Contains(string(raw), heartbeat) {
		t.Fatal("export contained unsafe runtime details")
	}
}
