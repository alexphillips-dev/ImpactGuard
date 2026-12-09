package analysis

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestScenarioMechanismsAndScope(t *testing.T) {
	g := fixture()
	g.Coverage = []model.Coverage{{Source: "test", Status: "complete"}}
	g.Nodes = append(g.Nodes, model.Node{ID: "network-attachment", Kind: "container", Name: "attachment"})
	ev := []model.Evidence{{Source: "test", Detail: "explicit observed network attachment in test"}}
	g.Edges = append(g.Edges, model.Edge{From: "network-attachment", To: "pool", Relation: "attached_to", Confidence: "observed", Evidence: ev})
	failed, err := Analyze(g, "pool", "failure")
	if err != nil {
		t.Fatal(err)
	}
	moved, err := Analyze(g, "pool", "path_change")
	if err != nil {
		t.Fatal(err)
	}
	if failed.Assessment.Mechanism != "availability_loss" || moved.Assessment.Mechanism != "storage_path_change" {
		t.Fatalf("scenario explanations did not vary: %v %v", failed.Assessment, moved.Assessment)
	}
	if failed.ObservedCount != 3 || moved.ObservedCount != 2 || len(moved.Findings) == 0 {
		t.Fatalf("scenario exclusions or manual checks missing: failure observed %d, path change observed %d, findings %v",
			failed.ObservedCount, moved.ObservedCount, moved.Findings)
	}
	if moved.Impacts[0].Mechanism != "storage_access" || moved.Impacts[1].Mechanism != "downstream_dependency" ||
		moved.Impacts[2].Classification != "inferred" || moved.Impacts[2].Assumption == "" {
		t.Fatalf("unexpected paths: %+v", moved.Impacts)
	}
}

func TestDesiredNetworkAssignmentAndBackupLinksDoNotPropagate(t *testing.T) {
	g := model.Graph{
		Nodes: []model.Node{
			{ID: "a", Name: "A", Kind: "container"},
			{ID: "b", Name: "B", Kind: "container"},
			{ID: "n", Name: "Network", Kind: "network"},
			{ID: "backup", Name: "Backup", Kind: "backup"},
		},
		Coverage: []model.Coverage{{Source: "docker", Status: "complete"}},
	}
	ev := []model.Evidence{{Source: "docker inspect", Detail: "configured; not active"}}
	g.Edges = []model.Edge{
		{From: "a", To: "n", Relation: "configured_for", Confidence: "observed", Evidence: ev},
		{From: "b", To: "n", Relation: "attached_to", Confidence: "observed", Evidence: ev},
		{From: "a", To: "backup", Relation: "protected_by", Confidence: "observed", Evidence: ev},
	}
	report, err := Analyze(g, "n", "network_change")
	if err != nil {
		t.Fatal(err)
	}
	if report.ObservedCount != 1 || report.Impacts[0].ID != "b" || countRule(report, "IG-NETWORK-001") != 1 {
		t.Fatalf("wrong impact or preflight classification: %+v", report)
	}
	report, err = Analyze(g, "backup", "failure")
	if err != nil || report.ObservedCount != 0 || report.InferredCount != 0 {
		t.Fatalf("backup association propagated into an outage: %+v, %v", report, err)
	}
}

func TestUnclassifiedAndIncompleteDoNotReportKnownLowRisk(t *testing.T) {
	g := fixture()
	g.Edges = append(g.Edges, model.Edge{From: "db", To: "other", Relation: "same_author", Confidence: "observed",
		Evidence: []model.Evidence{{Source: "fixture", Detail: "invented custom relation"}}})
	g.Coverage = []model.Coverage{{Source: "docker", Status: "partial", Stale: true}}
	report, err := Analyze(g, "other", "failure")
	if err != nil || report.Risk != "unknown" || report.ObservedCount != 0 || countRule(report, "IG-COVERAGE-001") != 1 ||
		!slices.ContainsFunc(report.Warnings, func(warning string) bool { return strings.Contains(warning, "relationship types") }) {
		t.Fatalf("incomplete or unsupported evidence improperly scored: %+v, %v", report, err)
	}
}

