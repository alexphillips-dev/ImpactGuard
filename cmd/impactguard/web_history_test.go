package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func webHistoryFixture(when, mount, label string) model.Graph {
	return model.Graph{
		SchemaVersion: "1.0", Origin: "unraid-host", CollectedAt: when,
		Coverage: []model.Coverage{{Source: "docker", Status: "complete"}, {Source: "storage-path-resolution", Status: "partial"}},
		Nodes: []model.Node{
			{ID: "app", Kind: "container", Name: "Example", Attributes: map[string]string{"private": "hidden-attribute"}},
			{ID: mount, Kind: "storage_path", Name: label},
		},
		Edges: []model.Edge{{From: "app", To: mount, Relation: "mounts", Confidence: "observed",
			Evidence: []model.Evidence{{Source: "docker inspect", Detail: "hidden-evidence", ObservedAt: when}}}},
	}
}

func webHistoryFixtureFrame(t *testing.T, g model.Graph) (string, []byte) {
	t.Helper()
	_, raw, err := history.Canonical(g)
	if err != nil {
		t.Fatal(err)
	}
	id := history.ID(raw)
	frame := binary.BigEndian.AppendUint32([]byte(id), uint32(len(raw)))
	return id, append(frame, raw...)
}

func webHistoryFixtureQuery(t *testing.T, args []string, unavailable uint32, frames ...[]byte) string {
	t.Helper()
	wire := binary.BigEndian.AppendUint32(nil, uint32(len(frames)))
	wire = binary.BigEndian.AppendUint32(wire, unavailable)
	for _, frame := range frames {
		wire = append(wire, frame...)
	}
	var response bytes.Buffer
	if err := runWebQuery(args, bytes.NewReader(wire), &response); err != nil {
		t.Fatal(err)
	}
	return response.String()
}

func TestWebHistoryComparisonProjectsBoundedSemanticChanges(t *testing.T) {
	base, before := webHistoryFixtureFrame(t, webHistoryFixture("2026-12-08T12:00:00Z", "old-mount", "/mnt/old/example"))
	target, after := webHistoryFixtureFrame(t, webHistoryFixture("2026-12-08T13:00:00Z", "new-mount", "/mnt/new/example"))
	var listing history.Listing
	response := webHistoryFixtureQuery(t, []string{"history", ""}, 2, before, after)
	if !strings.HasPrefix(response, "200\n\n") || json.Unmarshal([]byte(strings.TrimPrefix(response, "200\n\n")), &listing) != nil ||
		len(listing.Snapshots) != 2 || listing.Snapshots[0].ID != target || !listing.Snapshots[0].Incomplete || listing.Unavailable != 2 {
		t.Fatalf("unexpected listing: %s", response)
	}
	args := []string{"compare", "base=" + base + "&target=" + target}
	response = webHistoryFixtureQuery(t, args, 0, before, after)
	var result webHistoryReport
	if !strings.HasPrefix(response, "200\n\n") || json.Unmarshal([]byte(strings.TrimPrefix(response, "200\n\n")), &result) != nil || result.BaseSnapshotID != base ||
		result.SnapshotID != target || result.DependencyChangeCount != 2 || result.SuppressedRemovedResources != 1 || result.ResourceChangeCount != 1 || result.DetailsLimited ||
		result.ResourceNames["old-mount"].Name != "/mnt/old/example" || result.ResourceNames["new-mount"].Kind != "storage_path" {
		t.Fatalf("unexpected comparison: %s", response)
	}
	if strings.Contains(response, "hidden-") || strings.Contains(response, `"evidence"`) || strings.Contains(response, `"attributes"`) {
		t.Fatal("comparison leaked detailed snapshot fields")
	}
	for _, change := range result.Dependencies {
		switch change.Change {
		case "added":
			if change.Before != nil || change.After == nil || change.After.ToName != "/mnt/new/example" ||
				len(change.After.Observations) != 1 || change.After.Observations[0] != (historyObservation{
				Source: "docker inspect", ObservedAt: "2026-12-08T13:00:00Z",
			}) {
				t.Fatalf("new relationship lost its safe provenance: %+v", change.After)
			}
		case "removed":
			if change.After != nil || change.Before == nil || change.Before.FromName != "Example" ||
				change.Before.ToName != "/mnt/old/example" || len(change.Before.Observations) != 1 {
				t.Fatalf("old relationship lost its safe provenance: %+v", change.Before)
			}
		default:
			t.Fatalf("unexpected relationship change: %+v", change)
		}
	}
	if response := webHistoryFixtureQuery(t, args, 0, after, before); !strings.HasPrefix(response, "503\n\n") {
		t.Fatal("comparison accepted reordered input frames")
	}
}

func TestWebHistoryProjectionShowsTypedDockerMountModes(t *testing.T) {
	const detail = "volume mount /synthetic-container-destination from /mnt/synthetic-local-path (writable: false)"
	before := model.Edge{From: "fixture", To: "volume", Relation: "mounts", Evidence: []model.Evidence{
		{Source: "docker inspect", Detail: detail},
		{Source: "Operator declaration", Detail: detail},
	}}
	after := before
	after.Evidence = []model.Evidence{{Source: "docker inspect", Detail: strings.Replace(detail, " false)", " true)", 1)}}
	projected := projectHistoryChanges(history.Report{Dependencies: []history.DependencyChange{{
		From: before.From, To: before.To, Relation: before.Relation, Change: "modified", Before: &before, After: &after,
	}}}, nil).Dependencies[0]
	if prior, current := projected.Before.Observations, projected.After.Observations; len(prior) != 2 ||
		prior[0].MountAccess != "read_only" || prior[1].Source != "Operator declaration" || prior[1].MountAccess != "" ||
		len(current) != 1 || current[0].MountAccess != "read_write" {
		t.Fatalf("mode change was not represented with its qualified source: %+v, %+v", prior, current)
	}
	raw, err := json.Marshal(projected)
	if err != nil || bytes.Contains(raw, []byte("synthetic-")) {
		t.Fatalf("typed modes should not copy raw mount detail: %s, %v", raw, err)
	}
}

