package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestRuntimeRejectsSymlinkAndPermissiveSnapshot(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "snapshot.json")
	if err := os.WriteFile(target, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if f, err := openRuntimeFile(dir, "snapshot.json", syscall.O_RDONLY, 10); err == nil {
		f.Close()
		t.Fatal("accepted a world-readable snapshot")
	}
	if err := os.Chmod(target, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	if f, err := openRuntimeFile(dir, "link.json", syscall.O_RDONLY, 10); err == nil {
		f.Close()
		t.Fatal("accepted a symlink")
	}
	if f, err := openRuntimeFile(dir, "snapshot.json", syscall.O_RDONLY, 1); err == nil {
		f.Close()
		t.Fatal("accepted an oversized snapshot")
	}
	ok, err := openRuntimeFile(dir, "snapshot.json", syscall.O_RDONLY, 10)
	if err != nil {
		t.Fatal(err)
	}
	ok.Close()
}

func TestRuntimeRefreshRateLimit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	providers := fixtureHostProviders()
	if status, body := refreshInventory(dir, providers); status != 200 || body != `{"status":"ok"}` {
		t.Fatalf("inventory was not saved: %d %s", status, body)
	}
	for _, name := range []string{"snapshot.json", "capture-generations.json"} {
		file, err := openRuntimeFile(dir, name, syscall.O_RDONLY, graph.MaxBytes)
		if err != nil {
			t.Fatalf("the committed %s failed the runtime owner, mode, or type check: %v", name, err)
		}
		file.Close()
	}
	if status, _ := refreshInventory(dir, providers); status != 429 {
		t.Fatalf("immediate duplicate refresh returned %d", status)
	}
}

func TestRuntimeRefreshRepairsOversizedPrivateSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "snapshot.json")
	snapshot, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := snapshot.Truncate(graph.MaxBytes + 1); err != nil {
		snapshot.Close()
		t.Fatal(err)
	}
	if err := snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	if status, body := refreshInventory(dir, fixtureHostProviders()); status != 200 {
		t.Fatalf("oversized snapshot was not recovered: %d %s", status, body)
	}
	if captured, err := graph.FromFile(path); err != nil || captured.Origin != "unraid-host" {
		t.Fatalf("normal snapshot did not replace the oversized file: %v", err)
	}
}

func TestRuntimeRefreshRejectsSymlinkSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "snapshot.json")); err != nil {
		t.Fatal(err)
	}
	if status, body := refreshInventory(dir, fixtureHostProviders()); status != 503 {
		t.Fatalf("unsafe snapshot was accepted: %d %s", status, body)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "unchanged" {
		t.Fatalf("symlink target changed: %v", err)
	}
}

func TestCaptureWorkerScopeFrame(t *testing.T) {
	scope := inventory.Scope{Storage: true, DockerIDs: []string{strings.Repeat("a", 64)}, LibvirtNames: []string{"fixture VM"}}
	request := nativeCaptureRequest{Scope: scope, Trigger: "watcher", Events: []string{"docker", "storage"}}
	wire, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readCaptureScope(strings.NewReader(string(wire)))
	if err != nil || !reflect.DeepEqual(got, request) {
		t.Fatalf("scope did not round-trip: %+v, %v", got, err)
	}
	for _, raw := range []string{`null`, `{"Path":"/tmp"}`, `{} {}`, `{"LibvirtNames":[""]}`,
		`{"trigger":"watcher","events":["private-host"]}`, `{"trigger":"webgui","events":["storage"]}`,
		`{"trigger":"watcher","events":["mover","mover"]}`, strings.Repeat(" ", captureScopeLimit+1)} {
		if _, err := readCaptureScope(strings.NewReader(raw)); err == nil {
			t.Fatal("accepted an invalid scope frame")
		}
	}
}

func writeProcessFixture(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(path, []byte("#!/bin/bash\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCaptureWorkerPreservesFixedResponse(t *testing.T) {
	for _, tc := range []struct {
		wire   string
		status int
		body   string
	}{
		{"200\n\n{\"status\":\"ok\",\"warning\":\"history fixture\"}\n", 200, `{"status":"ok","warning":"history fixture"}`},
		{"429\n\n{\"error\":\"fixture busy\"}\n", 429, `{"error":"fixture busy"}`},
		{"202\n\n{}\n", 503, captureUnavailable},
		{"200\n\ninvalid\n", 503, captureUnavailable},
	} {
		path := writeProcessFixture(t, "cat >/dev/null\nprintf '%b' "+fmt.Sprintf("%q", tc.wire))
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		status, body := runCaptureProcess(ctx, path, nativeCaptureRequest{Scope: fullCaptureScope()})
		cancel()
		if status != tc.status || body != tc.body {
			t.Errorf("capture response = %d %s, want %d %s", status, body, tc.status, tc.body)
		}
	}
}

func TestCaptureProcessCancellationReleasesWorkerLock(t *testing.T) {
	dir := t.TempDir()
	lockPath, ready := filepath.Join(dir, "capture.lock"), filepath.Join(dir, "worker-ready")
	script := fmt.Sprintf("exec 9>>%q\nflock -xn 9\ntouch %q\nsleep 30\n", lockPath, ready)
	path := writeProcessFixture(t, script)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan int, 1)
	go func() {
		status, _ := runCaptureProcess(ctx, path, nativeCaptureRequest{Scope: fullCaptureScope()})
		done <- status
	}()
	waitForCaptureProcess(t, func() bool {
		_, err := os.Stat(ready)
		return err == nil
	})
	lock, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("fixture did not hold the worker lock: %v", err)
	}
	cancel()
	select {
	case status := <-done:
		if status != 503 {
			t.Fatalf("cancelled worker returned %d", status)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor waited on a stalled capture")
	}
	waitForCaptureProcess(t, func() bool {
		return syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	})
}

func waitForCaptureProcess(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("capture process did not reach fixture state")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func fixtureHostProviders() inventory.Providers {
	demo := func(source string) model.Graph {
		g := model.Graph{SchemaVersion: "1.0", CollectedAt: time.Now().UTC().Format(time.RFC3339), Origin: source,
			Coverage: []model.Coverage{{Source: source, Status: "complete"}}}
		g.Normalize()
		return g
	}
	return inventory.Providers{
		Docker:  func(context.Context) (model.Graph, error) { return demo("docker"), nil },
		Libvirt: func(context.Context) (model.Graph, error) { return demo("libvirt"), nil },
		Storage: func(context.Context, []model.Node) (model.Graph, error) { return demo("unraid-storage"), nil },
	}
}
