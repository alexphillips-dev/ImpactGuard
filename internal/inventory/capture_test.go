package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCaptureRetainsLastCompleteSourceOnFailure(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	now := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	var failure atomic.Bool
	providers := Providers{
		Docker: func(context.Context) (model.Graph, error) {
			if failure.Load() {
				return model.Graph{}, errors.New("private error")
			}
			g := testSource("docker", now)
			g.Nodes = []model.Node{{ID: "path", Name: "/mnt/cache/appdata", Kind: "storage_path"}}
			return g, nil
		},
		Libvirt: func(context.Context) (model.Graph, error) {
			g := testSource("libvirt", now)
			if failure.Load() {
				g.Nodes = []model.Node{{ID: "vm", Name: "VM", Kind: "vm"}}
			}
			return g, nil
		},
		Storage: func(_ context.Context, paths []model.Node) (model.Graph, error) {
			g := testSource("unraid-storage", now)
			if len(paths) != 1 || paths[0].ID != "path" {
				return g, errors.New("storage did not receive the retained paths")
			}
			g.Nodes = []model.Node{{ID: "path", Name: "/mnt/cache/appdata", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "verified"}}}
			return g, nil
		},
	}
	open := fixtureOpener(dir)
	first, err := Capture(ctx, dir, providers, now, open)
	if err != nil || len(first.Nodes) != 1 || first.Nodes[0].Attributes["storage_resolution"] != "verified" {
		t.Fatalf("initial snapshot: %+v, %v", first, err)
	}
	failure.Store(true)
	second, err := Capture(ctx, dir, providers, now.Add(time.Minute), open)
	if err != nil || len(second.Nodes) != 2 {
		t.Fatalf("partial snapshot: %+v, %v", second, err)
	}
	docker := second.Coverage[0]
	if docker.Source != "docker" || !docker.Stale || docker.Status != "partial" || docker.ObservedAt != now.Format(time.RFC3339) {
		t.Fatalf("previous evidence timestamp did not survive: %+v", docker)
	}
	committed, err := loadGeneration(open)
	if err != nil {
		t.Fatal(err)
	}
	cache, err := graph.Decode(bytes.NewReader(committed.Sources["docker"]))
	if err != nil || cache.Coverage[0].Status != "complete" || cache.Coverage[0].Stale {
		t.Fatalf("last complete cache was overwritten: %+v, %v", cache, err)
	}
}

func TestStagedCoverageRetainsLatestReasonWithOldObservation(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	previous := testSource("libvirt", now)
	previous.Coverage[0].ObservedAt = previous.CollectedAt
	previous.Coverage[0].Reason = "vm_no_domains"
	previous.Normalize()
	encoded, err := encodeGraph(previous)
	if err != nil {
		t.Fatal(err)
	}
	gen := sourceGeneration{Sources: map[string]json.RawMessage{"libvirt": encoded}}
	current := testSource("libvirt", now.Add(time.Minute))
	current.Coverage[0].Status = "unavailable"
	current.Coverage[0].Reason = "vm_manager_disabled"
	current.Coverage = append(current.Coverage, model.Coverage{Source: "libvirt-dependencies", Status: "unavailable"})
	capture := stage(gen, sourceResult{id: "libvirt", graph: current}, "libvirt", current.CollectedAt)
	if capture.cache || len(capture.graph.Coverage) != 2 {
		t.Fatalf("latest coverage was lost: %+v", capture)
	}
	if row := capture.graph.Coverage[0]; row.ObservedAt != previous.CollectedAt || row.Status != "partial" || !row.Stale || row.Reason != "vm_manager_disabled" {
		t.Fatalf("latest cause and retained timestamp disagree: %+v", row)
	}
	if row := capture.graph.Coverage[1]; row.Source != "libvirt-dependencies" || row.Status != "unavailable" || row.Stale {
		t.Fatalf("newly reported coverage limit was changed: %+v", row)
	}
	current.Coverage[0].Reason = ""
	capture = stage(gen, sourceResult{id: "libvirt", graph: current}, "libvirt", current.CollectedAt)
	if reason := capture.graph.Coverage[0].Reason; reason != "" {
		t.Fatalf("retained a prior reason for an unclassified latest attempt: %q", reason)
	}
}

