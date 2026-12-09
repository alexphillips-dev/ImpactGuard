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
		g.Nodes = append(g.Nodes, model.Node{ID: "vm-network", Name: "VM Network", Kind: "network", Attributes: map[string]string{"manager": "libvirt"}})
		g.Edges = append(g.Edges, model.Edge{
			From: "vm", To: "vm-network", Confidence: "observed", Relation: "attached_to",
			Evidence: []model.Evidence{{Source: "libvirt domain XML", Detail: "Network interface in the current definition.", ObservedAt: g.CollectedAt}},
		})
	}
	after.Edges[1].Relation = "configured_for"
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

func TestDiffKeepsDockerNetworkObservationSeparateFromConfiguration(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	before.Nodes[1].Attributes[model.DockerNetworkInventoryAttribute] = "missing"
	before.Nodes[1].Attributes[model.DockerNetworkObservedAtAttribute] = before.CollectedAt
	before.Edges[0].Evidence = append(before.Edges[0].Evidence, model.Evidence{
		Source: model.DockerUnresolvedNetworkEvidenceSource, Detail: "The recorded Docker network ID is absent from the current inventory.",
		ObservedAt: before.CollectedAt,
	})
	after.Nodes[1].Attributes[model.DockerNetworkInventoryAttribute] = "present"
	after.Nodes[1].Attributes[model.DockerNetworkObservedAtAttribute] = after.CollectedAt
	after.Nodes[1].Attributes[model.InventoryAliasesAttribute] = `["legacy-network"]`
	report := requireDiff(t, before, after)
	if len(report.Resources)+len(report.Dependencies)+len(report.Warnings) != 0 {
		t.Fatalf("inventory provenance appeared as a configuration change: %+v", report)
	}
	if after.Nodes[1].Attributes[model.InventoryAliasesAttribute] == "" {
		t.Fatal("diff modified its input network")
	}
	after.Nodes[1].Name = "Renamed network"
	report = requireDiff(t, before, after)
	if len(report.Resources) != 1 || report.Resources[0].Change != "modified" {
		t.Fatalf("a verified network rename was hidden: %+v", report)
	}
}

func TestDiffSuppressesNetworkRemovalWhenEngineInventoryIsUnavailable(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	before.Origin, after.Origin = "unraid-host", "unraid-host"
	before.Nodes[1].Attributes[model.DockerNetworkInventoryAttribute] = "present"
	after.Nodes = after.Nodes[:1]
	after.Edges = nil
	report := requireDiff(t, before, after)
	if len(report.Resources)+len(report.Dependencies) != 0 ||
		report.SuppressedRemovedResources != 1 || report.SuppressedRemovedDependencies != 1 {
		t.Fatalf("missing Engine inventory was treated as a verified removal: %+v", report)
	}
	after.Nodes = append(after.Nodes, model.Node{ID: "other", Kind: "network", Name: "Other", Attributes: map[string]string{
		"namespace": "docker", model.DockerNetworkInventoryAttribute: "present",
	}})
	report = requireDiff(t, before, after)
	if len(report.Resources) != 2 || len(report.Dependencies) != 1 || report.Dependencies[0].Change != "removed" {
		t.Fatalf("complete Engine inventory did not confirm a removal: %+v", report)
	}
}

func TestDiffDistinguishesReturnedAliasesFromVerifiedNewNetworkIDs(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	before.Origin, after.Origin = "unraid-host", "unraid-host"
	before.Nodes[1].Attributes[model.DockerNetworkInventoryAttribute] = "present"
	before.Nodes[1].Attributes[model.InventoryAliasesAttribute] = `["stored-network"]`
	after.Nodes[1].ID = "stored-network"
	after.Edges[0].To = "stored-network"
	report := requireDiff(t, before, after)
	if len(report.Resources)+len(report.Dependencies) != 0 ||
		report.SuppressedRemovedResources != 1 || report.SuppressedRemovedDependencies != 1 {
		t.Fatalf("known reference was described as a network replacement: %+v", report)
	}
	after.Nodes[1].Attributes[model.DockerNetworkInventoryAttribute] = "present"
	report = requireDiff(t, before, after)
	if len(report.Resources) != 2 || len(report.Dependencies) != 2 || len(report.Warnings) != 0 {
		t.Fatalf("a verified network ID replacement was hidden: %+v", report)
	}
}

