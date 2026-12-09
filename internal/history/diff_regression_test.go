package history

import (
	"slices"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestDiffVerifiesDeletedContainerThroughDockerCoverage(t *testing.T) {
	for _, test := range []struct {
		name  string
		stale bool
	}{
		{"VM Manager disabled", false},
		{"Docker observation retained", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := capture("2026-12-07T10:00:00Z")
			after := capture("2026-12-07T11:00:00Z")
			for _, g := range []*model.Graph{&before, &after} {
				g.Origin = "unraid-host"
				g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "unavailable", Reason: "vm_manager_disabled"})
			}
			before.Nodes[1].Attributes[model.DockerNetworkInventoryAttribute] = "present"
			before.Nodes = append(before.Nodes,
				model.Node{ID: "mount", Kind: "storage_path", Name: "Fixture mount"},
				model.Node{ID: "provider", Kind: "container", Name: "Fixture namespace"},
			)
			before.Edges = append(before.Edges,
				model.Edge{From: "workload", To: "mount", Relation: "mounts", Confidence: "observed",
					Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Configured bind mount"}}},
				model.Edge{From: "workload", To: "provider", Relation: "shares_network_namespace", Confidence: "observed",
					Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Configured namespace provider"}}},
				model.Edge{From: "workload", To: "provider", Relation: "requires", Confidence: "inferred",
					Evidence: []model.Evidence{{Source: "operator declaration", Detail: "Possible service dependency"}}},
			)
			// Network-list evidence is missing, but the target's runtime
			// attachments cannot remain after Docker confirms its deletion.
			after.Nodes = append([]model.Node(nil), before.Nodes[1:]...)
			after.Nodes[0].Attributes = map[string]string{"namespace": "docker"}
			after.Edges = nil
			after.Coverage[0].Stale = test.stale

			result := requireDiff(t, before, after)
			if test.stale {
				if len(result.Resources) != 0 || len(result.Dependencies) != 0 ||
					result.SuppressedRemovedResources != 1 || result.SuppressedRemovedDependencies != 4 {
					t.Fatalf("retained Docker data certified a removal: %+v", result)
				}
			} else if len(result.Resources) != 1 || result.Resources[0].ID != "workload" || result.Resources[0].Change != "removed" ||
				len(result.Dependencies) != 3 || result.SuppressedRemovedResources != 0 || result.SuppressedRemovedDependencies != 1 ||
				slices.ContainsFunc(result.Dependencies, func(change DependencyChange) bool {
					return change.Change != "removed" || change.Relation == "requires"
				}) {
				t.Fatalf("known deletion hid inspected links or certified unrelated evidence: %+v", result)
			}
		})
	}
}