func TestSupplementalDiscoveryUsesCurrentConfigWithoutReplacingRetainedDockerIdentity(t *testing.T) {
	dir := t.TempDir()
	open := fixtureOpener(dir)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	partial := false
	const path = "/mnt/user/appdata/example"
	providers := Providers{
		Docker: func(context.Context) (model.Graph, error) {
			g := testSource("docker", now)
			name := "example"
			if partial {
				g.Coverage[0].Status = "partial"
				name = "renamed"
			}
			g.Nodes = []model.Node{{ID: "container", Name: name, Kind: "container"}}
			return g, nil
		},
		Libvirt: func(context.Context) (model.Graph, error) { return testSource("libvirt", now), nil },
		DockerTemplates: func(_ context.Context, fresh model.Graph) (model.Graph, error) {
			if partial && (len(fresh.Nodes) != 1 || fresh.Nodes[0].Name != "renamed") {
				t.Fatal("template reconciliation did not receive the fresh observation")
			}
			g := testSource("docker-templates", now)
			g.Nodes = []model.Node{{ID: "template-path", Name: path, Kind: "storage_path"}}
			return g, nil
		},
		DockerEngine: func(_ context.Context, fresh model.Graph) (model.Graph, error) {
			if partial && len(fresh.Nodes) != 0 {
				t.Fatal("engine could reintroduce an integrated stale identity")
			}
			g := testSource("docker-engine", now)
			g.Nodes = fresh.Nodes
			return g, nil
		},
		OperatorDependencies: func(_ context.Context, fresh model.Graph) (model.Graph, error) {
			g := testSource("operator-dependencies", now)
			if partial {
				g.Coverage = nil
			} else {
				g.Nodes = []model.Node{{ID: "operator-result", Name: "example", Kind: "service"}}
			}
			return g, nil
		},
		Storage: func(_ context.Context, paths []model.Node) (model.Graph, error) {
			if len(paths) != 1 || paths[0].Name != path {
				t.Fatalf("storage did not receive template path: %+v", paths)
			}
			return testSource("unraid-storage", now), nil
		},
	}
	if g, err := Capture(context.Background(), dir, providers, now, open); err != nil || len(g.Nodes) != 3 {
		t.Fatalf("initial capture: %+v, %v", g, err)
	}
	partial = true
	g, err := Capture(context.Background(), dir, providers, now.Add(time.Minute), open)
	if err != nil || len(g.Nodes) != 2 || g.Nodes[0].Name != "example" || !g.Coverage[0].Stale {
		t.Fatalf("mixed generation after partial Docker capture: %+v, %v", g, err)
	}
}

