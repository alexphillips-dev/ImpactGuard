package diagnostics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const privacyDigest = "a871ee17d108691520ba426aecf58d12c8d0de54042988e42d0f711ccc7156bc"

func diagnosticFixture(tenant string, now time.Time) (model.Graph, Native) {
	collected := now.Add(-4 * time.Minute).Format(time.RFC3339Nano)
	observed := now.Add(-27 * time.Minute).Format(time.RFC3339Nano)
	name := "ig-export-secret-" + tenant
	address := "192.0.2.237"
	path := "/mnt/ig-export-secret-" + tenant + "/private data"
	secretURL := "https://user:password@" + name + ".example/" + address + "?token=fixture-only"
	hostID := "9d61e108-3ca1-4577-aa0c-5f2dc1718159"
	hostMAC := "02:11:22:33:44:55"
	g := model.Graph{
		SchemaVersion: "1.0",
		Origin:        name,
		CollectedAt:   collected,
		Nodes: []model.Node{
			{ID: privacyDigest, Name: name + "<img src=" + secretURL + ">", Kind: "container", Criticality: "high", Attributes: map[string]string{
				"state": "running", "image": "registry." + name + ".example/" + name, "image_id": privacyDigest,
				"network_mode": secretURL, "address": address, "mac": hostMAC, "unknown_attribute_" + name: hostID,
				"ports_live": "{\"8080/tcp\":[{\"HostIP\":\"" + address + "\",\"HostPort\":\"47341\"}]}",
			}},
			{ID: hostID, Name: path, Kind: "storage_path", Attributes: map[string]string{
				"mount_type": "bind", "storage_resolution": "virtual_share", "mount_point": path,
			}},
			{ID: "pool:" + name, Name: secretURL, Kind: "pool", Attributes: map[string]string{
				"filesystem": "zfs", "mount_state": "mounted", "mount_point": path, "serial": hostID,
			}},
			{ID: "resource:" + name, Name: hostMAC, Kind: name, Attributes: map[string]string{
				"filesystem": name, "mount_type": path, "storage_resolution": secretURL,
			}},
		},
		Edges: []model.Edge{
			{From: privacyDigest, To: hostID, Relation: "mounts", Confidence: "observed", Evidence: []model.Evidence{
				{Source: "docker inspect", Detail: path + secretURL, ObservedAt: observed},
				{Source: name, Detail: privacyDigest},
			}},
			{From: "resource:" + name, To: "pool:" + name, Relation: name, Confidence: "inferred", Evidence: []model.Evidence{
				{Source: name, Detail: hostID + hostMAC, ObservedAt: observed},
			}},
		},
		Coverage: []model.Coverage{
			{Source: "docker", Status: "partial", Detail: path + secretURL, ObservedAt: observed, Stale: true},
			{Source: name, Status: "unavailable", Detail: hostID},
		},
		Warnings: []string{"failure for " + name + " (/boot/config/plugins/private/secret.key)", secretURL},
	}
	n := Native{
		RuntimeState: name, SnapshotState: "available", PluginVersion: secretURL, UnraidVersion: name,
		CaptureJournalState: "available", HistoryState: "available", HistorySnapshots: 3, HistoryUnavailable: 1,
		Captures: []Capture{{
			At: now.Add(-10 * time.Minute), DurationMS: 1234, Outcome: name, HistoryOutcome: secretURL,
			Sources: []CaptureSource{{Source: "docker", Outcome: name, DurationMS: 234}, {Source: path, Outcome: name, DurationMS: 321}},
		}},
	}
	return g, n
}

func diagnosticJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func diagnosticObject(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		t.Fatalf("diagnostic section is not a JSON object: %s (%v)", raw, err)
	}
	return object
}

