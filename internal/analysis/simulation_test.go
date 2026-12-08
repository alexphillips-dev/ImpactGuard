package analysis

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestSimulatePoolTracesExactRelationshipsWithoutChangingSnapshot(t *testing.T) {
	g := fixture()
	g.Nodes = append(g.Nodes,
		model.Node{ID: "template", Kind: "docker_template", Name: "saved template"},
		model.Node{ID: "backup", Kind: "backup", Name: "backup record"},
	)
	g.Edges = append(g.Edges,
		model.Edge{From: "db", To: "pool", Relation: "mounts", Confidence: "inferred"},
		model.Edge{From: "template", To: "pool", Relation: "configured_for", Confidence: "observed"},
		model.Edge{From: "backup", To: "pool", Relation: "protected_by", Confidence: "observed"},
		model.Edge{From: "db", To: "web", Relation: "requires", Confidence: "observed"},
	)
	before, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Simulate(g, "pool", "offline_pool")
	if err != nil {
		t.Fatal(err)
	}
	wantComponents := []SimulationComponent{{"db", "affected"}, {"maybe", "uncertain"}, {"web", "affected"}}
	if !slices.Equal(result.Components, wantComponents) || result.Report.Scenario != "failure" || result.StorageOutcomeUnknown {
		t.Fatalf("unexpected simulated impacts: %+v", result)
	}
	wantConnections := []SimulationRelationship{
		{Hop{"db", "pool", "mounts", "inferred"}, "uncertain"},
		{Hop{"db", "pool", "mounts", "observed"}, "broken"},
		{Hop{"maybe", "web", "requires", "inferred"}, "uncertain"},
		{Hop{"web", "db", "requires", "observed"}, "affected"},
	}
	if !slices.Equal(result.Relationships, wantConnections) {
		t.Fatalf("unexpected simulated relationships: got %+v, want %+v", result.Relationships, wantConnections)
	}
	if len(result.Report.Impacts[0].Evidence) == 0 {
		t.Fatal("simulation lost captured impact evidence")
	}
	after, err := json.Marshal(g)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("snapshot changed during simulation: %v", err)
	}
}

