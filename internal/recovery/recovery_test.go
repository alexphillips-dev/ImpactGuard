package recovery

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCatalogRejectsAmbiguousFields(t *testing.T) {
	for _, raw := range []string{
		`{"schema_version":"draft","schema_version":"1.0","records":[]}`,
		`{"schema_version":"1.0","records":null}`,
		`{"schema_version":"1.0","records":[]}{}`,
		`{"schema_version":"1.0","records":[],"extra":true}`,
		`{"schema_version":"draft","ſchema_version":"1.0","records":[]}`,
		`{"ſchema_version":"1.0","records":[]}`,
	} {
		if _, err := DecodeCatalog(strings.NewReader(raw)); err == nil {
			t.Fatal("accepted ambiguous or unsupported catalog JSON")
		}
	}
	digest := strings.Repeat("a", 64)
	record := fmt.Sprintf(`{"schema_version":"1.0","records":[{"scope_id":%[1]q,"artifact_sha256":%[1]q,"backup_at":"2026-12-01T00:00:00Z","readable_at":"2026-12-01T01:00:00Z"}]}`, digest)
	if _, err := DecodeCatalog(strings.NewReader(record)); err != nil {
		t.Fatalf("valid recovery record rejected: %v", err)
	}
	aliased := strings.Replace(record, `"scope_id"`, `"ſcope_id"`, 1)
	if _, err := DecodeCatalog(strings.NewReader(aliased)); err == nil {
		t.Fatal("accepted alternate spelling of a recovery record field")
	}
}

func TestPlanOrderAndExactRestoreScope(t *testing.T) {
	g := model.Graph{CollectedAt: "2026-10-15T09:58:00Z", Edges: []model.Edge{
		{From: "db", To: "pool", Confidence: "observed", Relation: "disk_on"},
		{From: "service", To: "db", Confidence: "observed", Relation: "requires"},
		{From: "service", To: "network", Confidence: "observed", Relation: "attached_to"},
		{From: "pool", To: "copy", Confidence: "observed", Relation: "protected_by"},
	}}
	r := analysis.Report{Selected: model.Node{ID: "pool"}, Scenario: "failure", CoverageState: "complete", InferredCount: 1, Impacts: []analysis.Impacted{
		{ID: "db", Classification: "observed"}, {ID: "service", Classification: "observed"}, {ID: "maybe", Classification: "inferred"},
	}}
	now := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	plan := Build(g, r, Catalog{}, now)
	if strings.Join(plan.Order, ",") != "pool,db,service" || strings.Join(plan.Prerequisites, ",") != "network" || plan.Readiness != "unknown" {
		t.Fatalf("unexpected checklist: %+v", plan)
	}
	artifact := strings.Repeat("a", 64)
	catalog := Catalog{Records: []Record{{
		ScopeID: plan.ScopeID, ArtifactSHA256: artifact, BackupAt: "2026-10-15T05:00:00Z",
		ReadableAt: "2026-10-15T06:00:00Z", IndependentLocation: true,
		Restore: &Drill{ArtifactSHA256: strings.Repeat("b", 64), ScopeID: plan.ScopeID, CompletedAt: "2026-10-15T07:00:00Z", Result: "passed", Validation: "test login completed"},
	}}}
	if got := Build(g, r, catalog, now).Readiness; got != "backup_present_unverified" {
		t.Fatalf("another artifact incorrectly counted: %s", got)
	}
	catalog.Records[0].Restore.ArtifactSHA256 = artifact
	verified := Build(g, r, catalog, now)
	if verified.Readiness != "verified_restore" || !strings.Contains(strings.Join(verified.Checks, " "), "Verify possible dependencies separately.") {
		t.Fatalf("matching drill should verify the observed scope and retain the inferred warning: %+v", verified)
	}
	for _, blank := range []string{"", "  \n\t", "\u00a0 \t\u3000"} {
		catalog.Records[0].Restore.Validation = blank
		if readiness := Build(g, r, catalog, now).Readiness; readiness != "backup_present_unverified" {
			t.Errorf("blank attestation %q counted as a verified restore: %s", blank, readiness)
		}
	}
	catalog.Records[0].Restore.Validation = "test login completed"
	r.RelevantCoverage = []model.Coverage{{Source: "docker", Stale: true}}
	if got := Build(g, r, catalog, now).Readiness; got != "unknown" {
		t.Fatalf("stale graph allowed readiness: %s", got)
	}
	g.Edges = append(g.Edges, model.Edge{From: "pool", To: "db", Confidence: "observed", Relation: "requires"})
	cycle := Build(g, r, catalog, now)
	if len(cycle.Order) != 0 || len(cycle.Unresolved) != 3 || cycle.ScopeID == plan.ScopeID {
		t.Fatalf("cycle must require manual ordering: %+v", cycle)
	}
}