func TestSupportBundleUsesNamedSectionsAndAllowlistedFacts(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 41, 23, 654321000, time.UTC)
	g, n := diagnosticFixture("first", now)
	graphBefore := diagnosticJSON(t, g)
	nativeBefore := diagnosticJSON(t, n)
	raw := diagnosticJSON(t, Build(g, &n, len(graphBefore), now))
	bundle := diagnosticObject(t, raw)
	if string(bundle["kind"]) != "\"impactguard-diagnostics\"" ||
		string(bundle["schema_version"]) != "\"2.0\"" || string(bundle["sanitized"]) != "true" {
		t.Fatalf("unexpected diagnostic format: %s", raw)
	}
	for _, key := range []string{"environment", "snapshot", "coverage", "inventory", "inventory_detail", "discovery", "history"} {
		if len(bundle[key]) == 0 || string(bundle[key]) == "null" {
			t.Errorf("required diagnostic section %q is missing or null", key)
		}
	}
	for _, match := range []string{
		"ig-export-secret", "user:password", "192.0.2.237", "02:11:22:33:44:55", "47341",
		"/mnt/", ".example/", "/boot/config", "fixture-only", "9d61e108-3ca1-4577-aa0c-5f2dc1718159",
		privacyDigest, "snapshot_id", "request_id", g.CollectedAt, g.Coverage[0].ObservedAt, n.Captures[0].At.Format(time.RFC3339Nano),
	} {
		if bytes.Contains(raw, []byte(match)) {
			t.Errorf("sanitized support bundle retained forbidden value or field %q", match)
		}
	}
	for _, sc := range []struct {
		name    string
		snippet []string
	}{
		{"coverage", []string{"\"docker\"", "\"partial\"", "\"stale\":true"}},
		{"inventory", []string{"\"container\"", "\"storage_path\"", "\"zfs\"", "\"virtual_share\"", "\"observed\"", "\"inferred\""}},
	} {
		for _, snippet := range sc.snippet {
			if !bytes.Contains(bundle[sc.name], []byte(snippet)) {
				t.Errorf("%s omitted the allowlisted diagnostic fact %s: %s", sc.name, snippet, bundle[sc.name])
			}
		}
	}
	if !bytes.Equal(graphBefore, diagnosticJSON(t, g)) || !bytes.Equal(nativeBefore, diagnosticJSON(t, n)) {
		t.Fatal("diagnostics mutated the source graph or native capture")
	}
}

func TestSupportBundleCannotIdentifyEquivalentPrivateSourcesOrExactClocks(t *testing.T) {
	firstTime := time.Date(2026, 11, 10, 9, 41, 23, 654321000, time.UTC)
	secondTime := firstTime.Add(5*time.Hour + 17*time.Second)
	first, firstNative := diagnosticFixture("first", firstTime)
	second, secondNative := diagnosticFixture("other", secondTime)
	// Hold the supplied wire size constant so only the private values and exact clocks differ.
	firstJSON := diagnosticJSON(t, Build(first, &firstNative, 4096, firstTime))
	secondJSON := diagnosticJSON(t, Build(second, &secondNative, 4096, secondTime))
	if !bytes.Equal(firstJSON, secondJSON) {
		t.Fatalf("equivalent diagnostic facts gained a private-source or clock identifier:\n%s\n%s", firstJSON, secondJSON)
	}
}