func TestSimulatePoolVerifiesOnlyPartOfOrdinarySharePaths(t *testing.T) {
	const observed = "2026-12-08T16:25:30.123Z"
	someOnPool := model.StorageFileVerification{
		ObservedAt: observed, Verified: 5, MultipleLocations: 2, Unverified: 1,
		Pools: []model.StoragePoolFileCount{{PoolID: "pool", Files: 2}, {PoolID: "other", Files: 1}},
	}
	noneOnPool := model.StorageFileVerification{ObservedAt: observed, Verified: 3, Complete: true}
	sharePath := func(id string, proof model.StorageFileVerification) model.Node {
		return model.Node{ID: id, Kind: "storage_path", Name: "/mnt/user/share/" + id,
			Attributes: map[string]string{"storage_resolution": "virtual_share", model.StorageFileVerificationAttribute: proof.Encode()}}
	}
	graph := model.Graph{
		Origin: "unraid-host", CollectedAt: "2026-12-08T16:25:00Z",
		Nodes: []model.Node{
			{ID: "app", Kind: "container", Name: "app"},
			{ID: "pool", Kind: "pool", Name: "cache"},
			{ID: "other", Kind: "pool", Name: "cache2"},
			{ID: "direct", Kind: "storage_path", Name: "/mnt/cache/share"},
			sharePath("mixed", someOnPool),
			sharePath("surviving", noneOnPool),
			sharePath("unconnected", someOnPool),
		},
		Edges: []model.Edge{
			{From: "app", To: "mixed", Relation: "mounts", Confidence: "observed"},
			{From: "direct", To: "pool", Relation: "hosted_on", Confidence: "observed"},
			{From: "mixed", To: "pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "surviving", To: "pool", Relation: "hosted_on", Confidence: "inferred"},
			{From: "mixed", To: "other", Relation: "hosted_on", Confidence: "inferred"},
		},
		Coverage: []model.Coverage{
			{Source: "storage-path-resolution", Status: "partial", Reason: "storage_backing_unresolved", ObservedAt: observed},
		},
	}
	result, err := Simulate(graph, "pool", "offline_pool")
	if err != nil {
		t.Fatal(err)
	}
	wantVerification := []PoolPathVerification{
		{PathID: "mixed", ObservedAt: observed, FilesOnPool: 2, FilesElsewhere: 3, MultipleLocations: 2, Unverified: 1},
		{PathID: "surviving", ObservedAt: observed, FilesElsewhere: 3, Complete: true},
	}
	if !slices.Equal(result.StorageVerification, wantVerification) {
		t.Fatalf("unexpected path verification: %+v", result.StorageVerification)
	}
	wantComponents := []SimulationComponent{
		{"app", "partial"}, {"direct", "affected"}, {"mixed", "partial"}, {"surviving", "uncertain"},
	}
	if !slices.Equal(result.Components, wantComponents) || result.Report.ObservedCount != 1 || result.Report.InferredCount != 3 {
		t.Fatalf("file proof did not reach the mount consumer without changing report confidence: %+v", result)
	}
	wantRelationships := []SimulationRelationship{
		{Hop{"app", "mixed", "mounts", "observed"}, "partial"},
		{Hop{"direct", "pool", "hosted_on", "observed"}, "broken"},
		{Hop{"mixed", "pool", "hosted_on", "inferred"}, "partial"},
		{Hop{"surviving", "pool", "hosted_on", "inferred"}, "uncertain"},
	}
	if !slices.Equal(result.Relationships, wantRelationships) || graph.Edges[2].Confidence != "inferred" {
		t.Fatalf("partial file proof changed a backing relation: %+v", result.Relationships)
	}
	legacy := graph
	legacy.Edges = legacy.Edges[:len(legacy.Edges)-1]
	invalidProof, err := Simulate(legacy, "pool", "offline_pool")
	if err != nil || !slices.Equal(invalidProof.StorageVerification, wantVerification[1:]) || invalidProof.Components[2].State != "uncertain" {
		t.Fatalf("proof referencing an unmatched pool was accepted: %+v, %v", invalidProof, err)
	}
	ambiguous := graph
	ambiguous.Coverage = append(slices.Clone(graph.Coverage), graph.Coverage[0])
	duplicateSource, err := Simulate(ambiguous, "pool", "offline_pool")
	if err != nil || len(duplicateSource.StorageVerification) != 0 {
		t.Fatalf("proof referencing ambiguous coverage was accepted: %+v, %v", duplicateSource, err)
	}

	withoutVerification, err := SimulateWithStorageVerification(graph, "pool", "offline_pool", false)
	if err != nil || len(withoutVerification.StorageVerification) != 0 || withoutVerification.Components[2].State != "uncertain" ||
		withoutVerification.Relationships[2].State != "uncertain" {
		t.Fatalf("disabled verification still affected the result: %+v, %v", withoutVerification, err)
	}
	stop, err := Simulate(graph, "app", "stop_container")
	if err != nil || len(stop.StorageVerification) != 0 {
		t.Fatalf("pool-specific verification leaked into another scenario: %+v, %v", stop, err)
	}

	for _, coverage := range []model.Coverage{
		{Source: "storage-path-resolution", Status: "partial", ObservedAt: observed, Stale: true},
		{Source: "storage-path-resolution", Status: "unavailable", ObservedAt: observed},
		{Source: "storage-path-resolution", Status: "complete", ObservedAt: "2026-12-08T16:26:30Z"},
		{Source: "storage-path-resolution", Status: "complete"},
	} {
		graph.Coverage[0] = coverage
		result, err := Simulate(graph, "pool", "offline_pool")
		if err != nil || len(result.StorageVerification) != 0 || result.Components[2].State != "uncertain" ||
			result.Relationships[2].State != "uncertain" {
			t.Errorf("retained or mismatched evidence affected Planner for %+v: %+v, %v", coverage, result, err)
		}
	}
	graph.CollectedAt = "2026-12-08T16:26:00Z"
	graph.Coverage[0] = model.Coverage{Source: "storage-path-resolution", Status: "partial", ObservedAt: observed}
	reused, err := Simulate(graph, "pool", "offline_pool")
	if err != nil || !slices.Equal(reused.StorageVerification, wantVerification) {
		t.Fatalf("a workload-only capture lost current storage verification: %+v, %v", reused, err)
	}
	graph.CollectedAt = "2026-12-08T16:45:00Z"
	retained, err := Simulate(graph, "pool", "offline_pool")
	if err != nil || len(retained.StorageVerification) != 0 {
		t.Fatalf("expired file verification affected Planner: %+v, %v", retained, err)
	}
}

func TestSimulateContainerStopAndRemovalPreserveOtherResources(t *testing.T) {
	g := model.Graph{Nodes: []model.Node{
		{ID: "app", Kind: "container", Name: "app"},
		{ID: "peer", Kind: "container", Name: "peer"},
		{ID: "proxy", Kind: "service", Name: "proxy"},
		{ID: "net", Kind: "network", Name: "net"},
		{ID: "appdata", Kind: "storage_path", Name: "/mnt/cache/appdata/example"},
		{ID: "template", Kind: "docker_template", Name: "saved app template"},
	}, Edges: []model.Edge{
		{From: "app", To: "net", Relation: "attached_to", Confidence: "observed"},
		{From: "app", To: "net", Relation: "configured_for", Confidence: "observed"},
		{From: "app", To: "appdata", Relation: "mounts", Confidence: "observed"},
		{From: "peer", To: "net", Relation: "attached_to", Confidence: "observed"},
		{From: "proxy", To: "app", Relation: "routes_to", Confidence: "inferred"},
		{From: "template", To: "app", Relation: "configured_for", Confidence: "observed"},
	}}
	for _, tc := range []struct {
		action      string
		scenario    string
		connections []SimulationRelationship
	}{
		{"stop_container", "failure", []SimulationRelationship{
			{Hop{"app", "net", "attached_to", "observed"}, "broken"},
			{Hop{"proxy", "app", "routes_to", "inferred"}, "uncertain"},
		}},
		{"remove_container", "remove", []SimulationRelationship{
			{Hop{"app", "appdata", "mounts", "observed"}, "broken"},
			{Hop{"app", "net", "attached_to", "observed"}, "broken"},
			{Hop{"proxy", "app", "routes_to", "inferred"}, "uncertain"},
		}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			result, err := Simulate(g, "app", tc.action)
			if err != nil || result.Action != tc.action || result.Report.Scenario != tc.scenario {
				t.Fatalf("unexpected simulation: %+v, %v", result, err)
			}
			if !slices.Equal(result.Relationships, tc.connections) {
				t.Fatalf("unexpected relationships: got %+v, want %+v", result.Relationships, tc.connections)
			}
			if !slices.Equal(result.Components, []SimulationComponent{{"proxy", "uncertain"}}) {
				t.Fatalf("shared or saved resources were treated as impacted: %+v", result.Components)
			}
		})
	}
}