func catalogForScope(scope string, now time.Time) Catalog {
	artifact := strings.Repeat("a", 64)
	return Catalog{Records: []Record{{
		ScopeID: scope, ArtifactSHA256: artifact, IndependentLocation: true,
		BackupAt: now.Add(-3 * time.Hour).Format(time.RFC3339), ReadableAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
		Restore: &Drill{ArtifactSHA256: artifact, ScopeID: scope, CompletedAt: now.Add(-time.Hour).Format(time.RFC3339),
			Result: "passed", Validation: "test login completed"},
	}}}
}

func TestReadinessRequiresCurrentCaptureAndRelevantCoverage(t *testing.T) {
	now := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Minute).Format(time.RFC3339)
	old := now.Add(-15 * time.Minute).Format(time.RFC3339)
	future := now.Add(time.Minute).Format(time.RFC3339)
	for _, tc := range []struct {
		name     string
		mutate   func(*model.Graph)
		limited  bool
		verified bool
	}{
		{name: "current complete capture", verified: true},
		{name: "unrelated unavailable VM", verified: true, mutate: func(g *model.Graph) {
			g.Coverage[1].Status, g.Coverage[1].Stale, g.Coverage[1].ObservedAt = "unavailable", true, old
		}},
		{name: "relevant partial coverage", mutate: func(g *model.Graph) { g.Coverage[0].Status = "partial" }},
		{name: "relevant unavailable coverage", mutate: func(g *model.Graph) { g.Coverage[0].Status = "unavailable" }},
		{name: "relevant source missing", mutate: func(g *model.Graph) { g.Coverage = g.Coverage[1:] }},
		{name: "relevant stale flag", mutate: func(g *model.Graph) { g.Coverage[0].Stale = true }},
		{name: "relevant old source timestamp", mutate: func(g *model.Graph) { g.Coverage[0].ObservedAt = old }},
		{name: "relevant future source timestamp", mutate: func(g *model.Graph) { g.Coverage[0].ObservedAt = future }},
		{name: "old capture", mutate: func(g *model.Graph) { g.CollectedAt = old }},
		{name: "future capture", mutate: func(g *model.Graph) { g.CollectedAt = future }},
		{name: "truncated report", limited: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := model.Graph{SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: fresh,
				Nodes:    []model.Node{{ID: "app", Kind: "container", Name: "Test app"}},
				Coverage: []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: fresh}, {Source: "libvirt", Status: "complete", ObservedAt: fresh}}}
			if tc.mutate != nil {
				tc.mutate(&g)
			}
			report, err := analysis.Analyze(g, "app", "failure")
			if err != nil {
				t.Fatal(err)
			}
			report.DetailsLimited = tc.limited
			scope := Build(g, report, Catalog{}, now).ScopeID
			plan := Build(g, report, catalogForScope(scope, now), now)
			want := "unknown"
			if tc.verified {
				want = "verified_restore"
			}
			if plan.Readiness != want {
				t.Fatalf("readiness = %s, want %s (coverage %s: %+v)", plan.Readiness, want, report.CoverageState, report.RelevantCoverage)
			}
			if tc.name == "current complete capture" {
				legacy := fmt.Sprintf("%x", sha256.Sum256([]byte(`{"Selected":"app","Relations":null}`)))
				if previous := Build(g, report, catalogForScope(legacy, now), now); previous.Readiness != "unknown" {
					t.Fatal("the earlier scope format must not validate against the new fingerprint")
				}
			}
		})
	}
}