func TestPossibleShareBackingKeepsPoolRiskUnknown(t *testing.T) {
	g := model.Graph{
		Nodes: []model.Node{
			{ID: "pool", Kind: "pool", Name: "cache"},
			{ID: "path", Kind: "storage_path", Name: "/mnt/user/appdata/example", Attributes: map[string]string{"storage_resolution": "virtual_share"}},
			{ID: "container", Kind: "container", Name: "example"},
		},
		Edges: []model.Edge{
			{From: "path", To: "pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "container", To: "path", Relation: "mounts", Confidence: "observed"},
		},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "complete"},
			{Source: "libvirt", Status: "unavailable", Reason: "vm_manager_disabled"},
			{Source: "unraid-storage", Status: "complete"},
			{Source: "storage-path-resolution", Status: "partial", Reason: "mountinfo_partial"},
		},
	}
	report, err := Analyze(g, "pool", "failure")
	if err != nil || report.ObservedCount != 0 || report.InferredCount != 2 || report.CoverageState != "partial" || report.Risk != "unknown" ||
		countRule(report, "IG-STORAGE-002") != 1 {
		t.Fatalf("possible backing must preserve uncertainty: %+v, %v", report, err)
	}
}

func TestStoragePreflightUsesKnownResolutionAndScope(t *testing.T) {
	g := fixture()
	g.Nodes = append(g.Nodes,
		model.Node{ID: "disk-path", Name: "/mnt/fast/domains/example.img", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "missing"}},
		model.Node{ID: "virtual-path", Name: "/mnt/user/domains/example.img", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "virtual_share"}},
		model.Node{ID: "unrelated-path", Name: "/mnt/fast/unused", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "missing"}},
		model.Node{ID: "vm", Name: "Guest", Kind: "vm"})
	ev := []model.Evidence{{Source: "libvirt", Detail: "disk source"}}
	g.Edges = append(g.Edges,
		model.Edge{From: "vm", To: "disk-path", Relation: "disk_on", Confidence: "observed", Evidence: ev},
		model.Edge{From: "vm", To: "virtual-path", Relation: "disk_on", Confidence: "observed", Evidence: ev})
	g.Coverage = []model.Coverage{
		{Source: "storage-path-resolution", Status: "partial", ObservedAt: "2026-12-07T19:00:00Z"},
		{Source: "libvirt", Status: "complete", ObservedAt: "2026-12-07T19:00:00Z"},
	}
	report, err := Analyze(g, "vm", "migration")
	if err != nil {
		t.Fatal(err)
	}
	if countRule(report, "IG-STORAGE-001") != 1 || countRule(report, "IG-STORAGE-002") != 1 ||
		countRule(report, "IG-RECOVERY-001") != 1 || report.Risk != "high" || report.Findings[0].ComponentIDs[0] != "disk-path" {
		t.Fatalf("preflight missed known missing/virtual paths or included unrelated storage: %+v", report.Findings)
	}
	g.Coverage[0].Stale = true
	report, err = Analyze(g, "vm", "migration")
	if err != nil || countRule(report, "IG-STORAGE-001") != 0 || countRule(report, "IG-STORAGE-002") != 2 || report.Risk != "unknown" {
		t.Fatalf("stale path promoted to blocker: %+v, %v", report, err)
	}
}

func TestSavedVMDiskIsMaintenanceContext(t *testing.T) {
	g := model.Graph{
		Nodes: []model.Node{
			{ID: "guest", Kind: "vm", Name: "Guest"},
			{ID: "next", Kind: "storage_path", Name: "/mnt/fixture/next.img", Attributes: map[string]string{"storage_resolution": "missing"}},
		},
		Edges: []model.Edge{{
			From: "guest", To: "next", Relation: "configured_for", Confidence: "observed",
			Evidence: []model.Evidence{{Source: "libvirt domain XML", Detail: "Local file disk source for vda in the saved definition."}},
		}},
		Coverage: []model.Coverage{
			{Source: "libvirt", Status: "complete"},
			{Source: "storage-path-resolution", Status: "complete"},
		},
	}
	report, err := Analyze(g, "guest", "migration")
	if err != nil || countRule(report, "IG-STORAGE-001") != 1 {
		t.Fatalf("saved disk missing from guest preflight: %+v, %v", report.Findings, err)
	}
	report, err = Analyze(g, "next", "failure")
	if err != nil || report.ObservedCount != 0 || report.InferredCount != 0 {
		t.Fatalf("saved disk propagated as an active outage: %+v, %v", report.Impacts, err)
	}
	g.Coverage[0].Stale = true
	report, err = Analyze(g, "guest", "migration")
	if err != nil || countRule(report, "IG-STORAGE-001") != 0 || report.CoverageState != "unknown" {
		t.Fatalf("retained saved definition produced a current blocker: %+v, %v", report, err)
	}
}