func TestDiffMatchesVerifiedStorageAliasesAndPreservesMountChanges(t *testing.T) {
	for _, test := range []struct {
		name                        string
		reverse, modified, conflict bool
	}{
		{name: "new canonical bind"},
		{name: "volume identity returns", reverse: true},
		{name: "write mode changes", modified: true},
		{name: "second owner makes alias ambiguous", conflict: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			const path = "/mnt/cache/fixture"
			volume := model.StableID("mount", "volume", path)
			bind := model.StableID("mount", "bind", path)
			before := capture("2026-12-07T10:00:00Z")
			after := capture("2026-12-07T11:00:00Z")
			oldPath := model.Node{ID: volume, Kind: "storage_path", Name: path, Attributes: map[string]string{"mount_type": "volume"}}
			newPath := model.Node{ID: bind, Kind: "storage_path", Name: path, Attributes: map[string]string{
				"mount_type": "bind", model.InventoryAliasesAttribute: `["` + volume + `"]`,
			}}
			if test.reverse {
				oldPath, newPath = newPath, oldPath
			}
			for _, g := range []*model.Graph{&before, &after} {
				g.Origin = "unraid-host"
				g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "unavailable"})
			}
			before.Nodes, after.Nodes = append(before.Nodes, oldPath), append(after.Nodes, newPath)
			before.Edges = append(before.Edges, model.Edge{From: "workload", To: oldPath.ID, Relation: "mounts", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "docker inspect", Detail: "volume mount /data from " + path + " (writable: true)"}}})
			current := before.Edges[1]
			current.To = newPath.ID
			if test.modified {
				current.Evidence = []model.Evidence{{Source: "docker inspect", Detail: "volume mount /data from " + path + " (writable: false)"}}
			}
			after.Edges = append(after.Edges, current)
			if !test.reverse {
				after.Nodes = append(after.Nodes, model.Node{ID: "new-consumer", Kind: "container", Name: "Fixture new bind consumer"})
				after.Edges = append(after.Edges, model.Edge{From: "new-consumer", To: bind, Relation: "mounts", Confidence: "observed",
					Evidence: []model.Evidence{{Source: "docker inspect", Detail: "bind mount /cache from " + path + " (writable: true)"}}})
			}
			if test.conflict {
				after.Nodes = append(after.Nodes, model.Node{ID: "different", Kind: "storage_path", Name: "/mnt/cache/different",
					Attributes: map[string]string{model.InventoryAliasesAttribute: `["` + volume + `"]`}})
			}
			result := requireDiff(t, before, after)
			if test.conflict {
				if len(result.Dependencies) != 3 || result.SuppressedRemovedResources != 1 {
					t.Fatalf("conflicting alias claims hid identity changes: %+v", result)
				}
				return
			}
			wantResources, wantLinks := 1, 1
			if test.reverse {
				wantResources, wantLinks = 0, 0
			}
			if test.modified {
				wantLinks++
				if !slices.ContainsFunc(result.Dependencies, func(change DependencyChange) bool {
					return change.Change == "modified" && change.From == "workload" && change.To == bind &&
						change.Before.To == volume && change.After.To == bind
				}) {
					t.Fatalf("exact path alias lost mount access-mode change: %+v", result)
				}
			}
			if len(result.Resources) != wantResources || len(result.Dependencies) != wantLinks ||
				len(result.Warnings) != 0 || result.SuppressedRemovedResources != 0 || result.SuppressedRemovedDependencies != 0 {
				t.Fatalf("path alias produced extra semantic changes: %+v", result)
			}
		})
	}
}

func TestDiffUsesComparableSavedVMDefinitions(t *testing.T) {
	build := func(when, state, quality, live, saved string) model.Graph {
		g := capture(when)
		g.Nodes = append(g.Nodes, model.Node{ID: "vm", Kind: "vm", Name: "Fixture guest",
			Attributes: map[string]string{"state": state}})
		if quality != "" {
			g.Nodes[len(g.Nodes)-1].Attributes["vm_saved_definition"] = quality
		}
		for _, entry := range []struct{ id, scope string }{{live, "current"}, {saved, "saved"}} {
			if entry.id == "" {
				continue
			}
			g.Nodes = append(g.Nodes, model.Node{ID: entry.id, Kind: "storage_path", Name: "/mnt/cache/" + entry.id})
			relation := "disk_on"
			if state == "running" && entry.scope == "saved" {
				relation = "configured_for"
			}
			g.Edges = append(g.Edges, model.Edge{From: "vm", To: entry.id, Relation: relation, Confidence: "observed",
				Evidence: []model.Evidence{{Source: "libvirt domain XML", Detail: "Local file disk source for vda in the " + entry.scope + " definition."}}})
		}
		return g
	}
	running := build("2026-12-07T10:00:00Z", "running", "complete", "old-live", "saved")
	afterStop := build("2026-12-07T11:00:00Z", "shut off", "", "", "saved")
	olderRunning := build("2026-12-07T09:00:00Z", "running", "", "old-live", "")
	emptySaved := build("2026-12-07T11:00:00Z", "running", "complete", "old-live", "")
	for _, test := range []struct {
		name          string
		before, after model.Graph
		wantChanges   int
	}{
		{"same persistent storage after stopping", running, afterStop, 0},
		{"same persistent storage after starting", afterStop, running, 0},
		{"first saved XML observation after upgrading", olderRunning, running, 0},
		{"confirmed empty saved definition", running, emptySaved, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := requireDiff(t, test.before, test.after)
			if len(result.Resources) != test.wantChanges || len(result.Dependencies) != test.wantChanges ||
				result.SuppressedRemovedDependencies != 0 {
				t.Fatalf("configuration history does not match comparable VM XML: %+v", result)
			}
			if test.wantChanges > 0 && (result.Dependencies[0].To != "saved" || result.Dependencies[0].Change != "removed") {
				t.Fatalf("missing disk in comparable stored definitions was not removed: %+v", result)
			}
		})
	}
}