func TestDiffIgnoresAddedStorageDiagnosticObservations(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	for _, g := range []*model.Graph{&before, &after} {
		path := model.Node{ID: "path", Kind: "storage_path", Name: "/mnt/pool/appdata", Attributes: map[string]string{"storage_resolution": "unresolved"}}
		share := model.Node{ID: "share", Kind: "share", Name: "Appdata", Attributes: map[string]string{"cachePool": "pool"}}
		if g == &after {
			path.Attributes[model.StorageUnresolvedReasonAttribute] = model.StorageMountNotFound
			path.Attributes[model.StorageShareBackingReasonAttribute] = model.StorageMultipleLocations
			path.Attributes[model.StorageFileVerificationAttribute] = model.StorageFileVerification{
				ObservedAt: after.CollectedAt, Verified: 2,
			}.Encode()
			share.Attributes["exclusive"] = "yes"
		}
		g.Nodes = append(g.Nodes, path, share)
	}
	if report := requireDiff(t, before, after); len(report.Resources) != 0 || len(report.Dependencies) != 0 {
		t.Fatalf("diagnostic reason changed the semantic diff: %+v", report)
	}
}

func TestDiffIgnoresPhysicalBackingButKeepsConfiguredMountChanges(t *testing.T) {
	before := capture("2026-12-07T10:00:00Z")
	after := capture("2026-12-07T11:00:00Z")
	for _, g := range []*model.Graph{&before, &after} {
		node := model.Node{ID: "storage-path", Kind: "storage_path", Name: "/mnt/cache/appdata", Attributes: map[string]string{"mount_type": "bind"}}
		attrs := node.Attributes
		if g == &before {
			attrs["storage_resolution"] = "verified"
			attrs["storage_resolved_path"] = "/mnt/cache/appdata"
			attrs["storage_mount_kind"] = "local"
			attrs["storage_mount_point"] = "/mnt/cache"
			attrs["storage_backing_reported"], attrs["storage_backing_candidates"] = "2", "1"
			g.Edges = append(g.Edges, model.Edge{
				From: node.ID, To: "pool", Relation: "hosted_on", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "Unraid disks.ini and kernel mount table", Detail: "Observed physical backing."}},
			})
		} else {
			attrs["storage_resolution"] = "missing"
			attrs["storage_existing_parent"], attrs["storage_missing_suffix"] = "/mnt/cache", "appdata"
		}
		g.Nodes = append(g.Nodes, node, model.Node{ID: "pool", Kind: "pool", Name: "cache"})
		g.Edges = append(g.Edges, model.Edge{
			From: "workload", To: node.ID, Relation: "mounts", Confidence: "observed",
			Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Bind mount at /config."}},
		})
	}
	for _, pair := range [][2]model.Graph{{before, after}, {after, before}} {
		report := requireDiff(t, pair[0], pair[1])
		if len(report.Resources)+len(report.Dependencies)+len(report.Warnings) != 0 {
			t.Fatalf("physical path observations changed the configuration history: %+v", report)
		}
	}
	after.Edges[len(after.Edges)-1].Evidence[0].Detail = "Bind mount at /cache."
	report := requireDiff(t, before, after)
	if len(report.Resources) != 0 || len(report.Dependencies) != 1 ||
		report.Dependencies[0].Relation != "mounts" || report.Dependencies[0].Change != "modified" {
		t.Fatalf("changed configured mount destination was lost: %+v", report)
	}
}