func TestPreflightQualifiesMissingPathFromRetainedVMRuntimeDefinition(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	const when = "2026-12-09T11:59:00Z"
	for _, retained := range []bool{false, true} {
		g := model.Graph{Origin: "unraid-host", CollectedAt: when,
			Nodes: []model.Node{
				{ID: "vm", Kind: "vm", Name: "Guest"},
				{ID: "path", Kind: "storage_path", Name: "/mnt/fixture/domains/guest.img", Attributes: map[string]string{"storage_resolution": "missing"}},
			},
			Edges: []model.Edge{{From: "vm", To: "path", Relation: "disk_on", Confidence: "observed",
				Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource, Detail: "Local file disk source for vda" + model.VMCurrentDefinitionSuffix, ObservedAt: when}}}},
			Coverage: []model.Coverage{
				{Source: "libvirt", Status: "complete", ObservedAt: when, Stale: retained},
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: when},
			},
		}
		vm, err := AnalyzeAt(g, "vm", "migration", now)
		if err != nil || (countRule(vm, "IG-STORAGE-001") == 1) != !retained || (countRule(vm, "IG-STORAGE-002") == 1) != retained {
			t.Fatalf("retained=%v: stale VM mapping asserted or hid the known storage finding: %+v, %v", retained, vm, err)
		}
		path, err := AnalyzeAt(g, "path", "failure", now)
		if err != nil || countRule(path, "IG-STORAGE-001") != 1 {
			t.Fatalf("retained=%v: path report lost the independent current storage finding: %+v, %v", retained, path, err)
		}
	}
}

func TestPreflightAgesCaptureAndSourceIndependently(t *testing.T) {
	now := time.Date(2026, 12, 8, 17, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                              string
		captureAge, storageAge, dockerAge time.Duration
		wantStorage, wantDocker           bool
		wantCurrentAtCapture              bool
		agedSource                        string
	}{
		{name: "recent observations", captureAge: time.Minute, wantStorage: true, wantDocker: true, wantCurrentAtCapture: true},
		{name: "old generation", captureAge: 48 * time.Hour, storageAge: 48 * time.Hour, dockerAge: 48 * time.Hour,
			wantCurrentAtCapture: true, agedSource: "storage-path-resolution"},
		{name: "fresh generation with old storage", captureAge: time.Minute, storageAge: time.Hour, wantDocker: true, agedSource: "storage-path-resolution"},
		{name: "storage at cutoff", captureAge: time.Minute, storageAge: CaptureStaleAfter, wantDocker: true, agedSource: "storage-path-resolution"},
		{name: "storage inside cutoff", captureAge: time.Minute, storageAge: CaptureStaleAfter - time.Nanosecond, wantStorage: true, wantDocker: true},
		{name: "storage observation later than request", captureAge: time.Minute, storageAge: -time.Second, wantDocker: true, agedSource: "storage-path-resolution"},
		{name: "fresh generation with old Docker", captureAge: time.Minute, dockerAge: time.Hour, agedSource: "docker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := fixture()
			g.Origin = "unraid-host"
			g.CollectedAt = now.Add(-tc.captureAge).Format(time.RFC3339Nano)
			g.Coverage = []model.Coverage{
				{Source: "docker", Status: "complete", ObservedAt: now.Add(-tc.dockerAge).Format(time.RFC3339Nano)},
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: now.Add(-tc.storageAge).Format(time.RFC3339Nano)},
			}
			g.Nodes[1].Attributes = map[string]string{"ports_configured": `{"80/tcp":[{"HostIP":"192.0.2.1","HostPort":"8080"}]}`}
			g.Nodes[2].Attributes = map[string]string{"state": "running", "ports_live": `{"80/tcp":[{"HostIP":"0.0.0.0","HostPort":"8080"}]}`}
			g.Nodes = append(g.Nodes, model.Node{ID: "missing", Kind: "storage_path", Name: "/mnt/fixture/data",
				Attributes: map[string]string{"storage_resolution": "missing"}})
			g.Edges = append(g.Edges, model.Edge{From: "db", To: "missing", Relation: "mounts", Confidence: "observed"})
			report, err := AnalyzeAt(g, "db", "update", now)
			if err != nil {
				t.Fatal(err)
			}
			if (countRule(report, "IG-STORAGE-001") == 1) != tc.wantStorage ||
				(countRule(report, "IG-NETWORK-002") == 1) != tc.wantDocker || report.ObservedCount != 1 {
				t.Fatalf("incorrect preflight or lost captured relationship: %+v", report)
			}
			if !slices.Equal(report.Coverage, g.Coverage) {
				t.Fatalf("analysis modified captured coverage: %+v", report.Coverage)
			}
			if tc.agedSource != "" && !slices.ContainsFunc(report.CoverageLimits, func(row model.Coverage) bool {
				return row.Source == tc.agedSource && row.Stale && row.ObservedAt != ""
			}) {
				t.Fatalf("aged source did not retain its observation in the coverage limits: %+v", report.CoverageLimits)
			}
			if tc.wantCurrentAtCapture {
				historical, err := Analyze(g, "db", "update")
				if err != nil || historical.CoverageState != "complete" || countRule(historical, "IG-STORAGE-001") != 1 {
					t.Fatalf("historical assessment lost capture-time findings: %+v, %v", historical, err)
				}
			}
		})
	}
}