func TestDiffOmitsIncomparableVMDefinitions(t *testing.T) {
	build := func(when, state, quality, scope string) model.Graph {
		g := capture(when)
		g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "complete", ObservedAt: when})
		if quality == "partial" {
			g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt-dependencies", Status: "partial", ObservedAt: when})
		}
		g.Nodes = append(g.Nodes,
			model.Node{ID: "vm", Kind: "vm", Name: "Fixture guest",
				Attributes: map[string]string{"state": state, model.VMSavedDefinitionAttribute: quality}},
			model.Node{ID: scope + "-disk", Kind: "storage_path", Name: "/mnt/fixture/" + scope + ".img"},
			model.Node{ID: scope + "-net", Kind: "network", Name: scope + "-bridge", Attributes: map[string]string{"manager": "libvirt"}},
		)
		networkRelation := "configured_for"
		if scope == "current" {
			networkRelation = "attached_to"
		}
		g.Edges = append(g.Edges,
			model.Edge{From: "vm", To: scope + "-disk", Relation: "disk_on", Confidence: "observed",
				Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource, Detail: "Local file disk source for vda in the " + scope + " definition."}}},
			model.Edge{From: "vm", To: scope + "-net", Relation: networkRelation, Confidence: "observed",
				Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource, Detail: "Configured host bridge in the " + scope + " definition."}}},
		)
		return g
	}
	stopped := build("2026-12-07T10:00:00Z", "shut off", "", "saved")
	running := build("2026-12-07T11:00:00Z", "running", "partial", "current")
	legacyRunning := build("2026-12-07T11:00:00Z", "running", "", "current")
	for _, pair := range [][2]model.Graph{{stopped, running}, {running, stopped}, {stopped, legacyRunning}} {
		result := requireDiff(t, pair[0], pair[1])
		if len(result.Resources) != 0 || len(result.Dependencies) != 0 ||
			!slices.ContainsFunc(result.Warnings, func(warning string) bool { return strings.Contains(warning, "different VM definitions") }) {
			t.Fatalf("incomparable VM definitions emitted configuration changes: %+v", result)
		}
	}
	started := build("2026-12-07T11:00:00Z", "running", "complete", "current")
	started.Nodes = append(started.Nodes, stopped.Nodes[len(stopped.Nodes)-2:]...)
	for _, edge := range stopped.Edges[len(stopped.Edges)-2:] {
		edge.Relation = "configured_for"
		started.Edges = append(started.Edges, edge)
	}
	if got := requireDiff(t, stopped, started); len(got.Resources) != 0 || len(got.Dependencies) != 0 || len(got.Warnings) != 0 {
		t.Fatalf("fully readable saved definitions yielded a warning or changes: %+v", got)
	}
	anotherLive := build("2026-12-07T12:00:00Z", "running", "partial", "current")
	anotherLive.Nodes[len(anotherLive.Nodes)-2].ID = "replacement-disk"
	anotherLive.Edges[len(anotherLive.Edges)-2].To = "replacement-disk"
	if got := requireDiff(t, running, anotherLive); len(got.Resources) != 1 || len(got.Dependencies) != 1 ||
		got.Dependencies[0].To != "replacement-disk" || got.Dependencies[0].Change != "added" {
		t.Fatalf("projecting comparable live definitions hid a newly observed disk: %+v", got)
	}
	independent := build("2026-12-07T11:00:00Z", "running", "partial", "current")
	independent.Nodes = append(independent.Nodes, stopped.Nodes[len(stopped.Nodes)-2])
	independent.Edges = append(independent.Edges, model.Edge{From: "workload", To: "saved-disk", Relation: "mounts", Confidence: "observed",
		Evidence: []model.Evidence{{Source: "docker inspect", Detail: "bind mount /data from /mnt/fixture/saved.img (writable: false)"}}})
	if got := requireDiff(t, stopped, independent); len(got.Resources) != 0 || len(got.Dependencies) != 1 ||
		got.Dependencies[0].From != "workload" || got.Dependencies[0].Change != "added" {
		t.Fatalf("omitting incomparable VM definitions hid independently observed configuration: %+v", got)
	}
}

