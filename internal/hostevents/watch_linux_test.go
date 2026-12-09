//go:build linux

package hostevents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestMountGenerationTracksOnlyHostStorageMounts(t *testing.T) {
	const root = "20 1 0:1 / / rw - rootfs rootfs rw\n"
	const storage = "21 20 0:2 / /mnt/pool rw - btrfs /dev/sda1 rw\n"
	const outside = "22 20 0:3 / /var/local/other rw - tmpfs tmpfs rw\n"
	original, ok := mountGeneration([]byte(root + storage))
	benign, stable := mountGeneration([]byte(root + outside + storage))
	if !ok || !stable || original != benign {
		t.Fatal("benign mounts changed the host storage generation")
	}
	changed, ok := mountGeneration([]byte(root + "28" + storage[2:]))
	if !ok || changed == original {
		t.Fatal("a replacement storage mount did not change the host generation")
	}
	for _, invalid := range []string{"", storage, root + root, root + "not a mount\n"} {
		if _, ok := mountGeneration([]byte(invalid)); ok {
			t.Fatal("invalid host generation was accepted")
		}
	}
}

func TestMountGenerationTracksDockerDataRootWithoutContainerMountChurn(t *testing.T) {
	const roots = "20 1 0:1 / / rw - rootfs rootfs rw\n" +
		"21 20 8:1 / /mnt/cache_a rw - xfs /dev/sda1 rw\n" +
		"22 20 8:2 / /mnt/cache_b rw - xfs /dev/sdb2 rw\n"
	const dataRoot = "23 20 8:1 /system/docker /var/lib/docker rw - xfs /dev/sda1 rw\n"
	const changedRoot = "24 20 8:2 /system/docker /var/lib/docker rw - xfs /dev/sdb2 rw\n"
	baseline, ok := mountGeneration([]byte(roots + dataRoot))
	if !ok {
		t.Fatal("fixture mount records were rejected")
	}
	for _, tc := range []struct {
		name, mounts string
		changed      bool
	}{
		{"data root changed pools", roots + changedRoot, true},
		{"data root unmounted", roots, true},
		{"ancestor covers the data root", roots + dataRoot + "25 20 0:9 / /var/lib rw - tmpfs tmpfs rw\n", true},
		{"container layer mounted", roots + dataRoot + "25 23 0:9 / /var/lib/docker/overlay2/fixture/merged rw - overlay overlay rw\n", false},
		{"unrelated sibling mounted", roots + dataRoot + "25 20 0:9 / /var/lib/docker-backup rw - tmpfs tmpfs rw\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current, ok := mountGeneration([]byte(tc.mounts))
			if !ok || (current != baseline) != tc.changed {
				t.Fatalf("valid mount generation = %t, changed = %t, want changed = %t", ok, current != baseline, tc.changed)
			}
		})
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

func TestConfigReattachmentDoesNotWaitForAnIdleQueue(t *testing.T) {
	root := t.TempDir()
	busy := filepath.Join(root, "busy")
	restored := filepath.Join(root, "restored")
	if err := os.Mkdir(busy, 0700); err != nil {
		t.Fatal(err)
	}
	noise := filepath.Join(busy, "noise")
	if err := os.WriteFile(noise, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready, traffic, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	events := make(chan Event, 4)
	failures := make(chan error, 1)
	go func() {
		defer close(done)
		mode := os.FileMode(0640)
		started := false
		watchConfigPaths(ctx, []string{busy, restored}, func(dir, name string) (Event, bool) {
			if dir == busy && name == "noise" {
				if !started {
					close(traffic)
					started = true
				}
				// Queue the next unrelated event before this one finishes.
				mode ^= 0040
				if err := os.Chmod(noise, mode); err != nil {
					select {
					case failures <- err:
					case <-ctx.Done():
					}
				}
			}
			return Event{Kind: "storage"}, dir == restored && name == "fixture.cfg"
		}, func(event Event) {
			select {
			case events <- event:
			case <-ctx.Done():
			}
		}, func() { close(ready) }, 20*time.Millisecond)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("fixture watcher did not initialize")
	}
	if err := os.Chmod(noise, 0640); err != nil {
		t.Fatal(err)
	}
	select {
	case <-traffic:
	case <-time.After(time.Second):
		t.Fatal("unrelated inotify stream did not start")
	}
	if err := os.Mkdir(restored, 0700); err != nil {
		t.Fatal(err)
	}
	waitForKind := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got.Kind != want {
				t.Fatalf("event = %q, want %q", got.Kind, want)
			}
		case err := <-failures:
			t.Fatal(err)
		case <-time.After(time.Second):
			t.Fatalf("no %s event while unrelated inotify traffic continued", want)
		}
	}
	waitForKind("configuration")
	if err := os.WriteFile(filepath.Join(restored, "fixture.cfg"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	waitForKind("storage")
}

func TestReplacementConfigTreeDropsOldNestedWatches(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "config")
	shares := filepath.Join(parent, "shares")
	if err := os.MkdirAll(shares, 0700); err != nil {
		t.Fatal(err)
	}
	kernelWatchCount := func() int {
		files, err := filepath.Glob("/proc/self/fdinfo/*")
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		for _, file := range files {
			if data, err := os.ReadFile(file); err == nil {
				total += strings.Count(string(data), "inotify wd:")
			}
		}
		return total
	}
	baseline := kernelWatchCount()
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan struct{}), make(chan struct{})
	events := make(chan string, 16)
	go func() {
		defer close(done)
		watchConfigPaths(ctx, []string{parent, shares}, func(dir, name string) (Event, bool) {
			if dir == shares && (name == "new.cfg" || name == "retired.cfg") {
				select {
				case events <- name:
				case <-ctx.Done():
				}
			}
			return Event{}, false
		}, func(Event) {}, func() { close(ready) }, 20*time.Millisecond)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("fixture watcher did not start")
	}
	if count := kernelWatchCount(); count != baseline+2 {
		t.Fatalf("initial watchers: %d, want %d", count, baseline+2)
	}
	retired := filepath.Join(root, "retired")
	if err := os.Rename(parent, retired); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(shares, 0700); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	attached := false
	for !attached && time.Now().Before(deadline) {
		if err := os.WriteFile(filepath.Join(shares, "new.cfg"), []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
		select {
		case <-events:
			attached = true
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !attached {
		t.Fatal("replacement child never received a watch")
	}
	if count := kernelWatchCount(); count != baseline+2 {
		t.Fatalf("watches on the retired tree remain: %d, want %d", count, baseline+2)
	}
	if err := os.WriteFile(filepath.Join(retired, "shares", "retired.cfg"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	quiet := time.After(325 * time.Millisecond)
	for {
		select {
		case name := <-events:
			if name == "retired.cfg" {
				t.Fatal("retired nested directory still triggers events")
			}
		case <-quiet:
			return
		}
	}
}

func TestSilentReattachedStreamRequestsFreshSourceCensus(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan Event, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchCommandWithTiming(ctx, func(event Event) { events <- event },
			"docker", "docker-events", DockerEvent, 20*time.Millisecond, 20*time.Millisecond,
			func(ctx context.Context, _ string) *exec.Cmd {
				cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 0.10")
				cmd.Env = []string{"PATH=/usr/bin:/bin"}
				return cmd
			})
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

func TestLibvirtDeviceStreamReconnectsAndSelectsAffectedVM(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan Event, 8)
	done := make(chan struct{})
	const source = "libvirt-device-added-events"
	go func() {
		defer close(done)
		attempts := 0
		watchCommandWithTiming(ctx, func(event Event) { events <- event }, "libvirt", source, LibvirtEvent,
			80*time.Millisecond, 20*time.Millisecond, func(ctx context.Context, got string) *exec.Cmd {
				script := "exit 1"
				if attempts > 0 && got == source {
					script = `printf "%s\n" "event 'device-added' for domain 'test domain': virtio-disk0"`
				}
				attempts++
				return exec.CommandContext(ctx, "/bin/sh", "-c", script)
			})
	}()
	select {
	case event := <-events:
		if event != (Event{Kind: "libvirt", Target: "test domain"}) {
			t.Fatalf("device stream requested an unscoped refresh: %+v", event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("device stream did not resume after the daemon command failed")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("device stream did not stop")
	}
}
