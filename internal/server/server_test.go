package server

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func testGraph() model.Graph {
	return model.Graph{
		SchemaVersion: "1.0", Origin: "test", CollectedAt: "2026-12-07T12:00:00Z",
		Nodes: []model.Node{
			{ID: "b", Name: "B", Kind: "container", Attributes: map[string]string{"state": "running"}},
			{ID: "a", Name: "A", Kind: "pool"},
			{ID: "c", Name: "C", Kind: "container"},
		},
		Edges:    []model.Edge{{From: "b", To: "a", Relation: "mounts", Confidence: "observed", Evidence: []model.Evidence{{Source: "fixture", Detail: "bind mount"}}}},
		Coverage: []model.Coverage{{Source: "docker", Status: "partial"}},
	}
}

func request(t *testing.T, handler http.Handler, method, url string, status int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, url, nil)
	r.Header.Set(requestHeader, "untrusted-client-id")
	handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s returned %d, want %d: %s", method, url, w.Code, status, w.Body.String())
	}
	if w.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("Cache-Control") != "no-store" ||
		w.Header().Get("X-ImpactGuard-API-Version") != "v1" {
		t.Fatalf("API response headers missing for %s: %v", url, w.Header())
	}
	id, err := hex.DecodeString(w.Header().Get(requestHeader))
	if err != nil || len(id) != 16 {
		t.Fatalf("request ID missing or malformed for %s: %v", url, w.Header())
	}
	return w
}

func decodeResponse(t *testing.T, w *httptest.ResponseRecorder, value any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), value); err != nil {
		t.Fatalf("decode response: %v: %s", err, w.Body.String())
	}
}

func TestGraphResponseRoundTripsAtImportLimit(t *testing.T) {
	g := testGraph()
	_, base, err := history.Canonical(g)
	if err != nil {
		t.Fatal(err)
	}
	g.Nodes[0].Name += strings.Repeat("a", graph.MaxBytes-len(base))
	h := Server{Graph: g}.Handler()
	response := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK)
	if size := response.Body.Len(); size != graph.MaxBytes {
		t.Fatalf("response is %d bytes, want %d", size, graph.MaxBytes)
	}
	if decoded, err := graph.Decode(response.Body); err != nil || decoded.Nodes[1].Name != g.Nodes[0].Name {
		t.Fatalf("cannot import exact-limit graph response: %v", err)
	}
	_, canonical, err := history.Canonical(g)
	if err != nil || response.Header().Get(snapshotHeader) != history.ID(canonical) {
		t.Fatalf("graph response changed canonical identity: %v", err)
	}
}