func TestDiffVerifiesLegacyMembershipAgainstCurrentPoolEvidence(t *testing.T) {
	const oldAt = "2026-12-07T10:00:00Z"
	const newAt = "2026-12-07T11:00:00Z"
	for _, tc := range []struct {
		name   string
		mutate func(*model.Graph, *model.Graph)
		remove bool
	}{
		{name: "legacy positive evidence and a current complete pool census", remove: true},
		{name: "legacy target census unknown", mutate: func(_, after *model.Graph) {
			delete(after.Nodes[0].Attributes, model.PoolMembershipObservedAtAttribute)
		}},
		{name: "target census belongs to a different capture", mutate: func(_, after *model.Graph) {
			after.Nodes[0].Attributes[model.PoolMembershipObservedAtAttribute] = oldAt
		}},
		{name: "target topology count lacks corresponding evidence", mutate: func(_, after *model.Graph) {
			after.Nodes[0].Attributes["storage_members"] = "2"
		}},
		{name: "stale older topology", mutate: func(before, _ *model.Graph) { before.Coverage[0].Stale = true }},
		{name: "partial newer inventory", mutate: func(_, after *model.Graph) { after.Coverage[0].Status = "partial" }},
		{name: "membership edge evidence belongs to older source", mutate: func(before, _ *model.Graph) {
			before.Edges[len(before.Edges)-1].Evidence[0].ObservedAt = "2026-12-07T09:59:00Z"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			generation := func(when string) model.Graph {
				return model.Graph{
					Origin: "unraid-host", SchemaVersion: "1.0", CollectedAt: when,
					Nodes: []model.Node{
						{ID: "cache", Name: "cache", Kind: "pool", Attributes: map[string]string{}},
						{ID: "survivor", Name: "cache", Kind: "disk", Attributes: map[string]string{"storage_device_class": "pool_member"}},
					},
					Edges: []model.Edge{{
						From: "cache", To: "survivor", Relation: "pool_member", Confidence: "observed",
						Evidence: []model.Evidence{{Source: model.NativePoolTopologyEvidenceSource, Detail: "Matched slot.", ObservedAt: when}},
					}},
					Coverage: []model.Coverage{
						{Source: "unraid-storage", Status: "complete", ObservedAt: when},
						{Source: "libvirt", Status: "unavailable"},
					},
				}
			}
			before, after := generation(oldAt), generation(newAt)
			before.Nodes = append(before.Nodes, model.Node{
				ID: "member", Name: "cache2", Kind: "disk", Attributes: map[string]string{"storage_device_class": "pool_member"},
			})
			before.Edges = append(before.Edges, model.Edge{
				From: "cache", To: "member", Relation: "pool_member", Confidence: "observed",
				Evidence: []model.Evidence{{Source: model.NativePoolTopologyEvidenceSource, Detail: "Matched slot.", ObservedAt: oldAt}},
			})
			before.Nodes[0].Attributes["storage_members"] = "2"
			after.Nodes[0].Attributes["storage_members"] = "1"
			after.Nodes[0].Attributes[model.PoolMembershipObservedAtAttribute] = newAt
			if tc.mutate != nil {
				tc.mutate(&before, &after)
			}
			report := requireDiff(t, before, after)
			if tc.remove {
				if len(report.Resources) != 1 || report.Resources[0].Change != "removed" ||
					len(report.Dependencies) != 1 || report.Dependencies[0].Change != "removed" || len(report.Warnings) != 0 {
					t.Fatalf("current matching pool evidence did not confirm removal: %+v", report)
				}
			} else if len(report.Resources)+len(report.Dependencies) != 0 ||
				report.SuppressedRemovedResources != 1 || report.SuppressedRemovedDependencies != 1 || len(report.Warnings) != 1 {
				t.Fatalf("absent or stale pool evidence confirmed removal: %+v", report)
			}
		})
	}
}

