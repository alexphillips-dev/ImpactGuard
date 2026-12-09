package analysis

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCoverageFollowsScenarioAndTargetSource(t *testing.T) {
	g := model.Graph{
		Origin: "unraid-host",
		Nodes: []model.Node{
			{ID: "container", Kind: "container", Name: "Container"},
			{ID: "docker-network", Kind: "network", Name: "Docker network", Attributes: map[string]string{"namespace": "docker"}},
			{ID: "vm-network", Kind: "network", Name: "VM network", Attributes: map[string]string{"manager": "libvirt"}},
			{ID: "unknown-network", Kind: "network", Name: "Unknown network"},
			{ID: "pool", Kind: "pool", Name: "Pool"},
			{ID: "disk", Kind: "disk", Name: "Disk"},
			{ID: "share", Kind: "share", Name: "Share"},
			{ID: "path", Kind: "storage_path", Name: "/mnt/test/example", Attributes: map[string]string{"storage_resolution": "verified"}},
		},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "complete"},
			{Source: "libvirt", Status: "unavailable", Reason: "vm_manager_disabled"},
			{Source: "unraid-storage", Status: "complete"},
			{Source: "storage-path-resolution", Status: "complete"},
		},
	}
	for _, tc := range []struct {
		target, scenario, state, risk string
		vmRelevant                    bool
	}{
		{"container", "update", "complete", "low", false},
		{"docker-network", "network_change", "complete", "low", false},
		{"vm-network", "network_change", "unknown", "unknown", true},
		{"unknown-network", "network_change", "partial", "unknown", true},
		{"pool", "path_change", "partial", "unknown", true},
		{"disk", "failure", "partial", "unknown", true},
		{"share", "remove", "partial", "unknown", true},
		{"path", "migration", "partial", "unknown", true},
	} {
		t.Run(tc.target, func(t *testing.T) {
			report, err := Analyze(g, tc.target, tc.scenario)
			if err != nil || report.CoverageState != tc.state || report.Risk != tc.risk || !slices.Equal(report.Coverage, g.Coverage) {
				t.Fatalf("unexpected impact assessment or global coverage: %+v, %v", report, err)
			}
			if tc.vmRelevant {
				if !slices.Equal(report.CoverageLimits, g.Coverage[1:2]) || countRule(report, "IG-COVERAGE-001") != 1 {
					t.Fatalf("expected explicitly disabled VM coverage to limit the assessment: %+v", report)
				}
			} else {
				raw, err := json.Marshal(report)
				if err != nil || !strings.Contains(string(raw), `"coverage_limits":[]`) || countRule(report, "IG-COVERAGE-001") != 0 {
					t.Fatalf("unrelated collection has limited Docker or report lost coverage array: %s, %v", raw, err)
				}
			}
		})
	}
}

func TestUnresolvedDockerReferenceLimitsOnlyRelevantCoverage(t *testing.T) {
	limitation := model.Coverage{Source: "docker-dependencies", Status: "partial"}
	g := model.Graph{
		Origin: "unraid-host",
		Nodes: []model.Node{
			{ID: "container", Kind: "container", Name: "Container"},
			{ID: "vm-network", Kind: "network", Name: "VM network", Attributes: map[string]string{"manager": "libvirt"}},
		},
		Coverage: []model.Coverage{{Source: "docker", Status: "complete"}, limitation, {Source: "libvirt", Status: "complete"}},
	}
	report, err := Analyze(g, "container", "failure")
	if err != nil || report.CoverageState != "partial" || report.Risk != "unknown" ||
		!slices.Equal(report.CoverageLimits, []model.Coverage{limitation}) {
		t.Fatalf("explicit Docker dependency gap did not qualify the report: %+v, %v", report, err)
	}
	report, err = Analyze(g, "vm-network", "network_change")
	if err != nil || report.CoverageState != "complete" || len(report.CoverageLimits) != 0 ||
		!slices.Equal(report.RelevantCoverage, g.Coverage[2:]) {
		t.Fatalf("Docker dependency gap limited the unrelated VM network: %+v, %v", report, err)
	}
}

func TestCoverageIncludesTransitiveVMAndOtherSourceShortages(t *testing.T) {
	g := model.Graph{
		Nodes: []model.Node{
			{ID: "root", Kind: "container", Name: "Root"},
			{ID: "child", Kind: "container", Name: "Child"},
			{ID: "vm", Kind: "vm", Name: "Guest"},
		},
		Edges: []model.Edge{
			{From: "child", To: "root", Relation: "requires", Confidence: "observed"},
			{From: "vm", To: "child", Relation: "requires", Confidence: "inferred"},
		},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "complete"},
			{Source: "libvirt", Status: "unavailable", Reason: "vm_access_denied"},
			{Source: "unraid-storage", Status: "unavailable"},
			{Source: "custom", Status: "unavailable"},
		},
	}
	report, err := Analyze(g, "root", "failure")
	if err != nil || report.CoverageState != "partial" || report.ObservedCount != 1 || report.InferredCount != 1 ||
		!slices.Equal(report.CoverageLimits, []model.Coverage{g.Coverage[3], g.Coverage[1]}) {
		t.Fatalf("did not preserve incompleteness for known cross-source or unknown custom coverage: %+v, %v", report, err)
	}
}