func TestDiffDoesNotTreatUnknownRunningVMDefinitionAsEmpty(t *testing.T) {
	build := func(when, quality string, incomplete bool) model.Graph {
		g := capture(when)
		g.Origin = "unraid-host"
		g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "complete", ObservedAt: when})
		g.Nodes = append(g.Nodes, model.Node{ID: "vm", Kind: "vm", Name: "Fixture guest",
			Attributes: map[string]string{"state": "running", model.VMSavedDefinitionAttribute: quality}})
		if incomplete {
			g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt-dependencies", Status: "partial", ObservedAt: when})
		}
		return g
	}
	unknown := build("2026-12-07T10:00:00Z", "", true)
	knownEmpty := build("2026-12-07T10:00:00Z", "partial", true)
	captured := build("2026-12-07T11:00:00Z", "complete", false)
	captured.Nodes = append(captured.Nodes, model.Node{ID: "disk", Kind: "storage_path", Name: "/mnt/fixture/runtime.img"})
	captured.Edges = append(captured.Edges, model.Edge{From: "vm", To: "disk", Relation: "disk_on", Confidence: "observed",
		Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource,
			Detail: "Local file disk source for vda" + model.VMCurrentDefinitionSuffix, ObservedAt: captured.CollectedAt}}})
	for _, pair := range [][2]model.Graph{{unknown, captured}, {captured, unknown}} {
		result := requireDiff(t, pair[0], pair[1])
		if len(result.Resources) != 0 || len(result.Dependencies) != 0 ||
			!slices.ContainsFunc(result.Warnings, func(warning string) bool { return strings.Contains(warning, "different VM definitions") }) {
			t.Fatalf("unknown live definition became a reported change: %+v", result)
		}
	}
	result := requireDiff(t, knownEmpty, captured)
	if len(result.Dependencies) != 1 || result.Dependencies[0].Change != "added" || result.Dependencies[0].To != "disk" {
		t.Fatalf("positively empty live definition lost a comparable change: %+v", result)
	}
}

func TestDiffUsesCompleteLibvirtForVMRemovalsWithUnrelatedCoverageGap(t *testing.T) {
	for _, tc := range []struct {
		name    string
		qualify func(*model.Graph)
		want    bool
	}{
		{name: "unrelated partial Docker templates", want: true},
		{name: "retained libvirt inventory", qualify: func(g *model.Graph) { g.Coverage[0].Stale = true }},
		{name: "untimed libvirt observation", qualify: func(g *model.Graph) { g.Coverage[0].ObservedAt = "" }},
		{name: "incomplete libvirt dependencies", qualify: func(g *model.Graph) {
			g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt-dependencies", Status: "partial", ObservedAt: g.CollectedAt})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			build := func(when string) model.Graph {
				return model.Graph{SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: when,
					Nodes: []model.Node{
						{ID: "vm", Kind: "vm", Name: "Fixture guest", Attributes: map[string]string{"state": "running", model.VMSavedDefinitionAttribute: "complete"}},
					},
					Coverage: []model.Coverage{
						{Source: "libvirt", Status: "complete", ObservedAt: when},
						{Source: "docker-templates", Status: "partial", ObservedAt: when},
					},
				}
			}
			previous, next := build("2026-12-07T10:00:00Z"), build("2026-12-07T11:00:00Z")
			previous.Nodes = append(previous.Nodes,
				model.Node{ID: "disk", Kind: "storage_path", Name: "/mnt/fixture/vm.img"},
				model.Node{ID: "bridge", Kind: "network", Name: "Fixture bridge", Attributes: map[string]string{"manager": "libvirt"}},
			)
			for _, target := range []struct{ id, detail string }{{"disk", "Local file disk source for vda"}, {"bridge", "Configured host bridge"}} {
				previous.Edges = append(previous.Edges, model.Edge{From: "vm", To: target.id, Relation: "configured_for", Confidence: "observed",
					Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource, Detail: target.detail + model.VMSavedDefinitionSuffix, ObservedAt: previous.CollectedAt}}})
			}
			if tc.qualify != nil {
				tc.qualify(&next)
			}
			report := requireDiff(t, previous, next)
			if tc.want {
				if len(report.Dependencies) != 2 || report.Dependencies[0].Change != "removed" ||
					report.Dependencies[1].Change != "removed" || report.SuppressedRemovedDependencies != 0 {
					t.Fatalf("complete comparable VM evidence did not verify removal: %+v", report)
				}
			} else if len(report.Dependencies) != 0 || report.SuppressedRemovedDependencies != 2 {
				t.Fatalf("incomplete VM evidence verified removal: %+v", report)
			}
			if len(report.Resources) != 0 || report.SuppressedRemovedResources != 2 {
				t.Fatalf("a known relationship removal does not establish globally removed resource identity: %+v", report)
			}
		})
	}
}