func TestDemoKeepsManualGuidanceWithoutLiveCapture(t *testing.T) {
	now := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	g := model.Graph{Origin: "synthetic-demo", CollectedAt: "2026-10-14T10:00:00Z"}
	r := analysis.Report{Selected: model.Node{ID: "app"}, Scenario: "failure", CoverageState: "complete"}
	plan := Build(g, r, Catalog{}, now)
	if plan.Readiness != "unknown" || strings.Contains(plan.Basis, "Refresh stale inventory") {
		t.Fatalf("demo should present manual guidance without a live refresh prompt: %+v", plan)
	}
	if withEvidence := Build(g, r, catalogForScope(plan.ScopeID, now), now); withEvidence.Readiness != "unknown" {
		t.Fatal("a demo catalog must still meet freshness requirements")
	}
}

func TestScopeFingerprintIncludesStorageConfigurationFacts(t *testing.T) {
	now := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	report := analysis.Report{Selected: model.Node{ID: "pool"}, Scenario: "failure", CoverageState: "complete",
		Impacts: []analysis.Impacted{{ID: "app", Classification: "observed"}, {ID: "vm", Classification: "observed"}}}
	fixture := func() model.Graph {
		return model.Graph{CollectedAt: "2026-10-15T09:58:00Z", Edges: []model.Edge{
			{From: "vm", To: "pool", Confidence: "observed", Relation: "disk_on", Evidence: []model.Evidence{{
				Source: "libvirt domain XML", Detail: "Local file disk source for vda in the saved definition.", ObservedAt: "2026-10-15T09:58:00Z"}}},
			{From: "app", To: "pool", Confidence: "observed", Relation: "mounts", Evidence: []model.Evidence{{
				Source: "docker inspect", Detail: "bind mount /config from /mnt/test (writable: true)", ObservedAt: "2026-10-15T09:58:00Z"}}},
		}}
	}
	base := Build(fixture(), report, Catalog{}, now)
	catalog := catalogForScope(base.ScopeID, now)
	for _, tc := range []struct {
		name    string
		mutate  func(*model.Graph)
		changed bool
	}{
		{name: "Docker bind destination", changed: true, mutate: func(g *model.Graph) {
			g.Edges[1].Evidence[0].Detail = "bind mount /other-config from /mnt/test (writable: true)"
		}},
		{name: "Docker mount access mode", changed: true, mutate: func(g *model.Graph) {
			g.Edges[1].Evidence[0].Detail = "bind mount /config from /mnt/test (writable: false)"
		}},
		{name: "VM disk target", changed: true, mutate: func(g *model.Graph) {
			g.Edges[0].Evidence[0].Detail = "Local file disk source for vdb in the saved definition."
		}},
		{name: "observation and view changes", mutate: func(g *model.Graph) {
			g.CollectedAt = "2026-10-15T09:59:00Z"
			ev := &g.Edges[0].Evidence
			*ev = append(*ev, model.Evidence{Source: "libvirt domain XML", Detail: "Local file disk source for vda in the current definition.", ObservedAt: g.CollectedAt})
			g.Edges[1].Evidence[0].ObservedAt = g.CollectedAt
			slices.Reverse(g.Edges)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fixture()
			tc.mutate(&g)
			plan := Build(g, report, catalog, now)
			if tc.changed != (plan.ScopeID != base.ScopeID) || tc.changed != (plan.Readiness == "unknown") || !slices.Equal(plan.Order, base.Order) {
				t.Fatalf("unexpected scope/readiness/order after %s: %+v", tc.name, plan)
			}
		})
	}
}

func TestScopeKeepsConfiguredWorkloadNetworksAcrossRuntimeChanges(t *testing.T) {
	now := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	for _, kind := range []string{"container", "vm"} {
		t.Run(kind, func(t *testing.T) {
			g := model.Graph{CollectedAt: "2026-10-15T09:58:00Z",
				Nodes: []model.Node{{ID: "workload", Kind: kind}, {ID: "network", Kind: "network"}},
				Edges: []model.Edge{{From: "workload", To: "network", Relation: "configured_for", Confidence: "observed"}}}
			r := analysis.Report{Selected: g.Nodes[0], Scenario: "failure", CoverageState: "complete"}
			stopped := Build(g, r, Catalog{}, now)
			catalog := catalogForScope(stopped.ScopeID, now)
			active := g.Edges[0]
			active.Relation = "attached_to"
			for _, edges := range [][]model.Edge{{active}, {active, g.Edges[0]}} {
				g.Edges = edges
				plan := Build(g, r, catalog, now)
				if !slices.Equal(stopped.Prerequisites, []string{"network"}) || !slices.Equal(plan.Prerequisites, stopped.Prerequisites) ||
					plan.ScopeID != stopped.ScopeID || plan.Readiness != "verified_restore" || !slices.Equal(plan.Order, stopped.Order) {
					t.Fatalf("runtime network observation changed the configuration scope: %+v", plan)
				}
			}
			g.Nodes[1].ID = "new-network"
			g.Edges = []model.Edge{{From: "workload", To: "new-network", Relation: "configured_for", Confidence: "observed"}}
			changed := Build(g, r, catalog, now)
			if changed.ScopeID == stopped.ScopeID || changed.Readiness != "unknown" || !slices.Equal(changed.Prerequisites, []string{"new-network"}) {
				t.Fatalf("updated network assignment should invalidate the old scope: %+v", changed)
			}
		})
	}
}