func TestShareFailureRetainsFreshDiskAndPathEvidence(t *testing.T) {
	dir := t.TempDir()
	open := fixtureOpener(dir)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	at := now
	direct := "removed"
	shares, disksAvailable := "complete", true
	providers := Providers{
		Docker: func(context.Context) (model.Graph, error) {
			g := testSource("docker", at)
			g.Nodes = []model.Node{
				{ID: direct, Kind: "storage_path", Name: "/mnt/cache/" + direct},
				{ID: "virtual", Kind: "storage_path", Name: "/mnt/user/fixture/test"},
			}
			return g, nil
		},
		Libvirt: func(context.Context) (model.Graph, error) {
			return testSource("libvirt", at), nil
		},
		Storage: func(_ context.Context, paths []model.Node) (model.Graph, error) {
			if !disksAvailable {
				return model.Graph{}, errors.New("storage unavailable")
			}
			g := testSource("unraid-storage", at)
			g.Coverage = append(g.Coverage,
				model.Coverage{Source: "unraid-shares", Status: shares},
				model.Coverage{Source: "storage-path-resolution", Status: "complete"},
			)
			share := model.Node{ID: "share", Kind: "share", Name: "fixture", Attributes: map[string]string{"inventory": "listed", "exclusive": "yes"}}
			if shares != "complete" {
				share.Attributes = map[string]string{"inventory": "reference_only"}
			}
			g.Nodes = []model.Node{{ID: "pool", Kind: "pool", Name: "cache"}, share}
			for _, p := range paths {
				p.Attributes = map[string]string{"storage_resolution": "verified"}
				if p.ID == "virtual" {
					g.Edges = append(g.Edges, storageEdge(p.ID, "share", "within_share"))
					if shares != "complete" {
						p.Attributes["storage_resolution"] = "virtual_share"
					}
				}
				if p.Attributes["storage_resolution"] == "verified" {
					g.Edges = append(g.Edges, storageEdge(p.ID, "pool", "hosted_on"))
				}
				g.Nodes = append(g.Nodes, p)
			}
			return g, nil
		},
	}
	if _, err := Capture(context.Background(), dir, providers, at, open); err != nil {
		t.Fatal(err)
	}
	direct, shares, at = "new", "unavailable", now.Add(time.Minute)
	partial, err := Capture(context.Background(), dir, providers, at, open)
	if err != nil {
		t.Fatal(err)
	}
	nodes := make(map[string]model.Node)
	for _, n := range partial.Nodes {
		nodes[n.ID] = n
	}
	if _, found := nodes["removed"]; found || nodes["new"].Attributes["storage_resolution"] != "verified" ||
		nodes["virtual"].Attributes["storage_resolution"] != "virtual_share" || nodes["share"].Attributes["exclusive"] != "yes" {
		t.Fatalf("expected current path observations and last-known share metadata: %+v", partial.Nodes)
	}
	if len(partial.Edges) != 2 || partial.Edges[0].From != "new" || partial.Edges[0].Relation != "hosted_on" || partial.Edges[1].Relation != "within_share" {
		t.Fatalf("mixed refresh retained obsolete physical backing: %+v", partial.Edges)
	}
	for _, row := range partial.Coverage {
		switch row.Source {
		case "unraid-shares":
			if !row.Stale || row.ObservedAt != now.Format(time.RFC3339) {
				t.Fatalf("retained shares must be marked stale: %+v", row)
			}
		case "unraid-storage", "storage-path-resolution":
			if row.Stale || row.Status != "complete" || row.ObservedAt != at.Format(time.RFC3339) {
				t.Fatalf("share failure changed fresh coverage: %+v", row)
			}
		}
	}

	disksAvailable, at = false, now.Add(2*time.Minute)
	failed, err := Capture(context.Background(), dir, providers, at, open)
	if err != nil || len(failed.Edges) != 2 || failed.Edges[0].From != "new" {
		t.Fatalf("disk fallback did not retain the most recent proof: %+v, %v", failed, err)
	}
	direct, at = "latest", now.Add(3*time.Minute)
	failed, err = Capture(context.Background(), dir, providers, at, open)
	if err != nil || len(failed.Edges) != 1 || failed.Edges[0].From != "virtual" {
		t.Fatalf("failed storage refresh retained a removed workload path: %+v, %v", failed, err)
	}
	for _, n := range failed.Nodes {
		if n.ID == "new" || n.ID == "latest" && n.Attributes["storage_resolution"] != "" {
			t.Fatalf("unexpected storage evidence for a removed or new path: %+v", n)
		}
	}
	disksAvailable, shares, at = true, "complete", now.Add(4*time.Minute)
	recovered, err := Capture(context.Background(), dir, providers, at, open)
	if err != nil || len(recovered.Edges) != 3 || recovered.Edges[0].From != "latest" {
		t.Fatalf("complete refresh did not restore current path results: %+v, %v", recovered, err)
	}
	for _, row := range recovered.Coverage {
		if row.Stale || row.Status != "complete" || row.ObservedAt != at.Format(time.RFC3339) {
			t.Fatalf("recovered source still shows old coverage: %+v", row)
		}
	}
}

