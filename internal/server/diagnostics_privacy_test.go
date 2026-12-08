package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestDiagnosticsEndpointRejectsRawDataSelectors(t *testing.T) {
	g := testGraph()
	g.Nodes[0].Name = "ig-web-fixture-only-private-name"
	g.Nodes[0].Attributes["address"] = "192.0.2.231"
	proof := model.StorageFileVerification{
		ObservedAt: g.CollectedAt, Verified: 3, Complete: false,
		Pools: []model.StoragePoolFileCount{{PoolID: "pool:ig-web-fixture-private-pool", Files: 2}},
	}
	g.Nodes = append(g.Nodes, model.Node{
		ID: "path:ig-web-fixture-private-share", Kind: "storage_path", Name: "/mnt/user/ig-web-fixture-private-share",
		Attributes: map[string]string{"storage_resolution": "virtual_share", model.StorageFileVerificationAttribute: proof.Encode()},
	})
	g.Warnings = []string{"Unable to read /mnt/private-fixture/password.txt"}
	native := diagnostics.Native{
		PluginVersion: "ig-web-fixture-only-version",
		RuntimeState:  "ig-web-fixture-only-runtime",
	}
	handler := Server{Graph: g, NativeDiagnostics: &native}.Handler()
	response := request(t, handler, http.MethodGet, "/api/v1/diagnostics", http.StatusOK)
	var bundle struct {
		Sanitized bool   `json:"sanitized"`
		Kind      string `json:"kind"`
	}
	decodeResponse(t, response, &bundle)
	if !bundle.Sanitized || bundle.Kind != "impactguard-diagnostics" {
		t.Fatalf("unexpected diagnostics response: %+v", bundle)
	}
	if response.Header().Get(snapshotHeader) != "" {
		t.Fatal("diagnostics headers exposed the private snapshot identity")
	}
	for _, value := range []string{"ig-web-fixture", "192.0.2.231", "/mnt/private-fixture", "snapshot_id",
		model.StorageFileVerificationAttribute, "storage_verification", g.CollectedAt, response.Header().Get(requestHeader)} {
		if strings.Contains(response.Body.String(), value) {
			t.Errorf("diagnostics endpoint retained private input %q", value)
		}
	}
	for _, tc := range []struct {
		method string
		suffix string
		status int
		code   string
	}{
		{http.MethodGet, "?include=raw", http.StatusBadRequest, "invalid_query"},
		{http.MethodGet, "?path=ig-web-fixture-only-path", http.StatusBadRequest, "invalid_query"},
		{http.MethodGet, "?snapshot=ig-web-fixture-only-id", http.StatusBadRequest, "invalid_query"},
		{http.MethodPost, "", http.StatusMethodNotAllowed, "method_not_allowed"},
	} {
		w := request(t, handler, tc.method, "/api/v1/diagnostics"+tc.suffix, tc.status)
		var got apiError
		decodeResponse(t, w, &got)
		if got.Code != tc.code || strings.Contains(w.Body.String(), "ig-web-fixture") || w.Header().Get(snapshotHeader) != "" {
			t.Errorf("unsafe diagnostics response for %s %s: %s", tc.method, tc.suffix, w.Body.String())
		}
	}
}

func TestDiagnosticsEndpointAvailableWithoutValidSnapshot(t *testing.T) {
	handler := Server{Graph: model.Graph{Origin: "ig-private-origin"}}.Handler()
	response := request(t, handler, http.MethodGet, "/api/v1/diagnostics", http.StatusOK)
	var bundle struct {
		Sanitized bool   `json:"sanitized"`
		Kind      string `json:"kind"`
	}
	decodeResponse(t, response, &bundle)
	if !bundle.Sanitized || bundle.Kind != "impactguard-diagnostics" ||
		strings.Contains(response.Body.String(), "ig-private-origin") || response.Header().Get(snapshotHeader) != "" {
		t.Fatalf("unavailable snapshot did not produce safe diagnostics: %s", response.Body.String())
	}
}
