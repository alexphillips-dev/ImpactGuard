package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestWebQueryUsesOnlyFixedRoutesAndInputStream(t *testing.T) {
	var output bytes.Buffer
	if err := runWebQuery([]string{"graph", ""}, strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(output.String(), "200\n") || !strings.Contains(output.String(), `"nodes":[]`) ||
		!strings.Contains(output.String(), `"origin":"unavailable"`) {
		t.Fatalf("unexpected response: %s", output.String())
	}
	for _, input := range [][]string{{"refresh", ""}, {"../../etc/passwd", ""}, {"graph", strings.Repeat("x", 4097)}} {
		if err := runWebQuery(input, strings.NewReader(""), &output); err == nil {
			t.Fatal("accepted invalid native route")
		}
	}
	if err := runWebQuery([]string{"graph", ""}, strings.NewReader(`{"invalid":"snapshot"}`), &output); err == nil || strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected redacted snapshot error, got %v", err)
	}
}

func TestWebQueryPlannerKeepsSnapshotIdentityOnTheWire(t *testing.T) {
	fixture, err := os.ReadFile("../../fixtures/homelab.json")
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := runWebQuery([]string{"graph", ""}, bytes.NewReader(fixture), &output); err != nil {
		t.Fatal(err)
	}
	graph := strings.SplitN(output.String(), "\n", 3)
	if len(graph) != 3 || graph[0] != "200" || len(graph[1]) != 64 {
		t.Fatal("expected graph status and snapshot ID")
	}
	capture := graph[1]
	for _, tc := range []struct {
		snapshot string
		status   string
		body     string
	}{
		{capture, "200", `"action":"offline_pool"`},
		{strings.Repeat("0", 64), "409", `"code":"snapshot_changed"`},
	} {
		output.Reset()
		query := "node=pool%3Acache_apps&action=offline_pool&snapshot=" + tc.snapshot
		if err := runWebQuery([]string{"planner", query}, bytes.NewReader(fixture), &output); err != nil {
			t.Fatal(err)
		}
		reply := strings.SplitN(output.String(), "\n", 3)
		if len(reply) != 3 || reply[0] != tc.status || reply[1] != capture || !strings.Contains(reply[2], tc.body) {
			t.Fatalf("unexpected Planner response for status %s: %s", tc.status, output.String())
		}
	}
	output.Reset()
	query := "node=pool%3Acache_apps&action=offline_pool&snapshot=" + capture
	if err := runWebQuery([]string{"planner", query, nativeStorageChangingFlag}, bytes.NewReader(fixture), &output); err != nil ||
		!strings.HasPrefix(output.String(), "200\n"+capture+"\n") || !strings.Contains(output.String(), `"storage_changing":true`) {
		t.Fatalf("native storage-change response: %v, %s", err, output.String())
	}
	for _, request := range [][]string{{"graph", "", nativeStorageChangingFlag}, {"history", "", nativeStorageChangingFlag},
		{"planner", query, nativeDiagnosticsFlag}, {"planner", query, nativeStorageChangingFlag, nativeStorageChangingFlag}} {
		if err := runWebQuery(request, bytes.NewReader(fixture), &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted an unrecognized route and flag combination: %v", request)
		}
	}
}

func TestWebQueryAddressesImportedComponent(t *testing.T) {
	const component = "external:Bibliothèque 日 & +"
	snapshot := model.Graph{
		SchemaVersion: "1.0", CollectedAt: "2026-01-01T00:00:00Z", Origin: "synthetic",
		Nodes: []model.Node{{ID: component, Kind: "container", Name: "Test workload"}},
		Edges: []model.Edge{},
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := runWebQuery([]string{"graph", ""}, bytes.NewReader(raw), &output); err != nil {
		t.Fatal(err)
	}
	wire := strings.SplitN(output.String(), "\n", 3)
	if len(wire) != 3 || wire[0] != "200" || len(wire[1]) != 64 {
		t.Fatal("expected a readable graph with a snapshot ID")
	}
	encodedNode := url.Values{"node": {component}}
	steps, err := json.Marshal([]map[string]string{{"node": component, "action": "stop_container"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct {
		name  string
		query url.Values
	}{
		{"impact", encodedNode},
		{"planner", url.Values{"node": {component}, "snapshot": {wire[1]}, "action": {"stop_container"}}},
		{"planner", url.Values{"snapshot": {wire[1]}, "steps": {string(steps)}, "step": {"0"}}},
	} {
		output.Reset()
		if err := runWebQuery([]string{route.name, route.query.Encode()}, bytes.NewReader(raw), &output); err != nil ||
			!strings.HasPrefix(output.String(), "200\n"+wire[1]+"\n") {
			t.Fatalf("could not address imported component through %s: %v, %s", route.name, err, output.String())
		}
	}

	snapshot.Nodes[0].ID = "external\tresource"
	raw, err = json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runWebQuery([]string{"graph", ""}, bytes.NewReader(raw), &output); err == nil || output.Len() != 0 {
		t.Fatal("native query exposed a graph with an unaddressable component")
	}
}

func TestNativeDiagnosticWireSurvivesInvalidSnapshot(t *testing.T) {
	raw, err := json.Marshal(diagnostics.Native{RuntimeState: "ready", SnapshotState: "available"})
	if err != nil {
		t.Fatal(err)
	}
	envelope := binary.BigEndian.AppendUint32(nil, uint32(len(raw)))
	envelope = append(envelope, raw...)
	for _, body := range []string{"", `{"private":"/mnt/secret/HEAD"}`} {
		input := append(append([]byte(nil), envelope...), body...)
		var response bytes.Buffer
		if err := runWebQuery([]string{"diagnostics", "", nativeDiagnosticsFlag, nativeStorageChangingFlag}, bytes.NewReader(input), &response); err != nil {
			t.Fatal(err)
		}
		output := response.String()
		var bundle diagnostics.Bundle
		if !strings.HasPrefix(output, "200\n\n") || strings.Contains(output, "/mnt/secret") ||
			json.Unmarshal([]byte(strings.TrimPrefix(output, "200\n\n")), &bundle) != nil || bundle.Snapshot.State != "invalid" {
			t.Fatalf("unexpected diagnostic response: %s", output)
		}
	}
	for _, size := range []uint32{0, nativeDiagnosticsMax + 1} {
		frame := binary.BigEndian.AppendUint32(nil, size)
		if err := runWebQuery([]string{"diagnostics", "", nativeDiagnosticsFlag}, bytes.NewReader(frame), &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted invalid frame length %d", size)
		}
	}
}