func storageEdge(from, to, relation string) model.Edge {
	return model.Edge{From: from, To: to, Relation: relation, Confidence: "observed",
		Evidence: []model.Evidence{{Source: "test", Detail: "path observation"}}}
}

func TestCapturePrevalidatesCombinedSizeBeforeChangingState(t *testing.T) {
	dir := t.TempDir()
	open := fixtureOpener(dir)
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	value := "original"
	workload := func(source string) func(context.Context) (model.Graph, error) {
		return func(context.Context) (model.Graph, error) {
			g := testSource(source, at)
			g.Nodes = []model.Node{{ID: source, Kind: source, Name: source, Attributes: map[string]string{"data": value}}}
			return g, nil
		}
	}
	providers := Providers{
		Docker: workload("docker"), Libvirt: workload("libvirt"),
		Storage: func(context.Context, []model.Node) (model.Graph, error) { return testSource("unraid-storage", at), nil },
	}
	if _, err := Capture(context.Background(), dir, providers, at, open); err != nil {
		t.Fatal(err)
	}
	prior, err := loadGeneration(open)
	if err != nil {
		t.Fatal(err)
	}
	originalJournal, err := os.ReadFile(filepath.Join(dir, generationsFile))
	if err != nil {
		t.Fatal(err)
	}
	at, value = at.Add(time.Minute), strings.Repeat("x", 6<<20)
	if _, err := Capture(context.Background(), dir, providers, at, open); err == nil || err.Error() != "unable to publish inventory snapshot" {
		t.Fatalf("oversized combined snapshot was not rejected: %v", err)
	}
	current, err := loadGeneration(open)
	if err != nil || current.Snapshot != prior.Snapshot || !bytes.Equal(current.Sources["docker"], prior.Sources["docker"]) {
		t.Fatalf("oversized capture changed visible generation or selected source cache: %v", err)
	}
	currentJournal, err := os.ReadFile(filepath.Join(dir, generationsFile))
	if err != nil || !bytes.Equal(currentJournal, originalJournal) {
		t.Fatalf("prevalidation wrote a pending journal: %v", err)
	}
}

func TestGenerationCommitFailurePreservesLegacyAndAllowsRetry(t *testing.T) {
	for _, hasSnapshot := range []bool{false, true} {
		name := "legacy source without snapshot"
		if hasSnapshot {
			name = "legacy source with snapshot"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			open := fixtureOpener(dir)
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			write := func(name string, raw []byte) error { return WriteAtomic(dir, name, raw) }
			legacy := testSource("docker", now)
			legacy.Normalize()
			raw, err := encodeGraph(legacy)
			if err != nil {
				t.Fatal(err)
			}
			if err := write("docker.json", raw); err != nil {
				t.Fatal(err)
			}
			if hasSnapshot {
				if err := write(snapshotFile, raw); err != nil {
					t.Fatal(err)
				}
			}
			previous, err := loadGeneration(open)
			if err != nil || !bytes.Equal(previous.Sources["docker"], raw) {
				t.Fatalf("unable to import legacy sources: %v", err)
			}
			next := testSource("docker", now.Add(time.Minute))
			next.Normalize()
			sources := []stagedSource{{"docker", next, true}}
			if err := publishGeneration(next, previous, sources, func(name string, raw []byte) error {
				if name == snapshotFile {
					return errors.New("fixture snapshot commit failure")
				}
				return write(name, raw)
			}); err == nil || err.Error() != "unable to publish inventory snapshot" {
				t.Fatalf("expected snapshot write failure: %v", err)
			}
			current, err := loadGeneration(open)
			if err != nil || current.Snapshot != previous.Snapshot || !bytes.Equal(current.Sources["docker"], raw) {
				t.Fatalf("failed commit advanced legacy sources: %v", err)
			}
			if err := publishGeneration(next, current, sources, write); err != nil {
				t.Fatal(err)
			}
			current, err = loadGeneration(open)
			if err != nil || current.Snapshot == previous.Snapshot || bytes.Equal(current.Sources["docker"], raw) {
				t.Fatalf("retry did not commit the new source generation: %v", err)
			}
			committed, err := graph.Decode(bytes.NewReader(current.Sources["docker"]))
			if err != nil || committed.CollectedAt != next.CollectedAt {
				t.Fatalf("retry selected the wrong source snapshot: %+v, %v", committed, err)
			}
		})
	}
}