func TestAPISnapshotContract(t *testing.T) {
	g := testGraph()
	h := Server{Graph: g}.Handler()
	// Modifying caller-owned attributes must leave the handler snapshot and its ID unchanged.
	g.Nodes[0].Attributes["state"] = "changed"

	health := request(t, h, http.MethodGet, "/api/v1/health", http.StatusOK)
	var healthBody struct {
		Status   string `json:"status"`
		Mode     string `json:"mode"`
		ReadOnly bool   `json:"read_only"`
		Origin   string `json:"origin"`
	}
	decodeResponse(t, health, &healthBody)
	if healthBody.Status != "ok" || healthBody.Mode != "demo-or-local" || !healthBody.ReadOnly || healthBody.Origin != "test" {
		t.Fatalf("health contract: %+v", healthBody)
	}

	status := request(t, h, http.MethodGet, "/api/v1/status", http.StatusOK)
	var statusBody struct {
		snapshotMetadata
		Origin        string           `json:"origin"`
		SchemaVersion string           `json:"schema_version"`
		Coverage      []model.Coverage `json:"coverage"`
		NodeCount     int              `json:"node_count"`
		EdgeCount     int              `json:"edge_count"`
	}
	decodeResponse(t, status, &statusBody)
	id := statusBody.SnapshotID
	if digest, err := hex.DecodeString(id); err != nil || len(digest) != 32 || id != status.Header().Get(snapshotHeader) {
		t.Fatalf("status returned an invalid snapshot ID: %q (%v)", id, status.Header())
	}
	if statusBody.CollectedAt != g.CollectedAt || statusBody.NodeCount != 3 || statusBody.EdgeCount != 1 ||
		statusBody.SchemaVersion != g.SchemaVersion || statusBody.Origin != g.Origin ||
		len(statusBody.Coverage) != 1 || statusBody.Coverage[0].Status != "partial" {
		t.Fatalf("status contract: %+v", statusBody)
	}

	graph := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK)
	var graphBody model.Graph
	decodeResponse(t, graph, &graphBody)
	if graph.Header().Get(snapshotHeader) != id || graphBody.Nodes[0].ID != "a" || graphBody.Nodes[1].Attributes["state"] != "running" {
		t.Fatalf("graph did not use canonical snapshot: %v %s", graph.Header(), graph.Body.String())
	}

	for _, tc := range []struct {
		query string
		off   int
		limit int
		total int
		ids   string
	}{
		{"", 0, 50, 3, "abc"},
		{"?kind=container&offset=1&limit=1", 1, 1, 2, "c"},
		{"?kind=nonexistent", 0, 50, 0, ""},
		{"?offset=2147483647&limit=200", 2147483647, 200, 3, ""},
	} {
		page := request(t, h, http.MethodGet, "/api/v1/components"+tc.query, http.StatusOK)
		var pageBody struct {
			SnapshotID string       `json:"snapshot_id"`
			Items      []model.Node `json:"items"`
			Offset     int          `json:"offset"`
			Limit      int          `json:"limit"`
			Total      int          `json:"total"`
		}
		decodeResponse(t, page, &pageBody)
		var ids strings.Builder
		for _, n := range pageBody.Items {
			ids.WriteString(n.ID)
		}
		if pageBody.SnapshotID != id || page.Header().Get(snapshotHeader) != id || pageBody.Items == nil ||
			pageBody.Offset != tc.off || pageBody.Limit != tc.limit || pageBody.Total != tc.total || ids.String() != tc.ids {
			t.Fatalf("components%s returned %+v", tc.query, pageBody)
		}
	}

	for _, tc := range []struct {
		node  string
		count int
	}{{"a", 1}, {"c", 0}} {
		response := request(t, h, http.MethodGet, "/api/v1/impact?node="+tc.node, http.StatusOK)
		var report struct {
			analysis.Report
			snapshotMetadata
		}
		decodeResponse(t, response, &report)
		if response.Header().Get(snapshotHeader) != id || report.SnapshotID != id || report.CollectedAt != g.CollectedAt ||
			report.Selected.ID != tc.node || report.Scenario != "failure" || report.Impacts == nil ||
			len(report.Impacts) != tc.count || report.ObservedCount != tc.count || report.Coverage == nil || len(report.Warnings) == 0 {
			t.Fatalf("impact report contract: %s", response.Body.String())
		}
	}
}