func TestSupportBundleBucketsEvidenceFreshnessAndCaptureTimings(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 41, 23, 654321000, time.UTC)
	g, n := diagnosticFixture("timing", now)
	n.PluginVersion = "2026.12.07.01"
	n.UnraidVersion = "7.4.1"
	n.RuntimeState = "ready"
	n.Captures[0].Outcome = "partial"
	n.Captures[0].HistoryOutcome = "saved"
	n.Captures[0].Sources[0].Outcome = "unavailable"
	bundle := Build(g, &n, 4096, now)
	if bundle.Environment.PluginVersion != n.PluginVersion || bundle.Environment.UnraidVersion != n.UnraidVersion ||
		bundle.Environment.Mode != "unraid" || bundle.Snapshot.State != "available" || bundle.Snapshot.Age != "1m_to_15m" ||
		bundle.Snapshot.Size != "under_64kib" || bundle.Snapshot.Freshness != "stale" || bundle.Snapshot.CaptureFreshness != "fresh" || bundle.Snapshot.WarningCount != 2 {
		t.Fatalf("environment or snapshot diagnostics lost useful aggregate facts: %+v %+v", bundle.Environment, bundle.Snapshot)
	}
	wantCoverage := Coverage{Source: "docker", Status: "partial", Stale: true, Age: "15m_to_1h", Count: 1,
		ReasonCounts: map[string]int{"not_reported": 1}, SourceFindings: map[string]int{}}
	if len(bundle.Coverage) != 2 || !reflect.DeepEqual(bundle.Coverage[0], wantCoverage) {
		t.Fatalf("retained Docker coverage was not reported accurately: %+v", bundle.Coverage)
	}
	if i := bundle.Inventory; i.NodeCount != 4 || i.EdgeCount != 2 || i.ResourceKinds["other"] != 1 ||
		i.Relations["other"] != 1 || i.EvidenceSources["docker"] != 1 || i.EvidenceSources["other"] != 2 ||
		i.EvidenceAge["15m_to_1h"] != 2 || i.Quality.MissingEvidenceTimes != 1 || i.Quality.UnknownRelations != 1 ||
		i.MountType["bind"] != 1 || i.StorageResolution["virtual_share"] != 1 {
		t.Fatalf("inventory diagnostics lost useful aggregate facts: %+v", i)
	}
	if bundle.History.State != "available" || bundle.History.Snapshots != 3 || bundle.History.Unavailable != 1 ||
		bundle.Discovery.RuntimeState != "ready" || len(bundle.Discovery.Attempts) != 1 {
		t.Fatalf("history or discovery diagnostics lost useful aggregate facts: %+v %+v", bundle.History, bundle.Discovery)
	}
	attempt := bundle.Discovery.Attempts[0]
	if attempt.Age != "1m_to_15m" || attempt.Duration != "1s_to_5s" || attempt.Outcome != "partial" ||
		attempt.HistoryOutcome != "saved" || len(attempt.Sources) != 1 ||
		attempt.Sources[0] != (SourceStep{Source: "docker", Duration: "100ms_to_1s", Outcome: "unavailable"}) {
		t.Fatalf("attempt lost a troubleshooting outcome or retained unsafe source: %+v", attempt)
	}

	n.SnapshotState = "ig-export-secret-unrecognized-snapshot"
	n.CaptureJournalState = "ig-export-secret-unrecognized-journal"
	n.HistoryState = "ig-export-secret-unrecognized-history"
	rejected := Build(g, &n, 4096, now)
	if rejected.Snapshot.State != "unknown" || rejected.Snapshot.Freshness != "unknown" || rejected.Inventory.NodeCount != 0 ||
		len(rejected.Coverage) != 0 || len(rejected.Discovery.Attempts) != 0 ||
		rejected.History.State != "unknown" || rejected.History.Snapshots != 0 {
		t.Fatalf("untrusted native metadata unexpectedly authorized diagnostic projection: %+v", rejected)
	}
}

