package main

import (
	"context"
	"os"
	"path/filepath"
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
