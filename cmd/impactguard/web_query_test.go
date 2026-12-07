package main

import (
	"bytes"
	"strings"
	"testing"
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