func TestCoverageDeduplicatesConservatively(t *testing.T) {
	g := model.Graph{
		Nodes: []model.Node{{ID: "root", Kind: "container", Name: "Root"}},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "partial"},
			{Source: "docker", Status: "complete"},
			{Source: "docker", Status: "unavailable"},
			{Source: "docker", Status: "complete", Stale: true},
		},
	}
	worst := g.Coverage[2]
	for range 2 {
		report, err := Analyze(g, "root", "failure")
		warnings := 0
		for _, warning := range report.Warnings {
			if strings.HasPrefix(warning, "Coverage incomplete: docker") {
				warnings++
			}
		}
		if err != nil || !slices.Equal(report.CoverageLimits, []model.Coverage{worst}) ||
			report.CoverageState != "unknown" || report.Risk != "unknown" || warnings != 1 || countRule(report, "IG-COVERAGE-001") != 1 {
			t.Fatalf("duplicate rows changed the selected shortage or repeated the warning: %+v, %v", report, err)
		}
		slices.Reverse(g.Coverage)
	}
}

func TestCoverageScopesAndGroupsDirectPathChecks(t *testing.T) {
	g := model.Graph{
		Nodes: []model.Node{
			{ID: "root", Kind: "container", Name: "Root"},
			{ID: "share", Kind: "share", Name: "Share"},
			{ID: "z-path", Kind: "storage_path", Name: "/mnt/user/test/z"},
			{ID: "a-path", Kind: "storage_path", Name: "/mnt/user/test/a"},
			{ID: "missing-metadata", Kind: "storage_path", Name: "/mnt/test/b"},
		},
		Edges: []model.Edge{
			{From: "root", To: "z-path", Relation: "mounts", Confidence: "observed"},
			{From: "root", To: "a-path", Relation: "mounts", Confidence: "observed"},
			{From: "root", To: "missing-metadata", Relation: "mounts", Confidence: "observed"},
		},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "complete"},
			{Source: "libvirt", Status: "unavailable"},
			{Source: "storage-path-resolution", Status: "complete"},
		},
		Warnings: []string{model.VirtualShareBackingWarning},
	}
	failure, err := Analyze(g, "root", "failure")
	if err != nil || failure.CoverageState != "complete" || len(failure.Findings) != 0 ||
		slices.Contains(failure.Warnings, model.VirtualShareBackingWarning) {
		t.Fatalf("out-of-scope mount prerequisites limited the failure assessment: %+v, %v", failure, err)
	}
	update, err := Analyze(g, "root", "update")
	if err != nil || update.CoverageState != "partial" || len(update.CoverageLimits) != 0 || len(update.Findings) != 2 ||
		!slices.Equal(update.Findings[0].ComponentIDs, []string{"a-path", "z-path"}) ||
		!slices.Equal(update.Findings[1].ComponentIDs, []string{"missing-metadata"}) ||
		!slices.Contains(update.Warnings, model.VirtualShareBackingWarning) {
		t.Fatalf("update did not retain separate reasons and group duplicate path findings: %+v, %v", update, err)
	}
	share, err := Analyze(g, "share", "failure")
	if err != nil || !slices.Contains(share.Warnings, model.VirtualShareBackingWarning) || !slices.Contains(g.Warnings, model.VirtualShareBackingWarning) {
		t.Fatalf("share assessment lost the virtual backing warning or changed the graph: %+v, %v", share, err)
	}
}