func TestPortsRequireActiveSameHostOverlap(t *testing.T) {
	g := fixture()
	g.Coverage = []model.Coverage{{Source: "docker", Status: "complete"}}
	for i := range g.Nodes {
		switch g.Nodes[i].ID {
		case "db":
			g.Nodes[i].Attributes = map[string]string{"ports_configured": `{"80/tcp":[{"HostIP":"192.0.2.1","HostPort":"8080"}], "53/udp":[{"HostIP":"2001:db8::1","HostPort":"5353"}]}`}
		case "web":
			g.Nodes[i].Attributes = map[string]string{"state": "running", "ports_live": `{"80/tcp":[{"HostIP":"0.0.0.0","HostPort":"8080"}]}`}
		case "other":
			g.Nodes[i].Attributes = map[string]string{"state": "running", "ports_live": `{"80/tcp":[{"HostIP":"192.0.2.2","HostPort":"8080"},{"HostIP":"::","HostPort":"8080"},{"HostIP":"","HostPort":"8080"}],"80/udp":[{"HostIP":"192.0.2.1","HostPort":"8080"}]}`}
		}
	}
	report, err := Analyze(g, "db", "update")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 1 || report.Findings[0].RuleID != "IG-NETWORK-002" || report.Findings[0].ComponentIDs[1] != "web" {
		t.Fatalf("expected only active matching binding: %+v", report.Findings)
	}
	g.Coverage[0].Stale = true
	report, err = Analyze(g, "db", "update")
	if err != nil || countRule(report, "IG-NETWORK-002") != 0 {
		t.Fatalf("stale binding generated asserted overlap: %+v, %v", report.Findings, err)
	}
}

func TestDefaultDockerBindWarnsWithoutAssertingOverlap(t *testing.T) {
	g := fixture()
	g.Coverage = []model.Coverage{{Source: "docker", Status: "complete"}}
	for i := range g.Nodes {
		switch g.Nodes[i].ID {
		case "db":
			g.Nodes[i].Attributes = map[string]string{"ports_configured": `{"80/tcp":[{"HostIp":"","HostPort":"8080"}]}`}
		case "web":
			g.Nodes[i].Attributes = map[string]string{"state": "running", "ports_live": `{"80/tcp":[{"HostIP":"::1","HostPort":"8080"}]}`}
		case "other":
			g.Nodes[i].Attributes = map[string]string{"state": "running", "ports_live": `{"80/udp":[{"HostIP":"::1","HostPort":"8080"}],"80/tcp":[{"HostIP":"","HostPort":"8080"}]}`}
		}
	}
	report, err := Analyze(g, "db", "update")
	if err != nil || len(report.Findings) != 1 || report.Findings[0].RuleID != "IG-NETWORK-002" ||
		report.Findings[0].ComponentIDs[1] != "web" || report.Findings[0].CheckStatus != "unknown" {
		t.Fatalf("default address did not produce only a possible overlap: %+v, %v", report.Findings, err)
	}
}

