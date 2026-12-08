package history

import (
	"reflect"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func requireDiff(t *testing.T, before, after model.Graph) Report {
	t.Helper()
	report, err := Diff(before, after)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestDiffIgnoresCaptureTimesAndRuntimeChanges(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	after.Nodes[0].Attributes["state"] = "exited"
	after.Nodes[0].Attributes["ports_live"] = "{}"
	after.Edges[0].Relation = "configured_for"
	after.Edges[0].Evidence[0].Detail = "Stored Docker network assignment: Internal"
	for _, g := range []*model.Graph{&before, &after} {
		g.Nodes = append(g.Nodes, model.Node{ID: "vm", Name: "Test VM", Kind: "vm"})
		g.Edges = append(g.Edges, model.Edge{
			From: "vm", To: "network", Confidence: "observed", Relation: "attached_to",
			Evidence: []model.Evidence{{Source: "libvirt domain XML", Detail: "Network interface in the current definition.", ObservedAt: g.CollectedAt}},
		})
	}
	after.Edges[1].Evidence[0].Detail = "Network interface in the saved definition."
	after.Edges[1].Evidence = append(after.Edges[1].Evidence, model.Evidence{
		Source: "libvirt domain XML", Detail: after.Edges[1].Evidence[0].Detail, ObservedAt: before.CollectedAt,
	})
	after.Nodes[0], after.Nodes[2] = after.Nodes[2], after.Nodes[0]
	after.Edges[0], after.Edges[1] = after.Edges[1], after.Edges[0]
	report := requireDiff(t, before, after)
	if report.BaseSnapshotID == report.SnapshotID || len(report.Resources) != 0 || len(report.Dependencies) != 0 || len(report.Warnings) != 0 {
		t.Fatalf("runtime or ordering changes produced a semantic finding: %+v", report)
	}
	if before.Nodes[0].Attributes["state"] != "running" || after.Nodes[2].Attributes["state"] != "exited" {
		t.Fatal("diff mutated its input graph")
	}
}

func TestDiffReportsObservedChangesDeterministically(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	after.Nodes[0].Attributes["image"] = "test:2"
	after.Nodes = append(after.Nodes, model.Node{ID: "mount", Name: "Test Appdata", Kind: "storage_path"})
	after.Edges = append(after.Edges, model.Edge{
		From: "workload", To: "mount", Relation: "mounts", Confidence: "observed",
		Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Bind mount to /config"}},
	})
	report := requireDiff(t, before, after)
	if len(report.Resources) != 2 || report.Resources[0].ID != "mount" || report.Resources[0].Change != "added" ||
		report.Resources[1].Change != "modified" || report.Resources[1].Before.Attributes["image"] != "test:1" ||
		report.Resources[1].After.Attributes["image"] != "test:2" || len(report.Dependencies) != 1 || report.Dependencies[0].Change != "added" {
		t.Fatalf("expected image update and added mount: %+v", report)
	}
	after.Nodes[0], after.Nodes[2] = after.Nodes[2], after.Nodes[0]
	after.Edges[0], after.Edges[1] = after.Edges[1], after.Edges[0]
	if reordered := requireDiff(t, before, after); !reflect.DeepEqual(reordered, report) {
		t.Fatalf("source order changed snapshot/diff: %+v", reordered)
	}
	before = after
	after = capture("2026-12-07T12:00:00Z")
	after.Nodes[0].Attributes["image"] = "test:2"
	removed := requireDiff(t, before, after)
	if len(removed.Resources) != 1 || removed.Resources[0].Change != "removed" ||
		len(removed.Dependencies) != 1 || removed.Dependencies[0].Change != "removed" || removed.Dependencies[0].Before.To != "mount" {
		t.Fatalf("matching complete coverage should allow explicit removals: %+v", removed)
	}
}

func TestDiffIgnoresAddedStorageDiagnosticReason(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	for _, g := range []*model.Graph{&before, &after} {
		path := model.Node{ID: "path", Kind: "storage_path", Name: "/mnt/pool/appdata", Attributes: map[string]string{"storage_resolution": "unresolved"}}
		share := model.Node{ID: "share", Kind: "share", Name: "Appdata", Attributes: map[string]string{"cachePool": "pool"}}
		if g == &after {
			path.Attributes[model.StorageUnresolvedReasonAttribute] = model.StorageMountNotFound
			path.Attributes[model.StorageShareBackingReasonAttribute] = model.StorageMultipleLocations
			share.Attributes["exclusive"] = "yes"
		}
		g.Nodes = append(g.Nodes, path, share)
	}
	if report := requireDiff(t, before, after); len(report.Resources) != 0 || len(report.Dependencies) != 0 {
		t.Fatalf("diagnostic reason changed the semantic diff: %+v", report)
	}
}

func TestDiffUsesCurrentDockerCoverageForSurvivingContainerEdges(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*model.Graph, *model.Graph)
		removed int
		warning bool
	}{
		{name: "unrelated partial sources", removed: 2},
		{name: "stale Docker evidence", mutate: func(_, after *model.Graph) { after.Coverage[0].Stale = true }, warning: true},
		{name: "partial Docker evidence", mutate: func(before, _ *model.Graph) { before.Coverage[0].Status = "partial" }, warning: true},
		{name: "missing Docker evidence", mutate: func(_, after *model.Graph) { after.Coverage = after.Coverage[1:] }, warning: true},
		{name: "missing workload", mutate: func(_, after *model.Graph) { after.Nodes = after.Nodes[1:] }, warning: true},
		{name: "non-Docker evidence", mutate: func(before, _ *model.Graph) {
			before.Edges[0].Evidence = append(before.Edges[0].Evidence, model.Evidence{Source: "another source", Detail: "Observed dependency"})
		}, removed: 1, warning: true},
		{name: "inferred relationship remains", mutate: func(before, after *model.Graph) {
			edge := before.Edges[0]
			edge.Confidence = "inferred"
			after.Edges = append(after.Edges, edge)
		}, removed: 1, warning: true},
		{name: "stored assignment remains", mutate: func(before, after *model.Graph) {
			edge := before.Edges[0]
			edge.Relation = "configured_for"
			after.Edges = append(after.Edges, edge)
		}, removed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := capture("2026-12-07T10:00:00Z")
			after := capture("2026-12-07T11:00:00Z")
			for _, g := range []*model.Graph{&before, &after} {
				g.Origin = "unraid-host"
				g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "unavailable"}, model.Coverage{Source: "storage-path-resolution", Status: "partial"})
				g.Nodes = append(g.Nodes, model.Node{ID: "mount", Kind: "storage_path", Name: "Demo appdata"})
			}
			after.Edges = nil
			before.Edges = append(before.Edges, model.Edge{From: "workload", To: "mount", Relation: "mounts", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Bind mount shown in inspect"}}})
			if tc.mutate != nil {
				tc.mutate(&before, &after)
			}
			report := requireDiff(t, before, after)
			var removed int
			for _, change := range report.Dependencies {
				if change.Change == "removed" {
					removed++
				}
			}
			if removed != tc.removed || (len(report.Warnings) > 0) != tc.warning {
				t.Fatalf("unexpected source-scoped history result: %+v", report)
			}
		})
	}
}

func TestDiffSuppressesAbsenceForIncompleteCoverage(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	before.Nodes[0].Attributes["ports_configured"] = "{\"80/tcp\":[]}"
	after := capture("2026-12-07T11:00:00Z")
	after.Nodes = after.Nodes[:1]
	after.Edges = nil
	for _, tc := range []struct {
		name     string
		coverage []model.Coverage
	}{
		{"stale", []model.Coverage{{Source: "docker", Status: "complete", Stale: true}}},
		{"partial", []model.Coverage{{Source: "docker", Status: "partial"}}},
		{"unavailable", []model.Coverage{{Source: "docker", Status: "unavailable"}}},
		{"missing", nil},
		{"changed", []model.Coverage{{Source: "alternate", Status: "complete"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after.Coverage = tc.coverage
			report := requireDiff(t, before, after)
			if len(report.Resources) != 0 || len(report.Dependencies) != 0 ||
				report.SuppressedRemovedResources != 1 || report.SuppressedRemovedDependencies != 1 || len(report.Warnings) != 1 {
				t.Fatalf("unstable coverage introduced absence claims: %+v", report)
			}
		})
	}
}