func TestSimulateDiskConditionsDependOnArraySlotAvailability(t *testing.T) {
	const observed = "2026-12-08T16:25:30Z"
	g := model.Graph{Origin: "unraid-host", CollectedAt: observed, Nodes: []model.Node{
		{ID: "disk", Kind: "disk", Name: "disk1"},
		{ID: "pool", Kind: "pool", Name: "cache"},
		{ID: "direct", Kind: "storage_path", Name: "/mnt/disk1/example", Attributes: map[string]string{"storage_resolution": "verified"}},
		{ID: "virtual", Kind: "storage_path", Name: "/mnt/user/example", Attributes: map[string]string{"storage_resolution": "virtual_share"}},
		{ID: "app", Kind: "container", Name: "app"},
	}, Edges: []model.Edge{
		{From: "app", To: "direct", Relation: "mounts", Confidence: "observed"},
		{From: "direct", To: "disk", Relation: "hosted_on", Confidence: "observed"},
		{From: "virtual", To: "disk", Relation: "hosted_on", Confidence: "inferred"},
	}, Coverage: []model.Coverage{
		{Source: "unraid-storage", Status: "complete", ObservedAt: observed},
		{Source: "storage-path-resolution", Status: "partial", Reason: "storage_backing_unresolved", ObservedAt: observed},
	}}
	failed, err := Simulate(g, "disk", "fail_disk")
	if err != nil || !failed.StorageOutcomeUnknown || failed.Report.CoverageState != "partial" {
		t.Fatalf("failed disk uncertainty was lost: %+v, %v", failed, err)
	}
	for _, item := range failed.Components {
		if item.State != "uncertain" {
			t.Fatalf("disk failure asserted certain loss of %s", item.ID)
		}
	}
	for _, item := range failed.Relationships {
		if item.State != "uncertain" {
			t.Fatalf("disk failure asserted certain loss of %+v", item)
		}
	}
	removed, err := Simulate(g, "disk", "remove_disk")
	if err != nil || !removed.StorageOutcomeUnknown || removed.Report.Scenario != "remove" {
		t.Fatalf("disk removal lost its scenario or uncertainty: %+v, %v", removed, err)
	}
	want := []SimulationRelationship{
		{Hop{"app", "direct", "mounts", "observed"}, "affected"},
		{Hop{"direct", "disk", "hosted_on", "observed"}, "broken"},
		{Hop{"virtual", "disk", "hosted_on", "inferred"}, "uncertain"},
	}
	if !slices.Equal(removed.Relationships, want) {
		t.Fatalf("unexpected disk removal simulation: got %+v, want %+v", removed.Relationships, want)
	}
	g.Coverage[1].ObservedAt = ""
	unknownBacking, err := Simulate(g, "disk", "remove_disk")
	if err != nil || len(unknownBacking.Relationships) != len(want) || unknownBacking.Relationships[1].State != "uncertain" {
		t.Fatalf("disk removal assumed an unconfirmed native backing: %+v, %v", unknownBacking, err)
	}
}