func TestLegacyImportRejectsSourceFromFailedPublish(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	visible := testSource("unraid-host", now)
	visible.Coverage = []model.Coverage{
		{Source: "docker", Status: "complete", ObservedAt: visible.CollectedAt},
		{Source: "libvirt", Status: "complete", ObservedAt: visible.CollectedAt},
	}
	for name, g := range map[string]model.Graph{
		snapshotFile:   visible,
		"docker.json":  testSource("docker", now.Add(time.Minute)),
		"libvirt.json": testSource("libvirt", now),
	} {
		g.Normalize()
		raw, err := encodeGraph(g)
		if err != nil {
			t.Fatal(err)
		}
		if err := WriteAtomic(dir, name, raw); err != nil {
			t.Fatal(err)
		}
	}
	state, err := loadGeneration(fixtureOpener(dir))
	if err != nil || len(state.Sources["docker"]) != 0 || len(state.Sources["libvirt"]) == 0 {
		t.Fatalf("legacy migration must retain only the matching source observations: %v", err)
	}
}

func TestLegacyImportAfterRollbackWithAnOlderJournal(t *testing.T) {
	dir := t.TempDir()
	open := fixtureOpener(dir)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	write := func(name string, raw []byte) error { return WriteAtomic(dir, name, raw) }
	base, err := loadGeneration(open)
	if err != nil {
		t.Fatal(err)
	}
	previous := testSource("unraid-host", now)
	previous.Normalize()
	if err := publishGeneration(previous, base, nil, write); err != nil {
		t.Fatal(err)
	}

	at := now.Add(time.Minute)
	visible := testSource("unraid-host", at)
	visible.Coverage = []model.Coverage{
		{Source: "docker", Status: "complete", ObservedAt: visible.CollectedAt},
		{Source: "libvirt", Status: "complete", ObservedAt: visible.CollectedAt},
	}
	for name, g := range map[string]model.Graph{
		snapshotFile:   visible,
		"docker.json":  testSource("docker", at),
		"libvirt.json": testSource("libvirt", at.Add(time.Minute)),
		"storage.json": testSource("unraid-storage", at),
	} {
		g.Normalize()
		raw, err := encodeGraph(g)
		if err != nil {
			t.Fatal(err)
		}
		if err := write(name, raw); err != nil {
			t.Fatal(err)
		}
	}
	rolledBack, err := loadGeneration(open)
	if err != nil || len(rolledBack.Sources["docker"]) == 0 || len(rolledBack.Sources) != 1 {
		t.Fatalf("rollback must import exactly the matching legacy source: %v", err)
	}
}

func fixtureOpener(dir string) stateFileOpener {
	return func(name string, _ int64) (*os.File, error) {
		return os.Open(filepath.Join(dir, name))
	}
}

func testSource(name string, now time.Time) model.Graph {
	return model.Graph{SchemaVersion: "1.0", Origin: name, CollectedAt: now.Format(time.RFC3339),
		Coverage: []model.Coverage{{Source: name, Status: "complete"}}}
}