func TestOlderSavedVMNICIsNotAnActiveImpact(t *testing.T) {
	g := model.Graph{
		Nodes: []model.Node{
			{ID: "guest", Kind: "vm", Name: "Guest", Attributes: map[string]string{"state": "shut off"}},
			{ID: "bridge", Kind: "network", Name: "Bridge", Attributes: map[string]string{"manager": "libvirt"}},
		},
		Edges: []model.Edge{{From: "guest", To: "bridge", Relation: "attached_to", Confidence: "observed",
			Evidence: []model.Evidence{{Source: "libvirt domain XML", Detail: "Configured host bridge in the saved definition."}}}},
		Coverage: []model.Coverage{{Source: "libvirt", Status: "complete"}},
	}
	report, err := Analyze(g, "bridge", "network_change")
	if err != nil || report.ObservedCount != 0 || countRule(report, "IG-NETWORK-001") != 1 {
		t.Fatalf("legacy saved network appeared as active or lost its configuration finding: %+v, %v", report, err)
	}
	g.Nodes[0].Attributes["state"] = "running"
	g.Edges[0].Evidence[0].Detail = "Configured host bridge in the current definition."
	report, err = Analyze(g, "bridge", "network_change")
	if err != nil || report.ObservedCount != 1 || countRule(report, "IG-NETWORK-001") != 0 {
		t.Fatalf("active VM network impact was lost: %+v, %v", report, err)
	}
}

func TestLargeImpactRetainsCountsAndBoundsDetails(t *testing.T) {
	const dependents = 1200
	graph := model.Graph{Nodes: []model.Node{{ID: "root", Name: "root", Kind: "service"}}}
	parent := "root"
	for i := 1; i <= dependents; i++ {
		id := fmt.Sprintf("service:%04d", i)
		graph.Nodes = append(graph.Nodes, model.Node{ID: id, Name: id, Kind: "service"})
		graph.Edges = append(graph.Edges, model.Edge{From: id, To: parent, Relation: "requires", Confidence: "observed",
			Evidence: []model.Evidence{{Source: "test", Detail: "configuration " + id}}})
		parent = id
	}
	first, err := Analyze(graph, "root", "failure")
	if err != nil {
		t.Fatal(err)
	}
	if first.ObservedCount != dependents || len(first.Impacts) != maxDetailedImpacts || !first.DetailsLimited {
		t.Fatalf("large graph count or size mismatch: observed %d, details %d", first.ObservedCount, len(first.Impacts))
	}
	item := first.Impacts[maxDetailedPathNodes+1]
	if !item.PathTruncated || !item.EvidenceTruncated || item.Path[len(item.Path)-1] != "root" ||
		len(item.Path) != maxDetailedPathNodes || len(item.Evidence) != maxEvidencePerImpact {
		t.Fatalf("abbreviated path lost selected prerequisite or truncation state: %+v", item)
	}
	if len(item.Hops) != maxDetailedPathNodes-2 {
		t.Fatalf("truncation must omit the hidden connection to the selected component: %+v", item.Hops)
	}
	for i, hop := range item.Hops {
		if hop.From != item.Path[i] || hop.To != item.Path[i+1] {
			t.Fatalf("hop %d does not match the visible path: %+v", i, hop)
		}
	}
	full := first.Impacts[maxDetailedPathNodes-2]
	if full.PathTruncated || len(full.Hops) != maxDetailedPathNodes-1 || full.Hops[len(full.Hops)-1].To != "root" {
		t.Fatalf("exactly bounded complete path must retain its final hop: %+v", full)
	}
	slices.Reverse(graph.Edges)
	slices.Reverse(graph.Nodes)
	second, err := Analyze(graph, "root", "failure")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(second)
	if string(a) != string(b) {
		t.Fatal("reordered graph changed deterministic report")
	}
}

func countRule(report Report, rule string) int {
	count := 0
	for _, finding := range report.Findings {
		if finding.RuleID == rule {
			count++
		}
	}
	return count
}