func TestSupportBundleReportsFreshPartialCaptureAndClosedReasons(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	g, n := diagnosticFixture("reasons", now)
	g.Coverage = []model.Coverage{
		{Source: "libvirt", Status: "unavailable", Reason: "vm_manager_disabled"},
		{Source: "docker", Status: "complete", Reason: "ig-export-secret-raw-reason"},
		{Source: "storage-path-resolution", Status: "partial", Reason: "mountinfo_partial"},
		{Source: "storage-path-resolution", Status: "partial", Reason: "storage_path_limit"},
	}
	n.Captures[0].Sources = []CaptureSource{
		{Source: "libvirt", Outcome: "unavailable", Reason: "vm_manager_disabled"},
		{Source: "docker", Outcome: "failed", Reason: "ig-export-secret-raw-reason"},
	}
	bundle := Build(g, &n, 4096, now)
	if bundle.Snapshot.Freshness != "fresh" || bundle.Snapshot.CaptureFreshness != "fresh" || bundle.Snapshot.CoverageState != "partial" {
		t.Fatalf("freshness and collection completeness were conflated: %+v", bundle.Snapshot)
	}
	if rows := bundle.Coverage; len(rows) != 3 || rows[0].Reason != "" || rows[1].Reason != "vm_manager_disabled" || rows[2].Reason != "multiple" || rows[2].Count != 2 {
		t.Fatalf("sanitized reasons were omitted or incorrectly grouped: %+v", rows)
	}
	if reasons := bundle.Coverage[2].ReasonCounts; !reflect.DeepEqual(reasons, map[string]int{"mountinfo_partial": 1, "storage_path_limit": 1}) {
		t.Fatalf("distinct known reasons were lost in the grouped summary: %+v", reasons)
	}
	if steps := bundle.Discovery.Attempts[0].Sources; len(steps) != 2 || steps[0].Reason != "vm_manager_disabled" || steps[1].Reason != "" {
		t.Fatalf("attempt reason was omitted or unsafe: %+v", steps)
	}
	if bytes.Contains(diagnosticJSON(t, bundle), []byte("ig-export-secret")) {
		t.Fatal("sanitized bundle contains a raw category")
	}
}

func TestRecognizedCoverageAndWarningCategoriesRequireExactInputs(t *testing.T) {
	const settings = "Docker engine storage settings were unavailable or invalid."
	const partial = "The native Unraid API status query was incomplete."
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	g, n := diagnosticFixture("legacy-details", now)
	g.Coverage = []model.Coverage{
		{Source: "unraid-api", Status: "partial", Detail: partial},
		{Source: "docker-engine", Status: "unavailable", Detail: settings},
		{Source: "docker-engine", Status: "unavailable", Detail: settings + " private details"},
		{Source: "docker", Status: "partial", Detail: settings},
	}
	g.Warnings = []string{
		model.VirtualShareBackingWarning, "3 Docker inventory entries could not be inspected within the capture limits.",
		"private details",
	}
	bundle := Build(g, &n, 4096, now)
	if !reflect.DeepEqual(bundle.Snapshot.WarningTypes, map[string]int{
		"virtual_share_backing": 1, "docker_inspection_omissions": 1, "other": 1,
	}) {
		t.Fatalf("warning categories were not recognized: %+v", bundle.Snapshot)
	}
	if !reflect.DeepEqual(bundle.Coverage[1].SourceFindings, map[string]int{"docker_storage_settings_unavailable": 1}) ||
		!reflect.DeepEqual(bundle.Coverage[2].SourceFindings, map[string]int{"api_status_partial": 1}) ||
		len(bundle.Coverage[0].SourceFindings) != 0 {
		t.Fatalf("fixed collector findings were misclassified: %+v", bundle.Coverage)
	}
	raw := diagnosticJSON(t, bundle)
	for _, value := range []string{settings, partial, "private details"} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatalf("raw diagnostic detail escaped projection: %q", value)
		}
	}
}

func TestSupportBundleBoundsRepeatedWarnings(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	g, n := diagnosticFixture("warning-limit", now)
	g.Warnings = make([]string, maxDiagnosticCount+1)
	bundle := Build(g, &n, 4096, now)
	if bundle.Snapshot.WarningCount != maxDiagnosticCount || bundle.Snapshot.WarningTypes["other"] != maxDiagnosticCount {
		t.Fatalf("warning counts exceeded the diagnostic contract: %+v", bundle.Snapshot)
	}
}