func TestDirectPathProofCanScopeStorageCoverageShortages(t *testing.T) {
	for _, tc := range []struct {
		name, resolution, status, reason, state, risk string
		stale                                         bool
	}{
		{"verified despite other unresolved paths", "verified", "partial", "storage_backing_unresolved", "complete", "low", false},
		{"fresh missing path remains a blocker", "missing", "partial", "storage_path_limit", "complete", "high", false},
		{"unchecked path", "", "partial", "storage_path_limit", "partial", "unknown", false},
		{"parser limits could affect local path", "verified", "partial", "mountinfo_partial", "partial", "unknown", false},
		{"stale result", "verified", "partial", "storage_backing_unresolved", "partial", "unknown", true},
		{"unavailable source", "missing", "unavailable", "storage_inventory_unavailable", "partial", "unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const capturedAt = "2026-12-08T09:20:01Z"
			storageCoverage := model.Coverage{Source: "storage-path-resolution", Status: tc.status, Reason: tc.reason, Stale: tc.stale, ObservedAt: capturedAt}
			g := model.Graph{
				Origin: "unraid-host", CollectedAt: capturedAt,
				Nodes: []model.Node{
					{ID: "root", Kind: "container", Name: "Root"},
					{ID: "path", Kind: "storage_path", Name: "/mnt/test/a", Attributes: map[string]string{"storage_resolution": tc.resolution}},
					{ID: "other-path", Kind: "storage_path", Name: "/mnt/test/b", Attributes: map[string]string{"storage_resolution": "verified"}},
				},
				Edges: []model.Edge{
					{From: "root", To: "path", Relation: "mounts", Confidence: "observed"},
					{From: "root", To: "other-path", Relation: "mounts", Confidence: "observed"},
				},
				Coverage: []model.Coverage{
					{Source: "docker", Status: "complete", ObservedAt: capturedAt},
					{Source: "libvirt", Status: "complete"},
					{Source: "unraid-storage", Status: "complete"},
					{Source: "unraid-shares", Status: "complete"},
					storageCoverage,
				},
			}
			report, err := Analyze(g, "root", "update")
			if err != nil || report.CoverageState != tc.state || report.Risk != tc.risk || !slices.Equal(report.Coverage, g.Coverage) {
				t.Fatalf("wrong scoped coverage with direct path proof: %+v, %v", report, err)
			}
			if tc.state == "complete" && len(report.CoverageLimits) != 0 ||
				tc.state == "partial" && !slices.Equal(report.CoverageLimits, []model.Coverage{storageCoverage}) {
				t.Fatalf("path uncertainty did not match source limits: %+v", report)
			}
			path, err := Analyze(g, "path", "path_change")
			if err != nil || path.CoverageState != "partial" || !slices.Equal(path.CoverageLimits, []model.Coverage{storageCoverage}) {
				t.Fatalf("direct proof suppressed coverage for a storage impact assessment: %+v, %v", path, err)
			}
		})
	}
}

func TestGroupedPathChecksRemainBounded(t *testing.T) {
	g := model.Graph{
		Nodes:    []model.Node{{ID: "root", Kind: "container", Name: "Root"}},
		Coverage: []model.Coverage{{Source: "docker", Status: "complete"}, {Source: "storage-path-resolution", Status: "complete"}},
	}
	for i := range maxDetailedImpacts + 1 {
		id := fmt.Sprintf("path:%03d", i)
		g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: "storage_path", Name: "/mnt/user/test/" + id})
		g.Edges = append(g.Edges, model.Edge{From: "root", To: id, Relation: "mounts", Confidence: "observed"})
	}
	report, err := Analyze(g, "root", "update")
	if err != nil || len(report.Findings) != 2 || report.Findings[0].RuleID != "IG-STORAGE-002" ||
		len(report.Findings[0].ComponentIDs) != maxDetailedImpacts || report.Findings[1].RuleID != "IG-COVERAGE-002" {
		t.Fatalf("grouped finding removed the reporting limit or failed to disclose omitted paths: %+v, %v", report, err)
	}
}

func TestCoverageDoesNotCertifyAbsentNativeOrUnclassifiedEvidence(t *testing.T) {
	g := model.Graph{
		Origin: "unraid-host",
		Nodes:  []model.Node{{ID: "root", Kind: "network", Name: "Root"}, {ID: "child", Kind: "container", Name: "Child"}},
		Edges:  []model.Edge{{From: "child", To: "root", Relation: "custom", Confidence: "observed"}},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "complete"},
		},
	}
	report, err := Analyze(g, "root", "network_change")
	if err != nil || report.CoverageState != "partial" || len(report.CoverageLimits) != 1 || report.CoverageLimits[0].Source != "libvirt" {
		t.Fatalf("absent native source was not surfaced: %+v, %v", report, err)
	}
	g.Coverage = append(g.Coverage, model.Coverage{Source: "libvirt", Status: "complete"})
	report, err = Analyze(g, "root", "network_change")
	if err != nil || report.CoverageState != "partial" || len(report.CoverageLimits) != 0 || report.Risk != "unknown" {
		t.Fatalf("unclassified relation concealed uncertainty: %+v, %v", report, err)
	}
}

func TestOptionalNativeStatusDoesNotChangeDependencyCoverage(t *testing.T) {
	for _, kind := range []string{"container", "service"} {
		t.Run(kind, func(t *testing.T) {
			g := model.Graph{Origin: "unraid-host", Nodes: []model.Node{{ID: "root", Kind: kind, Name: "Root"}},
				Coverage: []model.Coverage{{Source: "docker", Status: "complete"}}}
			baseline, err := Analyze(g, "root", "failure")
			if err != nil || baseline.CoverageState != "complete" {
				t.Fatalf("baseline scope was not complete: %+v, %v", baseline, err)
			}
			for _, status := range []string{"complete", "partial", "unavailable"} {
				g.Coverage = append(g.Coverage[:1], model.Coverage{Source: "unraid-api", Status: status})
				report, err := Analyze(g, "root", "failure")
				if err != nil || report.CoverageState != baseline.CoverageState || report.Risk != baseline.Risk ||
					len(report.CoverageLimits) != 0 || len(report.Findings) != 0 || !slices.Equal(report.Coverage, g.Coverage) ||
					!slices.Equal(report.RelevantCoverage, baseline.RelevantCoverage) {
					t.Fatalf("optional native status %s changed dependency or lost global coverage: %+v, %v", status, report, err)
				}
			}
		})
	}
}