func TestVMNetworkScopeDistinguishesSavedConnectionsWithinSameLiveSet(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	when := now.Add(-time.Minute).Format(time.RFC3339)
	build := func(state, quality string, live, saved []string) model.Graph {
		g := model.Graph{
			Origin: "unraid-host", CollectedAt: when,
			Nodes: []model.Node{
				{ID: "vm", Kind: "vm", Name: "Fixture guest", Attributes: map[string]string{"state": state, model.VMSavedDefinitionAttribute: quality}},
				{ID: "bridge-a", Kind: "network", Name: "Fixture A", Attributes: map[string]string{"manager": "libvirt"}},
				{ID: "bridge-b", Kind: "network", Name: "Fixture B", Attributes: map[string]string{"manager": "libvirt"}},
			},
			Coverage: []model.Coverage{{Source: "libvirt", Status: "complete", ObservedAt: when}},
		}
		for _, view := range []struct {
			relation, suffix string
			networks         []string
		}{
			{"attached_to", model.VMCurrentDefinitionSuffix, live},
			{"configured_for", model.VMSavedDefinitionSuffix, saved},
		} {
			for _, id := range view.networks {
				g.Edges = append(g.Edges, model.Edge{From: "vm", To: id, Relation: view.relation, Confidence: "observed",
					Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource, Detail: "Configured host bridge" + view.suffix, ObservedAt: when}}})
			}
		}
		return g
	}
	plan := func(g model.Graph, catalog Catalog) Plan {
		report, err := analysis.AnalyzeAt(g, "vm", "failure", now)
		if err != nil {
			t.Fatal(err)
		}
		return Build(g, report, catalog, now)
	}
	both := []string{"bridge-a", "bridge-b"}
	legacy := fmt.Sprintf("%x", sha256.Sum256([]byte(`{"Version":2,"Selected":"vm","Relations":[{"From":"vm","To":"bridge-a","Relation":"network_membership"},{"From":"vm","To":"bridge-b","Relation":"network_membership"}]}`)))
	catalog := catalogForScope(legacy, now)
	matching := build("running", "complete", both, both)
	stopped := build("shut off", "", nil, both)
	for _, g := range []model.Graph{matching, stopped} {
		if same := plan(g, catalog); same.ScopeID != legacy || same.Readiness != "verified_restore" {
			t.Fatalf("existing matching VM network catalog lost compatibility: %+v", same)
		}
	}
	seen := make(map[string]bool)
	for _, saved := range [][]string{{"bridge-a"}, {"bridge-b"}, nil} {
		g := build("running", "complete", both, saved)
		changed := plan(g, catalog)
		if changed.ScopeID == legacy || seen[changed.ScopeID] || changed.Readiness != "unknown" || !slices.Equal(changed.Prerequisites, both) {
			t.Fatalf("divergent next-start connections reused an old scope: %+v", changed)
		}
		seen[changed.ScopeID] = true
		slices.Reverse(g.Edges)
		if same := plan(g, catalogForScope(changed.ScopeID, now)); same.ScopeID != changed.ScopeID || same.Readiness != "verified_restore" {
			t.Fatalf("reordered evidence changed the new exact scope: %+v", same)
		}
	}
}