func TestSupportBundleCountsOnlyApprovedUnresolvedStorageReasons(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	g, n := diagnosticFixture("storage-reasons", now)
	g.Nodes = append(g.Nodes,
		model.Node{ID: "outside", Name: "/outside/private-source", Kind: "storage_path", Attributes: map[string]string{
			"storage_resolution": "unresolved", model.StorageUnresolvedReasonAttribute: model.StorageOutsideManaged,
		}},
		model.Node{ID: "raw", Name: "/mnt/tenant/private", Kind: "storage_path", Attributes: map[string]string{
			"storage_resolution": "unresolved", model.StorageUnresolvedReasonAttribute: "EXAMPLE_PRIVATE_REASON",
		}},
		model.Node{ID: "legacy", Name: "/mnt/legacy/private", Kind: "storage_path", Attributes: map[string]string{
			"storage_resolution": "unresolved",
		}},
		model.Node{ID: "verified", Name: "/mnt/proven/private", Kind: "storage_path", Attributes: map[string]string{
			"storage_resolution": "verified", model.StorageUnresolvedReasonAttribute: model.StorageSymlink,
		}},
	)
	bundle := Build(g, &n, 4096, now)
	if rows := bundle.Inventory.StorageUnresolved; len(rows) != 2 || rows[model.StorageOutsideManaged] != 1 || rows["unknown"] != 2 {
		t.Fatalf("unexpected unresolved storage reason counts: %+v", rows)
	}
	encoded := diagnosticJSON(t, bundle)
	if bytes.Contains(encoded, []byte("EXAMPLE_PRIVATE_REASON")) || bytes.Contains(encoded, []byte("/mnt/")) {
		t.Fatal("unresolved storage diagnostic contains raw inputs")
	}
}

func TestSupportBundleCountsDistinctSharePathsWithPossibleBacking(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	g := model.Graph{
		Origin:      "unraid-host",
		CollectedAt: now.Format(time.RFC3339),
		Nodes: []model.Node{
			{ID: "share-path", Kind: "storage_path", Name: "/mnt/user/private", Attributes: map[string]string{"storage_resolution": "virtual_share"}},
			{ID: "other-share-path", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "virtual_share"}},
			{ID: "direct", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "verified"}},
			{ID: "pool", Kind: "pool"}, {ID: "other-pool", Kind: "pool"},
		},
		Edges: []model.Edge{
			{From: "share-path", To: "pool", Relation: "hosted_on", Confidence: "inferred", Evidence: []model.Evidence{{
				Source: "Unraid share entry location and kernel mount table", Detail: "private evidence details",
			}}},
			{From: "share-path", To: "other-pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "share-path", To: "other-pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "other-share-path", To: "pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "other-share-path", To: "pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "other-share-path", To: "other-pool", Relation: "hosted_on", Confidence: "observed"},
			{From: "direct", To: "other-pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "direct", To: "pool", Relation: "hosted_on", Confidence: "observed"},
		},
	}
	bundle := Build(g, nil, 4096, now)
	summary := bundle.Inventory
	if summary.StoragePossibleBacking != 2 || summary.StorageMultipleBacking != 1 || summary.StorageResolution["virtual_share"] != 2 || summary.StorageResolution["verified"] != 1 ||
		summary.EvidenceSources["storage_virtual_share"] != 1 {
		t.Fatalf("unexpected aggregate path coverage: %+v", summary)
	}
	encoded := diagnosticJSON(t, bundle)
	if !bytes.Contains(encoded, []byte(`"storage_possible_backing":2`)) || !bytes.Contains(encoded, []byte(`"storage_multiple_backing":1`)) || bytes.Contains(encoded, []byte("private")) {
		t.Fatal("possible backing must be exported as a count without source values")
	}
}

func TestSupportBundleRecognizesNativePoolMembership(t *testing.T) {
	now := time.Now().UTC()
	g := model.Graph{
		Origin: "unraid-host", CollectedAt: now.Format(time.RFC3339),
		Nodes: []model.Node{{ID: "pool:fixture", Kind: "pool"}, {ID: "disk:fixture", Kind: "disk"}},
		Edges: []model.Edge{{From: "pool:fixture", To: "disk:fixture", Relation: "pool_member", Confidence: "observed"}},
	}
	summary := Build(g, nil, 4096, now).Inventory
	if summary.Relations["pool_member"] != 1 || summary.Relations["other"] != 0 || summary.Quality.UnknownRelations != 0 {
		t.Fatalf("unexpected diagnostics for native pool membership: %+v", summary)
	}
}

