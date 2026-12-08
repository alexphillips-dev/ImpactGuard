//go:build linux

package hostevents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSyntheticMoverLifecycleSurvivesStartAndStopBetweenSamples(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan struct{})
	events := make(chan Event, 16)
	go func() {
		defer close(done)
		watchConfigPaths(ctx, []string{dir}, func(_ string, name string) (Event, bool) {
			return ConfigEvent("/var/run", name)
		}, func(event Event) {
			select {
			case events <- event:
			case <-ctx.Done():
			}
		}, func() { close(ready) }, 5*time.Second)
	}()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("fixture watcher did not initialize")
	}
	marker := filepath.Join(dir, "mover.pid")
	if err := os.WriteFile(marker, []byte("42"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event != (Event{Kind: "mover"}) {
			t.Fatalf("unexpected event: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("short Mover run was missed")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fixture watcher did not close")
	}
}

func TestRecoveredConfigDirectoryCausesOneReconciliation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "late-config")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	events := make(chan Event, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchConfigPaths(ctx, []string{dir}, ConfigEvent, func(event Event) {
			events <- event
		}, func() { close(ready) }, 10*time.Millisecond)
	}()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("fixture watcher did not initialize")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.cfg"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event != (Event{Kind: "configuration"}) {
			t.Fatalf("reattachment event: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("reattached configuration directory did not request reconciliation")
	}
	select {
	case event := <-events:
		t.Fatalf("unchanged attachment repeated: %+v", event)
	case <-time.After(275 * time.Millisecond):
	}
	cancel()
	<-done
}

func TestSilentReattachedStreamRequestsFreshSourceCensus(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan Event, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchCommandWithTiming(ctx, func(event Event) { events <- event },
			"docker", DockerEvent, 20*time.Millisecond, 20*time.Millisecond,
			"/bin/sh", []string{"PATH=/usr/bin:/bin"}, "-c", "sleep 0.10")
	}()
	for range 2 {
		select {
		case event := <-events:
			if event != (Event{Kind: "docker"}) {
				t.Fatalf("quiet subscription reconciliation: %+v", event)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("silent valid connection did not reconcile after reconnect")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fixture command did not stop")
	}
}