func TestVMDiskScopeIncludesNextStartMappingsAndGatesMissingDefinitions(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	observedAt := now.Add(-time.Minute).Format(time.RFC3339)
	type disk struct{ id, target string }
	build := func(state, quality string, current, saved []disk) model.Graph {
		g := model.Graph{
			Origin: "unraid-host", CollectedAt: observedAt,
			Nodes: []model.Node{
				{ID: "vm", Kind: "vm", Name: "Fixture guest", Attributes: map[string]string{"state": state, model.VMSavedDefinitionAttribute: quality}},
			},
			Coverage: []model.Coverage{{Source: "libvirt", Status: "complete", ObservedAt: observedAt}},
		}
		added := make(map[string]bool)
		for _, data := range []struct {
			view  string
			disks []disk
		}{{"current", current}, {"saved", saved}} {
			for _, definition := range data.disks {
				if !added[definition.id] {
					g.Nodes = append(g.Nodes, model.Node{ID: definition.id, Kind: "storage_path", Name: "/mnt/pool/" + definition.id})
					added[definition.id] = true
				}
				relation := "disk_on"
				if data.view == "saved" && state == "running" {
					relation = "configured_for"
				}
				g.Edges = append(g.Edges, model.Edge{From: "vm", To: definition.id, Relation: relation, Confidence: "observed",
					Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource,
						Detail: "Local file disk source for " + definition.target + " in the " + data.view + " definition.", ObservedAt: observedAt}}})
			}
		}
		return g
	}
	create := func(g model.Graph, catalog Catalog) Plan {
		report, err := analysis.AnalyzeAt(g, "vm", "failure", now)
		if err != nil {
			t.Fatal(err)
		}
		return Build(g, report, catalog, now)
	}
	diskA := []disk{{"fixture-a", "vda"}}
	diskB := []disk{{"fixture-b", "vda"}}
	matching := build("running", "complete", diskA, diskA)
	base := create(matching, Catalog{})
	catalog := catalogForScope(base.ScopeID, now)
	for _, tc := range []struct {
		name    string
		graph   model.Graph
		binding string
	}{
		{"same active and next-start disks", matching, "verified_restore"},
		{"unchanged disk while stopped", build("shut off", "", nil, diskA), "verified_restore"},
		{"transient VM positively established", build("running", "transient", diskA, nil), "verified_restore"},
		{"legacy running VM without saved evidence", build("running", "", diskA, nil), "unknown"},
		{"incompletely read saved VM", build("running", "partial", diskA, nil), "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := create(tc.graph, catalog)
			if plan.ScopeID != base.ScopeID || plan.Readiness != tc.binding {
				t.Fatalf("same dependency mapping has unexpected scope or readiness: %+v", plan)
			}
		})
	}
	for _, tc := range []struct {
		name string
		next []disk
		want []string
	}{
		{"new saved path", diskB, []string{"fixture-a", "fixture-b"}},
		{"same path, moved saved target", []disk{{"fixture-a", "vdb"}}, []string{"fixture-a"}},
		{"explicitly empty saved definition", nil, []string{"fixture-a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := build("running", "complete", diskA, tc.next)
			plan := create(g, catalog)
			if plan.ScopeID == base.ScopeID || plan.Readiness != "unknown" ||
				!slices.Equal(plan.Prerequisites, tc.want) || !slices.Equal(plan.Order, []string{"vm"}) {
				t.Fatalf("previous scope accepted a divergent saved configuration: %+v", plan)
			}
			current := catalogForScope(plan.ScopeID, now)
			if next := create(g, current); next.Readiness != "verified_restore" {
				t.Fatalf("exact new artifact and drill did not verify: %+v", next)
			}
			slices.Reverse(g.Edges)
			if next := create(g, current); next.ScopeID != plan.ScopeID {
				t.Fatalf("mapping fingerprint changed due to iteration order: %+v", next)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func(*model.Graph)
	}{
		{"partial dependencies", func(g *model.Graph) {
			g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt-dependencies", Status: "partial", ObservedAt: observedAt})
		}},
		{"missing observation time", func(g *model.Graph) { g.Coverage[0].ObservedAt = "" }},
		{"duplicate source observations", func(g *model.Graph) { g.Coverage = append(g.Coverage, g.Coverage[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := build("running", "complete", diskA, diskA)
			tc.mutate(&g)
			if plan := create(g, catalog); plan.Readiness != "unknown" {
				t.Fatalf("incomplete current VM evidence verified a restore: %+v", plan)
			}
		})
	}
}
