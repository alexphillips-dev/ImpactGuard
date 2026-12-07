package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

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
	demo := func(source string) model.Graph {
		g := model.Graph{SchemaVersion: "1.0", CollectedAt: time.Now().UTC().Format(time.RFC3339), Origin: source,
			Coverage: []model.Coverage{{Source: source, Status: "complete"}}}
		g.Normalize()
		return g
	}
	providers := inventory.Providers{
		Docker:  func(context.Context) (model.Graph, error) { return demo("docker"), nil },
		Libvirt: func(context.Context) (model.Graph, error) { return demo("libvirt"), nil },
		Storage: func(context.Context, []model.Node) (model.Graph, error) { return demo("unraid-storage"), nil },
	}
	if status, body := refreshInventory(dir, providers); status != 200 || body != `{"status":"ok"}` {
		t.Fatalf("inventory was not saved: %d %s", status, body)
	}
	if status, _ := refreshInventory(dir, providers); status != 429 {
		t.Fatalf("immediate duplicate refresh returned %d", status)
	}
}
