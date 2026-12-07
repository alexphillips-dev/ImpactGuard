package recovery

import (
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
	} {
		if _, err := DecodeCatalog(strings.NewReader(raw)); err == nil {
			t.Fatal("accepted ambiguous or unsupported catalog JSON")
		}
	}
}

func TestPlanOrderAndExactRestoreScope(t *testing.T) {
	g := model.Graph{CollectedAt: "2026-10-15T08:00:00Z", Edges: []model.Edge{
		{From: "db", To: "pool", Confidence: "observed", Relation: "disk_on"},
		{From: "service", To: "db", Confidence: "observed", Relation: "requires"},
		{From: "service", To: "network", Confidence: "observed", Relation: "attached_to"},
		{From: "pool", To: "copy", Confidence: "observed", Relation: "protected_by"},
	}}
	r := analysis.Report{Selected: model.Node{ID: "pool"}, Scenario: "failure", InferredCount: 1, Impacts: []analysis.Impacted{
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
	g.Coverage = []model.Coverage{{Source: "docker", Stale: true}}
	if got := Build(g, r, catalog, now).Readiness; got != "unknown" {
		t.Fatalf("stale graph allowed readiness: %s", got)
	}
	g.Edges = append(g.Edges, model.Edge{From: "pool", To: "db", Confidence: "observed", Relation: "requires"})
	cycle := Build(g, r, catalog, now)
	if len(cycle.Order) != 0 || len(cycle.Unresolved) != 3 || cycle.ScopeID == plan.ScopeID {
		t.Fatalf("cycle must require manual ordering: %+v", cycle)
	}
}
