package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestNativeEventStreamsOnlyUseFixedReadOnlyLibvirtSubscriptions(t *testing.T) {
	for source, event := range map[string]string{
		"libvirt-events":                "lifecycle",
		"libvirt-device-added-events":   "device-added",
		"libvirt-device-removed-events": "device-removed",
	} {
		cmd := nativeEventStream(source)
		want := []string{"/usr/bin/stdbuf", "-oL", "/usr/bin/virsh", "--readonly", "--connect", "qemu:///system", "event", "--event", event, "--loop"}
		if cmd == nil || cmd.Path != want[0] || !slices.Equal(cmd.Args, want) || !slices.Contains(cmd.Env, "LC_ALL=C") {
			t.Fatalf("invalid stream for a fixed event: %v", cmd)
		}
	}
	for _, source := range []string{"libvirt-all-events", "libvirt", "--all", "libvirt-device-added-events --all"} {
		if cmd := nativeEventStream(source); cmd != nil {
			t.Fatalf("unrecognized source widened the event surface: %v", cmd)
		}
	}
}

func TestNativeGraphRoundTripsAtImportLimit(t *testing.T) {
	g := model.Graph{
		SchemaVersion: "1.0", Origin: "synthetic", CollectedAt: "2026-12-09T00:00:00Z",
		Nodes: []model.Node{{ID: "fixture", Kind: "service", Name: "Fixture"}}, Edges: []model.Edge{},
	}
	base, err := graph.MarshalNormalized(g)
	if err != nil {
		t.Fatal(err)
	}
	g.Nodes[0].Name += strings.Repeat("a", graph.MaxBytes-len(base))
	var output providerOutput
	if err := writeNativeGraph(&output, g); err != nil || output.data.Len() != graph.MaxBytes {
		t.Fatalf("native output wanted %d bytes, got %d: %v", graph.MaxBytes, output.data.Len(), err)
	}
	if decoded, err := graph.Decode(&output.data); err != nil || len(decoded.Nodes) != 1 || decoded.Nodes[0].Name != g.Nodes[0].Name {
		t.Fatalf("cannot import exact-limit native response: %v", err)
	}

	g.Nodes[0].Name += "a"
	if err := writeNativeGraph(&output, g); !errors.Is(err, graph.ErrNormalizedTooLarge) || output.data.Len() != 0 {
		t.Fatalf("oversized native result should fail before writing: %v", err)
	}
}
