package history

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func capture(when string) model.Graph {
	return model.Graph{
		SchemaVersion: "1.0", Origin: "test-collector", CollectedAt: when,
		Nodes: []model.Node{
			{ID: "workload", Kind: "container", Name: "Workload", Attributes: map[string]string{"image": "test:1", "state": "running"}},
			{ID: "network", Kind: "network", Name: "Internal", Attributes: map[string]string{"namespace": "docker"}},
		},
		Edges: []model.Edge{{
			From: "workload", To: "network", Relation: "attached_to", Confidence: "observed",
			Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Active Docker endpoint on Internal", ObservedAt: when}},
		}},
		Coverage: []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: when}},
	}
}

func requireSave(t *testing.T, store *Store, g model.Graph) Entry {
	t.Helper()
	saved, err := store.Save(g)
	if err != nil {
		t.Fatalf("save snapshot: %v", err)
	}
	return saved
}

func TestStoreRestartAndIntegrity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	s := NewStore(dir)
	if listing, err := s.List(); err != nil || listing.Snapshots == nil || len(listing.Snapshots) != 0 {
		t.Fatalf("list missing history: %+v, %v", listing, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reading history created a directory: %v", err)
	}
	g := capture("2026-12-07T11:00:00Z")
	entry := requireSave(t, s, g)
	g.Nodes[0], g.Nodes[1] = g.Nodes[1], g.Nodes[0]
	if identical := requireSave(t, s, g); identical != entry {
		t.Fatalf("equivalent snapshot changed identity: %+v, %+v", entry, identical)
	}
	if _, err := s.Load("../outside.json"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("unconfined ID returned %v", err)
	}
	newer := requireSave(t, s, capture("2026-12-07T11:00:00.123Z"))
	path := filepath.Join(dir, snapshotName(entry.ID))
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	s = NewStore(dir)
	listing, err := s.List()
	if err != nil || listing.Unavailable != 1 || len(listing.Snapshots) != 1 || listing.Snapshots[0].ID != newer.ID {
		t.Fatalf("corrupt record hid valid history: %+v, %v", listing, err)
	}
	if _, err := s.Load(entry.ID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt history record returned %v", err)
	}
	if repaired := requireSave(t, s, g); repaired != entry {
		t.Fatalf("repair changed capture identity: %+v", repaired)
	}
	listing, err = s.List()
	if err != nil || listing.Unavailable != 0 || len(listing.Snapshots) != 2 || listing.Snapshots[0].ID != newer.ID {
		t.Fatalf("restarted history has wrong ordering or records: %+v, %v", listing, err)
	}
	loaded, err := s.Load(entry.ID)
	if err != nil || loaded.CollectedAt != entry.CollectedAt || loaded.Nodes[0].ID != "network" {
		t.Fatalf("stored graph did not load: %+v, %v", loaded, err)
	}
}

func TestRetentionKeepsUnrelatedFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	s := NewStore(dir)
	s.maxCount = 2
	older := requireSave(t, s, capture("2026-12-07T10:00:00Z"))
	for _, name := range []string{"snapshot-unknown.json", "support.json", ".snapshot-1234"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("local"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	second := requireSave(t, s, capture("2026-12-07T11:00:00Z"))
	third := requireSave(t, s, capture("2026-12-07T12:00:00Z"))
	if _, err := s.Load(older.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old snapshot was not pruned: %v", err)
	}
	for _, name := range []string{"snapshot-unknown.json", "support.json", ".snapshot-1234"} {
		if content, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(content) != "local" {
			t.Fatalf("pruning modified unrelated file %q: %q, %v", name, content, err)
		}
	}
	listing, err := s.List()
	if err != nil || len(listing.Snapshots) != 2 || listing.Snapshots[0] != third || listing.Snapshots[1] != second {
		t.Fatalf("retained history mismatch: %+v, %v", listing, err)
	}
}

func TestPrivateHistoryEnrollmentAndPruning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	store := NewPrivateStore(dir)
	store.maxCount = 1
	g := capture("2026-12-07T10:00:00Z")
	if _, err := store.Save(g); !errors.Is(err, ErrUnmarked) {
		t.Fatalf("uninitialized save returned %v", err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("uninitialized save created a directory: %v", err)
	}
	legacy := requireSave(t, NewStore(dir), g)
	unrelated := filepath.Join(dir, ".snapshot-old-settings")
	if err := os.WriteFile(unrelated, []byte("settings"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Init(); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("adopting mixed directory returned %v", err)
	}
	if err := os.Remove(unrelated); err != nil {
		t.Fatal(err)
	}
	if err := store.Init(); err != nil {
		t.Fatal(err)
	}
	if err := store.Init(); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, snapshotName(legacy.ID))
	if err := os.WriteFile(foreign, []byte("unmanaged content"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(g); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("overwriting unrelated contents returned %v", err)
	}
	requireSave(t, store, capture("2026-12-07T11:00:00Z"))
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "unmanaged content" {
		t.Fatalf("retention changed unmanaged contents: %q, %v", data, err)
	}
}

func TestByteRetentionAndOversizedWrite(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "history"))
	s.maxBytes = 1800
	g := capture("2026-12-07T10:00:00Z")
	g.Nodes[0].Attributes["config"] = strings.Repeat("x", 800)
	old := requireSave(t, s, g)
	g.CollectedAt = "2026-12-07T11:00:00Z"
	current := requireSave(t, s, g)
	g.Nodes[0].Attributes["config"] = strings.Repeat("x", 2000)
	if _, err := s.Save(g); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized write did not hit the configured byte cap: %v", err)
	}
	if _, err := s.Load(old.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("byte cap failed to prune the earlier capture: %v", err)
	}
	listing, err := s.List()
	if err != nil || len(listing.Snapshots) != 1 || listing.Snapshots[0] != current {
		t.Fatalf("oversized save damaged the last valid record: %+v, %v", listing, err)
	}
}

func TestLinuxHistoryStorageBoundaries(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native history storage requires Linux ownership and file locks")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "history")
	s := NewStore(dir)
	g := capture("2026-12-07T10:00:00Z")
	saved := requireSave(t, s, g)
	for path, perm := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, snapshotName(saved.ID)): 0600} {
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm() != perm || !currentOwner(info) {
			t.Fatalf("history path is not private (%o): %v, %v", perm, info, err)
		}
	}
	foreign := filepath.Join(root, "owner-file.json")
	if err := os.WriteFile(foreign, []byte("owner evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, filepath.Join(dir, snapshotName(strings.Repeat("a", 64)))); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(foreign, filepath.Join(dir, snapshotName(strings.Repeat("b", 64)))); err != nil {
		t.Fatal(err)
	}
	listing, err := s.List()
	if err != nil || len(listing.Snapshots) != 1 || listing.Unavailable != 2 {
		t.Fatalf("unexpected link exposure: %+v, %v", listing, err)
	}
	s.maxCount = 1
	requireSave(t, s, capture("2026-12-07T11:00:00Z"))
	for _, id := range []string{strings.Repeat("a", 64), strings.Repeat("b", 64)} {
		if _, err := os.Lstat(filepath.Join(dir, snapshotName(id))); err != nil {
			t.Fatalf("pruning removed an untrusted record link: %v", err)
		}
		if _, err := s.Load(id); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("history followed a linked record: %v", err)
		}
	}
	if raw, err := os.ReadFile(foreign); err != nil || string(raw) != "owner evidence" {
		t.Fatalf("pruning changed an unmanaged file: %q, %v", raw, err)
	}
	if _, err := s.Load(saved.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pruning kept a superseded capture: %v", err)
	}
	if err := os.Symlink(dir, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(filepath.Join(root, "alias")).List(); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("history accepted a symlink directory: %v", err)
	}
	locked, err := s.open(false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer unlockDirectory(locked)
	if _, err := NewStore(dir).List(); !errors.Is(err, ErrBusy) {
		t.Fatalf("reader bypassed an exclusive history transaction: %v", err)
	}
}