func TestPlannerUsesPinnedSnapshot(t *testing.T) {
	h := Server{Graph: testGraph()}.Handler()
	graph := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK)
	capture := graph.Header().Get(snapshotHeader)
	reply := request(t, h, http.MethodGet, "/api/v1/planner?node=a&action=offline_pool&snapshot="+capture, http.StatusOK)
	var body struct {
		snapshotMetadata
		Action     string          `json:"action"`
		Report     analysis.Report `json:"report"`
		Components []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"components"`
		Relationships []struct {
			From       string `json:"from"`
			To         string `json:"to"`
			Relation   string `json:"relation"`
			Confidence string `json:"confidence"`
			State      string `json:"state"`
		} `json:"relationships"`
	}
	decodeResponse(t, reply, &body)
	if body.SnapshotID != capture || reply.Header().Get(snapshotHeader) != capture || body.CollectedAt != testGraph().CollectedAt ||
		body.Action != "offline_pool" || body.Report.Selected.ID != "a" || body.Report.Scenario != "failure" {
		t.Fatalf("unexpected Planner capture or action: %s", reply.Body.String())
	}
	if len(body.Components) != 1 || body.Components[0].ID != "b" || body.Components[0].State != "affected" || len(body.Relationships) != 1 {
		t.Fatalf("unexpected Planner overlay: %s", reply.Body.String())
	}
	edge := body.Relationships[0]
	if edge.From != "b" || edge.To != "a" || edge.Relation != "mounts" || edge.Confidence != "observed" || edge.State != "broken" {
		t.Fatalf("unexpected Planner relationship: %+v", edge)
	}
	after := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK)
	if after.Header().Get(snapshotHeader) != capture || after.Body.String() != graph.Body.String() {
		t.Fatal("Planner modified the captured graph")
	}
}

func TestImpactAndPlannerApplyCurrentPreflightFreshness(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name                            string
		captureAge, storageAge          time.Duration
		wantCaptureFreshness            string
		wantBlocker, wantStorageLimited bool
	}{
		{name: "current capture and storage", captureAge: time.Minute, storageAge: time.Minute, wantCaptureFreshness: "fresh", wantBlocker: true},
		{name: "old capture", captureAge: 48 * time.Hour, storageAge: 48 * time.Hour, wantCaptureFreshness: "stale", wantStorageLimited: true},
		{name: "fresh capture with old storage", captureAge: time.Minute, storageAge: time.Hour, wantCaptureFreshness: "fresh", wantStorageLimited: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := testGraph()
			g.Origin = "unraid-host"
			g.CollectedAt = now.Add(-tc.captureAge).Format(time.RFC3339Nano)
			storageAt := now.Add(-tc.storageAge).Format(time.RFC3339Nano)
			g.Coverage = []model.Coverage{
				{Source: "docker", Status: "complete", ObservedAt: g.CollectedAt},
				{Source: "libvirt", Status: "complete", ObservedAt: g.CollectedAt},
				{Source: "unraid-storage", Status: "complete", ObservedAt: storageAt},
				{Source: "storage-path-resolution", Status: "complete", ObservedAt: storageAt},
				{Source: "unraid-api", Status: "partial", ObservedAt: g.CollectedAt},
			}
			g.Nodes = append(g.Nodes, model.Node{ID: "path", Name: "/mnt/fixture/data", Kind: "storage_path",
				Attributes: map[string]string{"storage_resolution": "missing"}})
			g.Edges[0].To = "path"
			g.Edges = append(g.Edges, model.Edge{From: "path", To: "a", Relation: "hosted_on", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "fixture", Detail: "mounted parent storage", ObservedAt: storageAt}}})

			h := Server{Graph: g}.Handler()
			capture := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK).Header().Get(snapshotHeader)
			var impact struct {
				snapshotMetadata
				analysis.Report
			}
			decodeResponse(t, request(t, h, http.MethodGet, "/api/v1/impact?node=a&scenario=failure", http.StatusOK), &impact)
			var planner struct {
				snapshotMetadata
				analysis.Simulation
			}
			decodeResponse(t, request(t, h, http.MethodGet, "/api/v1/planner?node=a&action=offline_pool&snapshot="+capture, http.StatusOK), &planner)
			if impact.CaptureFreshness != tc.wantCaptureFreshness || planner.CaptureFreshness != tc.wantCaptureFreshness {
				t.Fatalf("unexpected snapshot freshness: impact=%s, planner=%s", impact.CaptureFreshness, planner.CaptureFreshness)
			}
			for _, report := range []analysis.Report{impact.Report, planner.Report} {
				blocker := false
				for _, finding := range report.Findings {
					blocker = blocker || finding.RuleID == "IG-STORAGE-001"
				}
				storageLimited := false
				for _, limit := range report.CoverageLimits {
					if limit.Source == "unraid-api" {
						t.Fatalf("optional native status limited %s dependencies: %+v", report.Scenario, limit)
					}
					storageLimited = storageLimited || limit.Source == "storage-path-resolution" && limit.Stale && limit.ObservedAt == storageAt
				}
				if blocker != tc.wantBlocker || storageLimited != tc.wantStorageLimited || report.ObservedCount != 2 {
					t.Fatalf("unexpected current findings or lost captured relationships: %+v", report)
				}
			}
		})
	}
}

func TestPlannerPoolFileEvidenceRespectsCaptureFreshness(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name           string
		captureAge     time.Duration
		observationAge time.Duration
		retained       bool
		wantCapture    string
		wantProof      bool
	}{
		{name: "fresh", wantCapture: "fresh", wantProof: true},
		{name: "old capture", captureAge: analysis.CaptureStaleAfter + time.Minute, observationAge: analysis.CaptureStaleAfter + time.Minute, wantCapture: "stale"},
		{name: "old storage in a fresh capture", observationAge: analysis.CaptureStaleAfter + time.Minute, wantCapture: "fresh"},
		{name: "future capture", captureAge: -time.Minute, observationAge: -time.Minute, wantCapture: "unknown"},
		{name: "future observation", observationAge: -time.Minute, wantCapture: "fresh"},
		{name: "retained storage", observationAge: time.Hour, retained: true, wantCapture: "fresh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := testGraph()
			g.CollectedAt = now.Add(-tc.captureAge).Format(time.RFC3339Nano)
			observedAt := now.Add(-tc.observationAge).Format(time.RFC3339Nano)
			proof := model.StorageFileVerification{
				ObservedAt: observedAt, Verified: 3, MultipleLocations: 1, Unverified: 1,
				Pools: []model.StoragePoolFileCount{{PoolID: "a", Files: 2}},
			}
			g.Nodes = append(g.Nodes, model.Node{ID: "share-path", Kind: "storage_path", Name: "/mnt/user/fixture/media",
				Attributes: map[string]string{"storage_resolution": "virtual_share", model.StorageFileVerificationAttribute: proof.Encode()}})
			g.Edges = append(g.Edges, model.Edge{From: "share-path", To: "a", Relation: "hosted_on", Confidence: "inferred",
				Evidence: []model.Evidence{{Source: "fixture", Detail: "User share location", ObservedAt: observedAt}}})
			g.Coverage = append(g.Coverage,
				model.Coverage{Source: "storage-path-resolution", Status: "partial", Stale: tc.retained, ObservedAt: observedAt})

			h := Server{Graph: g}.Handler()
			graph := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK)
			capture := graph.Header().Get(snapshotHeader)
			reply := request(t, h, http.MethodGet, "/api/v1/planner?node=a&action=offline_pool&snapshot="+capture, http.StatusOK)
			var body struct {
				snapshotMetadata
				analysis.Simulation
			}
			decodeResponse(t, reply, &body)
			if body.SnapshotID != capture || body.CaptureFreshness != tc.wantCapture {
				t.Fatalf("unexpected Planner capture status: %+v", body.snapshotMetadata)
			}
			wantShareState, wantDirectState, wantConnection := "uncertain", "uncertain", "uncertain"
			if tc.wantProof {
				wantShareState, wantDirectState, wantConnection = "partial", "affected", "broken"
				want := analysis.PoolPathVerification{PathID: "share-path", ObservedAt: observedAt, FilesOnPool: 2,
					FilesElsewhere: 1, MultipleLocations: 1, Unverified: 1}
				if len(body.StorageVerification) != 1 || body.StorageVerification[0] != want {
					t.Fatalf("unexpected pool file verification: %+v", body.StorageVerification)
				}
			} else if len(body.StorageVerification) != 0 || strings.Contains(reply.Body.String(), `"storage_verification"`) {
				t.Fatalf("stale proof was serialized: %+v", body.StorageVerification)
			}
			if len(body.Relationships) != 2 || body.Relationships[0].From != "b" || body.Relationships[0].State != wantConnection ||
				body.Relationships[1].From != "share-path" || body.Relationships[1].Confidence != "inferred" ||
				body.Relationships[1].State != wantShareState {
				t.Fatalf("unexpected relationship states: %+v", body.Relationships)
			}
			if len(body.Components) != 2 || body.Components[0].ID != "b" || body.Components[0].State != wantDirectState ||
				body.Components[1].ID != "share-path" || body.Components[1].State != wantShareState {
				t.Fatalf("unexpected component states: %+v", body.Components)
			}
		})
	}
}

func TestEvidenceFreshnessIsConsistentAcrossReadRoutes(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name            string
		observationAge  time.Duration
		storageChanging bool
		wantStale       bool
	}{
		{name: "current storage"},
		{name: "expired evidence in a fresh capture", observationAge: analysis.CaptureStaleAfter, wantStale: true},
		{name: "unconfirmed native mount generation", storageChanging: true, wantStale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := testGraph()
			g.CollectedAt = now.Format(time.RFC3339Nano)
			observed := now.Add(-tc.observationAge).Format(time.RFC3339Nano)
			proof := model.StorageFileVerification{ObservedAt: observed, Verified: 1, Complete: true,
				Pools: []model.StoragePoolFileCount{{PoolID: "a", Files: 1}}}
			g.Coverage = []model.Coverage{{Source: "storage-path-resolution", Status: "complete", ObservedAt: observed}}
			g.Nodes = append(g.Nodes, model.Node{ID: "path", Kind: "storage_path", Name: "/mnt/user/fixture/media",
				Attributes: map[string]string{"storage_resolution": "virtual_share", model.StorageFileVerificationAttribute: proof.Encode()}})
			g.Edges = append(g.Edges, model.Edge{From: "path", To: "a", Relation: "hosted_on", Confidence: "inferred",
				Evidence: []model.Evidence{{Source: "fixture", Detail: "Recorded pool candidate"}}})
			original := prepareSnapshot(g)
			h := Server{Graph: g, StorageChanging: tc.storageChanging}.Handler()
			graph := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK)
			if graph.Header().Get(snapshotHeader) != original.id || graph.Body.String() != string(original.encoded) {
				t.Fatal("source revalidation changed the pinned graph bytes or identity")
			}
			status := request(t, h, http.MethodGet, "/api/v1/status", http.StatusOK)
			var statusBody struct {
				snapshotMetadata
				Coverage []model.Coverage `json:"coverage"`
			}
			decodeResponse(t, status, &statusBody)
			impact := request(t, h, http.MethodGet, "/api/v1/impact?node=a", http.StatusOK)
			var impactBody struct {
				snapshotMetadata
				analysis.Report
			}
			decodeResponse(t, impact, &impactBody)
			diagnostic := request(t, h, http.MethodGet, "/api/v1/diagnostics", http.StatusOK)
			var diagnosticBody diagnostics.Bundle
			decodeResponse(t, diagnostic, &diagnosticBody)
			planner := request(t, h, http.MethodGet, "/api/v1/planner?node=a&action=offline_pool&snapshot="+original.id, http.StatusOK)
			var plannerBody struct {
				snapshotMetadata
				analysis.Simulation
			}
			decodeResponse(t, planner, &plannerBody)

			wantFreshness, wantCoverage, wantCheck := "fresh", "complete", "complete"
			if tc.wantStale {
				wantFreshness, wantCoverage, wantCheck = "stale", "partial", "stale"
			}
			if statusBody.CaptureFreshness != "fresh" || plannerBody.CaptureFreshness != "fresh" || diagnosticBody.Snapshot.CaptureFreshness != "fresh" ||
				impactBody.CaptureFreshness != "fresh" || impactBody.Freshness != wantFreshness ||
				statusBody.Freshness != wantFreshness || plannerBody.Freshness != wantFreshness || diagnosticBody.Snapshot.Freshness != wantFreshness {
				t.Fatalf("read routes disagree on evidence freshness: status=%+v impact=%+v planner=%+v diagnostics=%+v",
					statusBody.snapshotMetadata, impactBody.snapshotMetadata, plannerBody.snapshotMetadata, diagnosticBody.Snapshot)
			}
			if len(statusBody.Coverage) != 1 || statusBody.Coverage[0].Stale != tc.wantStale ||
				len(impactBody.Coverage) != 1 || impactBody.Coverage[0].Stale != tc.wantStale ||
				len(plannerBody.Report.Coverage) != 1 || plannerBody.Report.Coverage[0].Stale != tc.wantStale ||
				len(diagnosticBody.Coverage) != 1 || diagnosticBody.Coverage[0].Stale != tc.wantStale || diagnosticBody.Snapshot.CoverageState != wantCoverage {
				t.Fatalf("read routes disagree on source coverage: status=%+v impact=%+v planner=%+v diagnostics=%+v",
					statusBody.Coverage, impactBody.Coverage, plannerBody.Report.Coverage, diagnosticBody.Coverage)
			}
			paths := diagnosticBody.InventoryDetail.StoragePaths
			if paths.FileChecks[wantCheck] != 1 || (paths.FilePlacements == nil) != tc.wantStale ||
				(len(plannerBody.StorageVerification) == 0) != tc.wantStale || g.Coverage[0].Stale {
				t.Fatalf("read routes disagree on file evidence or modified the input: diagnostics=%+v planner=%+v", paths, plannerBody.StorageVerification)
			}
			wantDirect := "affected"
			if tc.wantStale {
				wantDirect = "uncertain"
			}
			if len(plannerBody.Components) != 2 || plannerBody.Components[0] != (analysis.SimulationComponent{ID: "b", State: wantDirect}) {
				t.Fatalf("Planner misrepresented captured direct backing: %+v", plannerBody.Components)
			}
		})
	}
}

func TestPlannerRejectsStaleAndInvalidRequests(t *testing.T) {
	h := Server{Graph: testGraph()}.Handler()
	capture := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK).Header().Get(snapshotHeader)
	for _, tc := range []struct {
		name   string
		method string
		query  string
		status int
		code   string
	}{
		{"mutation", http.MethodPost, "node=a&action=offline_pool&snapshot=" + capture, http.StatusMethodNotAllowed, "method_not_allowed"},
		{"missing capture", http.MethodGet, "node=a&action=offline_pool", http.StatusBadRequest, "invalid_query"},
		{"malformed capture", http.MethodGet, "node=a&action=offline_pool&snapshot=" + strings.ToUpper(capture), http.StatusBadRequest, "invalid_query"},
		{"superseded capture", http.MethodGet, "node=private-input&action=offline_pool&snapshot=" + strings.Repeat("0", 64), http.StatusConflict, "snapshot_changed"},
		{"unknown action", http.MethodGet, "node=a&action=private-input&snapshot=" + capture, http.StatusBadRequest, "invalid_selection"},
		{"unsupported target", http.MethodGet, "node=b&action=offline_pool&snapshot=" + capture, http.StatusBadRequest, "invalid_selection"},
		{"duplicate action", http.MethodGet, "node=a&action=offline_pool&action=remove_disk&snapshot=" + capture, http.StatusBadRequest, "invalid_query"},
		{"unknown parameter", http.MethodGet, "node=a&action=offline_pool&snapshot=" + capture + "&path=private-input", http.StatusBadRequest, "invalid_query"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(t, h, tc.method, "/api/v1/planner?"+tc.query, tc.status)
			var body apiError
			decodeResponse(t, w, &body)
			if body.Code != tc.code || body.RequestID != w.Header().Get(requestHeader) || strings.Contains(w.Body.String(), "private-input") {
				t.Fatalf("unexpected Planner error: %s", w.Body.String())
			}
			if tc.status == http.StatusConflict && w.Header().Get(snapshotHeader) != capture {
				t.Fatal("snapshot conflict did not identify the current capture")
			}
		})
	}
}

func TestPlannerTimelineHTTPUsesPinnedSnapshotAndSelectedOverlay(t *testing.T) {
	h := Server{Graph: testGraph()}.Handler()
	capture := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK).Header().Get(snapshotHeader)
	query := url.Values{
		"snapshot": {capture}, "step": {"0"},
		"steps": {`[{"node":"a","action":"offline_pool"},{"node":"a","action":"restore_pool"}]`},
	}
	w := request(t, h, http.MethodGet, "/api/v1/planner?"+query.Encode(), http.StatusOK)
	var result struct {
		analysis.Simulation
		Snapshot string                        `json:"snapshot_id"`
		Step     *int                          `json:"step"`
		Timeline []analysis.PlannerStepSummary `json:"timeline"`
	}
	decodeResponse(t, w, &result)
	if result.Snapshot != capture || w.Header().Get(snapshotHeader) != capture || result.Step == nil || *result.Step != 0 ||
		result.Action != "offline_pool" || len(result.Components) != 2 || len(result.Relationships) != 1 || len(result.Timeline) != 2 ||
		result.Timeline[1].Status != "applied" || len(result.Timeline[1].Components) != 0 || len(result.Explanations) != 2 {
		t.Fatalf("unexpected preview contract: %+v", result)
	}
	query.Set("step", "1")
	w = request(t, h, http.MethodGet, "/api/v1/planner?"+query.Encode(), http.StatusOK)
	decodeResponse(t, w, &result)
	if result.Step == nil || *result.Step != 1 || result.Action != "restore_pool" || len(result.Components) != 0 || len(result.Relationships) != 0 {
		t.Fatalf("selected restore returned an unrelated overlay: %+v", result)
	}
	query.Set("snapshot", strings.Repeat("0", 64))
	w = request(t, h, http.MethodGet, "/api/v1/planner?"+query.Encode(), http.StatusConflict)
	if w.Header().Get(snapshotHeader) != capture {
		t.Fatal("stale timeline response omitted current snapshot")
	}
}

func TestPlannerTimelineBoundsAndRejectsMixedParameters(t *testing.T) {
	graph := testGraph()
	longID := strings.Repeat("n", 248)
	graph.Nodes = append(graph.Nodes, model.Node{ID: longID, Name: "Synthetic long ID", Kind: "pool"})
	h := Server{Graph: graph}.Handler()
	capture := request(t, h, http.MethodGet, "/api/v1/graph", http.StatusOK).Header().Get(snapshotHeader)
	const valid = `[{"node":"a","action":"offline_pool"}]`
	for _, tc := range []struct {
		name   string
		steps  string
		index  string
		append string
		code   string
	}{
		{"mixed", valid, "0", "&node=a", "invalid_query"},
		{"missing index", valid, "", "", "invalid_query"},
		{"index out of range", valid, "1", "", "invalid_query"},
		{"noncanonical index", valid, "00", "", "invalid_query"},
		{"empty plan", `[]`, "0", "", "invalid_query"},
		{"too many steps", `[` + strings.Repeat(valid[1:len(valid)-1]+",", analysis.MaxPlannerSteps) + valid[1:], "0", "", "invalid_query"},
		{"too many bytes", strings.Repeat(" ", maxPlannerQueryBytes) + valid, "0", "", "invalid_query"},
		{"unknown field", `[{"node":"a","action":"offline_pool","private_input":true}]`, "0", "", "invalid_query"},
		{"duplicate field", `[{"node":"private_input","node":"a","action":"offline_pool"}]`, "0", "", "invalid_query"},
		{"folded key", `[{"Node":"a","action":"offline_pool"}]`, "0", "", "invalid_query"},
		{"null field", `[{"node":null,"action":"offline_pool"}]`, "0", "", "invalid_query"},
		{"escaped controls", `[{"node":"a\n","action":"offline_pool"}]`, "0", "", "invalid_query"},
		{"unknown action", `[{"node":"a","action":"private_input"}]`, "0", "", "invalid_selection"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := url.Values{"snapshot": {capture}, "step": {tc.index}, "steps": {tc.steps}}
			w := request(t, h, http.MethodGet, "/api/v1/planner?"+query.Encode()+tc.append, http.StatusBadRequest)
			var response apiError
			decodeResponse(t, w, &response)
			if response.Code != tc.code || strings.Contains(w.Body.String(), "private_input") {
				t.Fatalf("invalid plan did not return a safe rejection: %s", w.Body.String())
			}
		})
	}
	entry := `{"node":"` + longID + `","action":"offline_pool"}`
	steps := `[` + strings.Repeat(entry+",", analysis.MaxPlannerSteps-1) + entry + `]`
	query := url.Values{"snapshot": {capture}, "step": {"7"}, "steps": {steps}}
	if len(query.Encode()) <= maxQueryBytes {
		t.Fatal("test plan did not exercise expanded timeline query length")
	}
	request(t, h, http.MethodGet, "/api/v1/planner?"+query.Encode(), http.StatusOK)
}

func TestAPIRejections(t *testing.T) {
	h := Server{Graph: testGraph()}.Handler()
	seen := make(map[string]bool)
	for _, tc := range []struct {
		method string
		url    string
		code   string
		status int
	}{
		{"GET", "/api/v1/unknown", "route_not_found", 404},
		{"POST", "/api/v1/health", "method_not_allowed", 405},
		{"GET", "/api/v1/impact", "missing_node", 400},
		{"GET", "/api/v1/impact?node=private-input", "invalid_selection", 400},
		{"GET", "/api/v1/impact?node=a&scenario=private-input", "invalid_selection", 400},
		{"GET", "/api/v1/impact?node=a&scenario=network_change", "invalid_selection", 400},
		{"GET", "/api/v1/impact?node=a&node=b", "invalid_query", 400},
		{"GET", "/api/v1/impact?node=a&private-input=b", "invalid_query", 400},
		{"GET", "/api/v1/impact?node=%ZZ", "invalid_query", 400},
		{"GET", "/api/v1/impact?node=%FF", "invalid_query", 400},
		{"GET", "/api/v1/impact?node=%00", "invalid_query", 400},
		{"GET", "/api/v1/impact?node=" + strings.Repeat("a", 257), "invalid_query", 400},
		{"GET", "/api/v1/impact?node=a&scenario=" + strings.Repeat("a", 65), "invalid_query", 400},
		{"GET", "/api/v1/status?" + strings.Repeat("&", maxQueryBytes+1), "invalid_query", 400},
		{"GET", "/api/v1/graph?path=private-input", "invalid_query", 400},
		{"GET", "/api/v1/components?offset=-1", "invalid_pagination", 400},
		{"GET", "/api/v1/components?offset=2147483648", "invalid_pagination", 400},
		{"GET", "/api/v1/components?limit=201", "invalid_pagination", 400},
		{"GET", "/api/v1/components?limit=0", "invalid_pagination", 400},
		{"GET", "/api/v1/components?limit=", "invalid_pagination", 400},
	} {
		w := request(t, h, tc.method, tc.url, tc.status)
		var body apiError
		decodeResponse(t, w, &body)
		if body.Code != tc.code || body.Error == "" || body.Error != body.Message || body.RequestID != w.Header().Get(requestHeader) || seen[body.RequestID] ||
			strings.Contains(w.Body.String(), "private-input") || strings.Contains(w.Body.String(), "untrusted-client-id") {
			t.Fatalf("error contract for %s: %+v", tc.url, body)
		}
		if tc.status == http.StatusMethodNotAllowed && w.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("method error omitted Allow: %v", w.Header())
		}
		seen[body.RequestID] = true
	}
	invalid := Server{Graph: model.Graph{Origin: "private-input"}}.Handler()
	w := request(t, invalid, http.MethodGet, "/api/v1/status", http.StatusServiceUnavailable)
	var body apiError
	decodeResponse(t, w, &body)
	if body.Code != "snapshot_unavailable" || strings.Contains(w.Body.String(), "private-input") {
		t.Fatalf("invalid snapshot leaked internals: %s", w.Body.String())
	}
}

func TestSnapshotIdentityAndFreshness(t *testing.T) {
	g := testGraph()
	s := prepareSnapshot(g)
	g.Nodes[0], g.Nodes[1] = g.Nodes[1], g.Nodes[0]
	g.CollectedAt = "2026-12-07T07:00:00-05:00"
	if id := prepareSnapshot(g).id; id != s.id {
		t.Fatalf("equivalent normalized snapshots differ: %q versus %q", id, s.id)
	}
	g.Nodes[0].Name = "replacement"
	if prepareSnapshot(g).id == s.id {
		t.Fatal("snapshot ID did not change when graph content changed")
	}
	if m := s.metadata(s.captured.Add(30 * time.Second)); m.Freshness != "fresh" || m.CaptureFreshness != "fresh" || m.AgeSeconds == nil || *m.AgeSeconds != 30 {
		t.Fatalf("fresh snapshot: %+v", m)
	}
	if m := s.metadata(s.captured.Add(analysis.CaptureStaleAfter)); m.Freshness != "stale" || m.CaptureFreshness != "stale" || m.AgeSeconds == nil || *m.AgeSeconds != 900 {
		t.Fatalf("stale snapshot: %+v", m)
	}
	if m := s.metadata(s.captured.Add(-time.Second)); m.Freshness != "unknown" || m.CaptureFreshness != "unknown" || m.AgeSeconds != nil {
		t.Fatalf("future-dated snapshot: %+v", m)
	}
	g.Coverage[0].Stale = true
	g.Coverage[0].ObservedAt = s.captured.Add(-time.Hour).Format(time.RFC3339)
	if m := prepareSnapshot(g).metadata(s.captured); m.Freshness != "stale" || m.CaptureFreshness != "fresh" || m.AgeSeconds == nil || *m.AgeSeconds != 0 {
		t.Fatalf("recent capture with retained stale source: %+v", m)
	}
	g.Coverage[0].ObservedAt = s.captured.Add(time.Hour).Format(time.RFC3339)
	if m := prepareSnapshot(g).metadata(s.captured); m.Freshness != "unknown" || m.CaptureFreshness != "fresh" || m.AgeSeconds == nil || *m.AgeSeconds != 0 {
		t.Fatalf("recent capture with future-dated source: %+v", m)
	}
	g.Origin = "synthetic-demo"
	if m := prepareSnapshot(g).metadata(s.captured.Add(time.Hour)); m.Freshness != "demo" || m.CaptureFreshness != "demo" {
		t.Fatalf("demo snapshot: %+v", m)
	}
	g.Origin = "unraid"
	g.Nodes = nil
	g.Edges = nil
	g.Coverage[0].Status = "unavailable"
	g.Coverage[0].ObservedAt = ""
	g.Coverage[0].Stale = false
	if m := prepareSnapshot(g).metadata(s.captured); m.Freshness != "unknown" || m.CaptureFreshness != "unknown" || m.AgeSeconds != nil {
		t.Fatalf("uncaptured placeholder: %+v", m)
	}
}

func TestUnsafeHostRejected(t *testing.T) {
	if err := Listen("0.0.0.0:12345", model.Graph{}); err == nil {
		t.Fatal("accepted nonloopback")
	}
}
