package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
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
		if err := runWebQuery([]string{"diagnostics", "", nativeDiagnosticsFlag}, bytes.NewReader(input), &response); err != nil {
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
