package diagnostics

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestMissingPathConsumerCountsFollowObservedRelationships(t *testing.T) {
	now := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
	captured := now.Add(-time.Minute).Format(time.RFC3339)
	const private = "fixture-private-missing-path"
	node := func(id, kind, state string) model.Node {
		return model.Node{ID: id, Kind: kind, Name: private, Attributes: map[string]string{"state": state}}
	}
	path := func(id, resolution, reason string) model.Node {
		return model.Node{ID: id, Kind: "storage_path", Name: "/mnt/user/" + private,
			Attributes: map[string]string{"storage_resolution": resolution, model.StorageShareBackingReasonAttribute: reason}}
	}
	graph := model.Graph{
		Origin: "unraid", CollectedAt: captured, SchemaVersion: "1.0",
		Coverage: []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: captured}},
		Nodes: []model.Node{
			node("running", "container", "running"), node("paused", "container", "paused"),
			node("created", "container", "created"), node("exited", "container", "exited"),
			node("dead", "container", "dead"), node("odd", "container", private),
			node("vm", "vm", "shut off"), node("template", "docker_template", ""),
			path("priority-running", "missing", ""),
			path("priority-other", "virtual_share", model.StoragePathMissing),
			path("priority-vm", "missing", ""),
			path("saved-vm-disk", "missing", ""),
			path("stopped-created", "missing", ""),
			path("stopped-exited", "missing", ""),
			path("stopped-dead", "missing", ""),
			path("unknown-container-state", "missing", ""),
			path("saved-template", "virtual_share", model.StoragePathMissing),
			path(private, "missing", ""),
			path("existing", "virtual_share", model.StorageMultipleLocations),
			path("unsupported-reason", "unresolved", model.StoragePathMissing),
		},
	}
	add := func(from, to, relation, confidence string) {
		graph.Edges = append(graph.Edges, model.Edge{
			From: from, To: to, Relation: relation, Confidence: confidence,
			Evidence: []model.Evidence{{Source: "synthetic", Detail: private, ObservedAt: captured}},
		})
	}
	for _, entry := range []struct{ from, to, relation string }{
		{"running", "priority-running", "mounts"}, {"paused", "priority-running", "mounts"},
		{"vm", "priority-running", "disk_on"}, {"exited", "priority-running", "mounts"},
		{"template", "priority-running", "configured_for"},
		{"paused", "priority-other", "mounts"}, {"vm", "priority-other", "disk_on"},
		{"vm", "priority-vm", "disk_on"}, {"exited", "priority-vm", "mounts"},
		{"vm", "saved-vm-disk", "configured_for"},
		{"created", "stopped-created", "mounts"}, {"exited", "stopped-exited", "mounts"},
		{"dead", "stopped-dead", "mounts"}, {"template", "stopped-dead", "configured_for"},
		{"odd", "unknown-container-state", "mounts"},
		{"template", "saved-template", "configured_for"}, {"running", "saved-template", "configured_for"},
		{private, "running", "mounts"}, {"template", private, "mounts"},
		{"running", "existing", "mounts"}, {"running", "unsupported-reason", "mounts"},
	} {
		add(entry.from, entry.to, entry.relation, "observed")
	}
	add("running", "saved-template", "mounts", "inferred")
	add("running", private, "mounts", "inferred")
	add("running", "priority-running", "mounts", "inferred")
	if err := graph.Validate(); err != nil {
		t.Fatal(err)
	}
	detail := Build(graph, nil, 1024, now).InventoryDetail
	want := diagnosticCounts{
		"running_container": 1, "container_other_state": 2, "vm": 2,
		"stopped_container": 3, "saved_template_only": 1, "no_workload_reference": 1,
	}
	if !reflect.DeepEqual(detail.StoragePaths.MissingPathConsumers, want) {
		t.Fatalf("unexpected missing-path consumer summary: %#v", detail.StoragePaths.MissingPathConsumers)
	}
	data, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), private) || strings.Contains(string(data), captured) {
		t.Fatal("inventory detail includes private path, state, ID, or capture time")
	}
}

func TestMissingTemplatePathNeedsCurrentCompleteDockerCoverage(t *testing.T) {
	now := time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)
	at := now.Add(-time.Minute).Format(time.RFC3339)
	old := now.Add(-30 * time.Minute).Format(time.RFC3339)
	future := now.Add(time.Minute).Format(time.RFC3339)
	for _, tc := range []struct {
		name       string
		capturedAt string
		coverage   []model.Coverage
		verified   bool
	}{
		{"current complete", at, []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: at}}, true},
		{"current legacy", at, []model.Coverage{{Source: "docker", Status: "complete"}}, true},
		{"partial source", at, []model.Coverage{{Source: "docker", Status: "partial", ObservedAt: at}}, false},
		{"unavailable source", at, []model.Coverage{{Source: "docker", Status: "unavailable"}}, false},
		{"retained source", at, []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: at, Stale: true}}, false},
		{"aged source", at, []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: old}}, false},
		{"future source", at, []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: future}}, false},
		{"ambiguous source", at, []model.Coverage{{Source: "docker", Status: "complete"}, {Source: "docker", Status: "complete"}}, false},
		{"missing source", at, nil, false},
		{"aged capture", old, []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: at}}, false},
		{"unknown capture", "", []model.Coverage{{Source: "docker", Status: "complete", ObservedAt: at}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := model.Graph{CollectedAt: tc.capturedAt, Coverage: tc.coverage,
				Nodes: []model.Node{{ID: "template", Kind: "docker_template"},
					{ID: "path", Kind: "storage_path", Attributes: map[string]string{"storage_resolution": "missing"}}},
				Edges: []model.Edge{{From: "template", To: "path", Relation: "configured_for", Confidence: "observed"}},
			}
			want := "saved_template_unverified"
			if tc.verified {
				want = "saved_template_only"
			}
			got := describeInventoryDetail(graph, now).StoragePaths.MissingPathConsumers
			if !reflect.DeepEqual(got, diagnosticCounts{want: 1}) {
				t.Fatalf("expected one %s path, got %#v", want, got)
			}
		})
	}
}