func TestSupportBundleProjectsSupplementalDiscoveryWithoutPrivateConfig(t *testing.T) {
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	const private = "EXAMPLE_PRIVATE_CONFIG"
	graph := model.Graph{
		Origin: "unraid-host", CollectedAt: now.Format(time.RFC3339),
		Nodes: []model.Node{
			{ID: "consumer", Kind: "container", Name: private, Attributes: map[string]string{"docker_bind_mounts": private}},
			{ID: "network", Kind: "network", Name: private},
			{ID: "engine", Kind: "service", Name: private},
			{ID: "external", Kind: "storage_path", Name: private, Attributes: map[string]string{
				"storage_resolution": "unresolved", model.StorageUnresolvedReasonAttribute: model.StorageExternalMount,
				"storage_mount_kind": "nfs", "storage_mount_point": private, "storage_existing_parent": private,
				"storage_missing_suffix": private, "storage_resolved_path": private,
			}},
			{ID: "template", Kind: "docker_template", Name: private, Attributes: map[string]string{
				"template_status": "different", "template_differences": private,
				"network_mode": private, "ports_configured": private,
			}},
			{ID: "template-untrusted", Kind: "docker_template", Name: private, Attributes: map[string]string{"template_status": private}},
			{ID: "other-storage", Kind: "storage_path", Name: private, Attributes: map[string]string{"storage_mount_kind": private}},
		},
		Edges: []model.Edge{
			{From: "consumer", To: "network", Relation: "attached_to", Confidence: "observed"},
			{From: "consumer", To: "network", Relation: "configured_for", Confidence: "observed"},
			{From: "consumer", To: "external", Relation: "configured_for", Confidence: "observed"},
			{From: "engine", To: "external", Relation: "configured_for", Confidence: "observed", Evidence: []model.Evidence{
				{Source: "Unraid Docker configuration", Detail: private}, {Source: "Docker engine mount", Detail: private},
			}},
			{From: "template", To: "external", Relation: "configured_for", Confidence: "observed", Evidence: []model.Evidence{
				{Source: "Unraid Docker template", Detail: private},
			}},
			{From: "consumer", To: "engine", Relation: "requires", Confidence: "inferred", Evidence: []model.Evidence{
				{Source: "Operator declaration", Detail: private}, {Source: "Caddy route configuration", Detail: private},
			}},
		},
	}
	native := Native{SnapshotState: "available", CaptureJournalState: "available", Captures: []Capture{{At: now, Outcome: "partial"}}}
	for _, source := range []string{"docker", "libvirt", "unraid-storage", "docker-engine", "docker-templates", "operator-dependencies"} {
		graph.Coverage = append(graph.Coverage, model.Coverage{Source: source, Status: "complete", Detail: private})
		native.Captures[0].Sources = append(native.Captures[0].Sources, CaptureSource{Source: source, Outcome: "partial"})
	}
	native.Captures[0].Sources = append(native.Captures[0].Sources, CaptureSource{Source: private}, CaptureSource{Source: "docker-engine"})
	bundle := Build(graph, &native, 4096, now)
	if len(bundle.Coverage) != 6 || bundle.Coverage[1].Source != "docker-engine" || bundle.Coverage[2].Source != "docker-templates" || bundle.Coverage[4].Source != "operator-dependencies" {
		t.Fatalf("unexpected supplemental coverage: %+v", bundle.Coverage)
	}
	if got := bundle.Discovery.Attempts[0].Sources; len(got) != 6 || got[3].Source != "docker-engine" || got[4].Source != "docker-templates" || got[5].Source != "operator-dependencies" {
		t.Fatalf("unexpected supplemental capture steps: %+v", got)
	}
	i := bundle.Inventory
	if i.ResourceKinds["docker_template"] != 2 || i.DockerTemplateStatus["different"] != 1 || i.DockerTemplateStatus["other"] != 1 ||
		i.StorageMountKind["nfs"] != 1 || i.StorageMountKind["other"] != 1 || i.StorageUnresolved[model.StorageExternalMount] != 1 ||
		i.EvidenceSources["docker_engine"] != 2 || i.EvidenceSources["docker_templates"] != 1 || i.EvidenceSources["operator_dependencies"] != 2 ||
		i.NetworkAttachments["one"] != 1 || i.NetworkAttachments["multiple"] != 0 {
		t.Fatalf("inaccurate supplemental inventory: %+v", i)
	}
	if raw := diagnosticJSON(t, bundle); bytes.Contains(raw, []byte(private)) || bytes.Contains(raw, []byte("docker_bind_mounts")) {
		t.Fatalf("supplemental discovery exported private fields: %s", raw)
	}
}