func TestSimulateOverlayDoesNotDependOnDetailedReportLimits(t *testing.T) {
	g := model.Graph{Nodes: []model.Node{{ID: "pool", Kind: "pool", Name: "cache"}}}
	const depth = maxDetailedImpacts + 10
	parent := "pool"
	for i := range depth {
		id := fmt.Sprintf("service-%03d", i)
		g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: "service", Name: id})
		g.Edges = append(g.Edges, model.Edge{From: id, To: parent, Relation: "requires", Confidence: "observed"})
		parent = id
	}
	result, err := Simulate(g, "pool", "offline_pool")
	if err != nil || !result.Report.DetailsLimited || len(result.Report.Impacts) != maxDetailedImpacts ||
		len(result.Components) != depth || len(result.Relationships) != depth {
		t.Fatalf("large overlay was incomplete: components=%d relationships=%d report=%d, %v", len(result.Components), len(result.Relationships), len(result.Report.Impacts), err)
	}
}

func TestSimulateRejectsUnknownActionTargetOrUnsupportedKind(t *testing.T) {
	for _, tc := range []struct{ action, id string }{
		{"failure", "db"}, {"stop_container", "missing"}, {"remove_disk", "pool"}, {"offline_pool", "db"},
	} {
		if _, err := Simulate(fixture(), tc.id, tc.action); err == nil {
			t.Errorf("accepted %s for %s", tc.action, tc.id)
		}
	}
	result, err := Simulate(fixture(), "other", "stop_container")
	if err != nil || result.Components == nil || result.Relationships == nil || len(result.Components)+len(result.Relationships) != 0 {
		t.Fatalf("unexpected empty overlay: %+v, %v", result, err)
	}
}