func TestWebHistoryProjectionAllowsOnlyComparableSettingsAndBoundedObservations(t *testing.T) {
	before := model.Node{ID: "fixture", Kind: "share", Name: "Media", Attributes: map[string]string{
		"storage_primary": "cache", "storage_primary_kind": "pool", "storage_secondary": "old-only",
		"storage_mover": "https://secret.invalid", "private": "hidden-attribute",
	}}
	after := model.Node{ID: "fixture", Kind: "share", Name: "Media", Attributes: map[string]string{
		"storage_primary": "cache_data", "storage_primary_kind": "pool", "storage_mover": "none", "private": "changed-attribute",
	}}
	base := model.Edge{From: "fixture", To: "pool", Evidence: []model.Evidence{
		{Source: "private-source", Detail: "secret-value", ObservedAt: "2026-12-08T10:02:00Z"},
		{Source: "docker inspect", Detail: "hidden-evidence", ObservedAt: "2026-12-08T10:00:00Z"},
		{Source: "docker inspect", Detail: "duplicate-observation", ObservedAt: "2026-12-08T10:00:00Z"},
		{Source: model.LibvirtDefinitionSource, ObservedAt: "invalid-timestamp"},
		{Source: "Unraid Docker template", ObservedAt: "2026-12-08T10:02:00Z"},
		{Source: "Unraid Docker configuration", ObservedAt: "2026-12-08T10:03:00Z"},
		{Source: "Caddy route configuration", ObservedAt: "2026-12-08T10:04:00Z"},
	}}
	report := projectHistoryChanges(history.Report{
		Resources:    []history.ResourceChange{{ID: before.ID, Change: "modified", Before: &before, After: &after}},
		Dependencies: []history.DependencyChange{{From: base.From, To: base.To, Change: "removed", Before: &base}},
	}, nil)
	change := report.Resources[0]
	if len(change.Before.Settings) != 1 || change.Before.Settings["storage_primary"] != "cache" ||
		len(change.After.Settings) != 1 || change.After.Settings["storage_primary"] != "cache_data" {
		t.Fatalf("projection lost a safe comparable setting or included an unverified one: %+v", change)
	}
	if facts := report.Dependencies[0].Before.Observations; len(facts) != 4 ||
		facts[0].Source != "docker inspect" || facts[1].ObservedAt != "" {
		t.Fatalf("unexpected provenance filtering: %+v", facts)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"secret", "private", "old-only", "hidden-evidence", "invalid-timestamp", "Caddy route configuration"} {
		if bytes.Contains(raw, []byte(private)) {
			t.Errorf("comparison exposed filtered data: %s", private)
		}
	}
}

func TestWebHistoryValidatesSelectorsAndSkipsCorruptListingRecords(t *testing.T) {
	base, before := webHistoryFixtureFrame(t, webHistoryFixture("2026-12-08T12:00:00Z", "old-mount", "/mnt/old/example"))
	target, after := webHistoryFixtureFrame(t, webHistoryFixture("2026-12-08T13:00:00Z", "new-mount", "/mnt/new/example"))
	for _, args := range [][]string{
		{"history", "node=app"}, {"compare", "base=" + base + "&target=../../tmp/example"},
		{"compare", "base=" + base + "&target=" + base}, {"compare", "base=" + base + "&target=" + target + "&target=" + base},
		{"compare", "base=" + strings.ToUpper(base) + "&target=" + target},
	} {
		if response := webHistoryFixtureQuery(t, args, 0); !strings.HasPrefix(response, "400\n\n") {
			t.Fatal("accepted an unsafe or ambiguous history request")
		}
	}
	after[len(after)-1] = '!'
	response := webHistoryFixtureQuery(t, []string{"history", ""}, 0, before, after)
	if !strings.HasPrefix(response, "200\n\n") || !strings.Contains(response, `"unavailable":1`) || strings.Contains(response, target) {
		t.Fatalf("corrupt entry remained available: %s", response)
	}
	response = webHistoryFixtureQuery(t, []string{"compare", "base=" + base + "&target=" + target}, 0, before, after)
	if !strings.HasPrefix(response, "503\n\n") {
		t.Fatal("compared a failed snapshot digest")
	}
}

func TestWebHistorySignalsDetailLimits(t *testing.T) {
	source := history.Report{}
	for i := 0; i < webHistoryChangeLimit+1; i++ {
		id := fmt.Sprintf("component-%d", i)
		source.Resources = append(source.Resources, history.ResourceChange{ID: id, Change: "added"})
		source.Dependencies = append(source.Dependencies, history.DependencyChange{From: id, To: "shared", Change: "added"})
	}
	projection := projectHistoryChanges(source, nil)
	if !projection.DetailsLimited || projection.ResourceChangeCount != webHistoryChangeLimit+1 || projection.DependencyChangeCount != webHistoryChangeLimit+1 ||
		len(projection.Resources) != webHistoryChangeLimit || len(projection.Dependencies) != webHistoryChangeLimit || len(projection.ResourceNames) != webHistoryChangeLimit+1 {
		t.Fatalf("unexpected projection bounds: %d resources, %d links, %d labels", len(projection.Resources), len(projection.Dependencies), len(projection.ResourceNames))
	}
}