func TestSupportBundleCapsAttemptsAndRejectsPrivateStepNames(t *testing.T) {
	const captures = 80
	now := time.Date(2026, 11, 10, 9, 41, 23, 654321000, time.UTC)
	n := Native{SnapshotState: "absent", CaptureJournalState: "available"}
	for i := range captures {
		n.Captures = append(n.Captures, Capture{
			At: now.Add(-time.Duration(captures-i-1) * 2 * time.Minute), Outcome: "succeeded", DurationMS: 50,
			Sources: []CaptureSource{
				{Source: "docker", Outcome: "complete", DurationMS: 50},
				{Source: "docker", Outcome: "failed", DurationMS: 50},
				{Source: "ig-export-secret-custom-step", Outcome: "failed", DurationMS: 50},
				{Source: "libvirt", Outcome: "ig-export-secret-custom-outcome", DurationMS: -1},
			},
		})
	}
	bundle := Build(model.Graph{}, &n, 0, now)
	if len(bundle.Discovery.Attempts) != MaxCaptures || MaxCaptures >= captures {
		t.Fatalf("attempt history was not capped: %d", len(bundle.Discovery.Attempts))
	}
	if bundle.Discovery.Attempts[0].Age != "under_1m" ||
		bundle.Discovery.Attempts[len(bundle.Discovery.Attempts)-1].Age != "15m_to_1h" {
		t.Fatal("attempt history unexpectedly kept older entries")
	}
	for _, attempt := range bundle.Discovery.Attempts {
		if len(attempt.Sources) != 2 || attempt.Sources[0].Outcome != "complete" ||
			attempt.Sources[1].Outcome != "unknown" || attempt.Sources[1].Duration != "unknown" {
			t.Fatalf("attempt retained a duplicate or untrusted step: %+v", attempt)
		}
	}
}

func TestSupportBundleBoundsUnknownInputCategories(t *testing.T) {
	const customCount = 1500
	now := time.Date(2026, 11, 10, 9, 41, 23, 654321000, time.UTC)
	g := model.Graph{SchemaVersion: "1.0", Origin: "unraid", CollectedAt: now.Format(time.RFC3339)}
	g.Nodes = append(g.Nodes, model.Node{ID: "anchor", Kind: "pool", Name: "anchor"})
	for i := 0; i < customCount; i++ {
		id := fmt.Sprintf("very-private-custom-category-%04d", i)
		g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: id, Name: id})
		g.Edges = append(g.Edges, model.Edge{
			From: id, To: "anchor", Relation: id, Confidence: "observed",
			Evidence: []model.Evidence{{Source: id, Detail: strings.Repeat(id, 10)}},
		})
		g.Coverage = append(g.Coverage, model.Coverage{Source: id, Status: "partial", Detail: id})
	}
	raw := diagnosticJSON(t, Build(g, nil, 1<<20, now))
	if bytes.Contains(raw, []byte("very-private-custom-category")) || len(raw) > 32<<10 {
		t.Fatalf("arbitrary categories resulted in unbounded or unsafe output (%d bytes)", len(raw))
	}
}