func TestDiffOmitsTransientPlannerFaultModel(t *testing.T) {
	snapshot := func(at string, proof bool) model.Graph {
		attributes := map[string]string{"storage_health": "healthy"}
		if proof {
			attributes[model.StoragePoolFaultModelAttribute] = model.PoolFaultModel{
				Version: model.PoolFaultModelVersion, ObservedAt: at,
				Groups: []model.PoolFaultGroup{{Members: []string{"slot"}, Exact: true}},
			}.Encode()
		}
		return model.Graph{SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: at,
			Nodes:    []model.Node{{ID: "cache", Kind: "pool", Name: "cache", Attributes: attributes}},
			Coverage: []model.Coverage{{Source: "unraid-storage", Status: "complete", ObservedAt: at}},
		}
	}
	first := snapshot("2026-12-09T14:00:00Z", true)
	for _, second := range []model.Graph{snapshot("2026-12-09T14:01:00Z", true), snapshot("2026-12-09T14:01:00Z", false)} {
		if report := requireDiff(t, first, second); len(report.Resources) != 0 || len(report.Dependencies) != 0 {
			t.Fatalf("runtime topology observations appeared as configuration changes: %+v", report)
		}
	}
	if first.Nodes[0].Attributes[model.StoragePoolFaultModelAttribute] == "" {
		t.Fatal("configuration diff changed the underlying captured fault model")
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

func TestDiffUsesOwningSourceForMissingConfigurationAttributes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		key      string
		mutate   func(*model.Graph, *model.Graph)
		verified bool
	}{
		{name: "last configured port", key: "ports_configured", verified: true},
		{name: "unowned attribute", key: "custom"},
		{name: "partial Docker", key: "ports_configured", mutate: func(_, after *model.Graph) {
			after.Coverage[0].Status = "partial"
		}},
		{name: "stale prior Docker", key: "ports_configured", mutate: func(before, _ *model.Graph) {
			before.Coverage[0].Stale = true
		}},
		{name: "different capture origin", key: "ports_configured", mutate: func(before, _ *model.Graph) {
			before.Origin = "different-collector"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := capture("2026-12-07T10:00:00Z")
			after := capture("2026-12-07T11:00:00Z")
			for _, g := range []*model.Graph{&before, &after} {
				g.Origin = "unraid-host"
				g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "unavailable"})
			}
			before.Nodes[0].Attributes[tc.key] = `{"443/tcp":[{"HostPort":"8443"}]}`
			if tc.mutate != nil {
				tc.mutate(&before, &after)
			}
			report := requireDiff(t, before, after)
			if tc.verified {
				if len(report.Resources) != 1 || report.Resources[0].ID != "workload" || report.Resources[0].Change != "modified" || len(report.Warnings) != 0 {
					t.Fatalf("expected verified configured port removal: %+v", report)
				}
			} else if len(report.Resources) != 0 || len(report.Warnings) != 1 || report.SuppressedRemovedResources != 0 {
				t.Fatalf("expected warning for suppressed attribute removal without counting a missing node: %+v", report)
			}
		})
	}
}

func TestDiffUsesOwningSourceForFactRemovalOnSurvivingMount(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mutate   func(*model.Graph, *model.Graph)
		verified bool
	}{
		{name: "one of two bind destinations", verified: true},
		{name: "unavailable Docker", mutate: func(_, after *model.Graph) { after.Coverage[0].Status = "unavailable" }},
		{name: "additional evidence is not Docker owned", mutate: func(before, after *model.Graph) {
			for _, g := range []*model.Graph{before, after} {
				g.Edges[1].Evidence[0].Source = "another collector"
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := capture("2026-12-07T10:00:00Z")
			after := capture("2026-12-07T11:00:00Z")
			for _, g := range []*model.Graph{&before, &after} {
				g.Origin = "unraid-host"
				g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "unavailable"})
				g.Nodes = append(g.Nodes, model.Node{ID: "mount", Kind: "storage_path", Name: "Demo appdata"})
				g.Edges = append(g.Edges, model.Edge{From: "workload", To: "mount", Relation: "mounts", Confidence: "observed",
					Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Bind mount to /config"}}})
			}
			before.Edges[1].Evidence = append(before.Edges[1].Evidence, model.Evidence{Source: "docker inspect", Detail: "Bind mount to /cache"})
			if tc.mutate != nil {
				tc.mutate(&before, &after)
			}
			report := requireDiff(t, before, after)
			if tc.verified {
				if len(report.Dependencies) != 1 || report.Dependencies[0].Relation != "mounts" || report.Dependencies[0].Change != "modified" {
					t.Fatalf("a confirmed missing Docker mount fact should change the surviving relationship: %+v", report)
				}
			} else if len(report.Dependencies) != 0 {
				t.Fatalf("mount fact removal was not established: %+v", report)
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
