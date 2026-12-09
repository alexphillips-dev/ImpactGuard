package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCaptureReconcilesReferencesBeforePublication(t *testing.T) {
	now := time.Date(2026, 12, 9, 19, 0, 0, 0, time.UTC)
	capturedAt := now.Format(time.RFC3339)
	const samePath = "/mnt/cache/example"
	const sharePath = "/mnt/user/example"
	live := "docker-network:" + strings.Repeat("a", 64)
	removed := "docker-network:" + strings.Repeat("b", 64)
	nameOnly := model.StableID("docker-network-name", "bridge")
	template := model.StableID("docker-template-network", "bridge")
	vmBridge := model.StableID("network", "libvirt", "bridge", "bridge")
	network := func(id, namespace, observed string) model.Node {
		return model.Node{ID: id, Kind: "network", Name: "bridge", Attributes: map[string]string{
			"namespace": namespace, model.DockerNetworkInventoryAttribute: observed, model.DockerNetworkObservedAtAttribute: capturedAt,
		}}
	}
	path := func(name, kind string) model.Node {
		return model.Node{ID: model.StableID("mount", kind, name), Kind: "storage_path", Name: name,
			Attributes: map[string]string{"mount_type": kind}}
	}
	edge := func(from, to, relation, source, detail string) model.Edge {
		return model.Edge{From: from, To: to, Relation: relation, Confidence: "observed",
			Evidence: []model.Evidence{{Source: source, Detail: detail, ObservedAt: capturedAt}}}
	}
	bind, volume, block, share := path(samePath, "bind"), path(samePath, "volume"), path(samePath, "block"), path(sharePath, "bind")
	var dockerUnavailable bool
	providers := Providers{
		Docker: func(context.Context) (model.Graph, error) {
			if dockerUnavailable {
				return model.Graph{}, errors.New("unavailable Docker fixture")
			}
			g := testSource("docker", now)
			g.Nodes = []model.Node{
				{ID: "container-running", Kind: "container", Name: "running"},
				{ID: "container-stopped", Kind: "container", Name: "stopped"},
				{ID: "container-no-id", Kind: "container", Name: "no-id"},
				network(live, "docker", "present"), network(removed, "docker", "missing"), network(nameOnly, "docker", ""), bind, volume, share,
			}
			g.Edges = []model.Edge{
				edge("container-running", live, "attached_to", "docker inspect", "Live endpoint."),
				edge("container-stopped", removed, "configured_for", "docker inspect", "Stored with old ID."),
				edge("container-no-id", nameOnly, "configured_for", "docker inspect", "Stored by name."),
				edge("container-running", bind.ID, "mounts", "docker inspect", "Bind mount."),
				edge("container-running", volume.ID, "mounts", "docker inspect", "Volume mount."),
			}
			return g, nil
		},
		Libvirt: func(context.Context) (model.Graph, error) {
			g := testSource("libvirt", now)
			g.Nodes = []model.Node{block, {ID: "vm", Name: "VM", Kind: "vm"},
				{ID: vmBridge, Kind: "network", Name: "bridge", Attributes: map[string]string{"manager": "libvirt"}}}
			g.Edges = []model.Edge{edge("vm", vmBridge, "attached_to", "libvirt domain XML", "VM host bridge."),
				edge("vm", block.ID, "disk_on", "libvirt domain XML", "Explicit block device.")}
			return g, nil
		},
		DockerTemplates: func(context.Context, model.Graph) (model.Graph, error) {
			g := testSource("docker-templates", now)
			g.Nodes = []model.Node{network(template, "docker-template", ""), {ID: "template", Name: "saved", Kind: "docker_template"}}
			g.Edges = []model.Edge{edge("template", template, "configured_for", "Unraid Docker template", "Saved network.")}
			return g, nil
		},
		Storage: func(_ context.Context, paths []model.Node) (model.Graph, error) {
			if len(paths) != 3 || slices.ContainsFunc(paths, func(n model.Node) bool { return n.ID == volume.ID }) {
				t.Fatalf("storage got duplicate volume probe or lost a distinct path: %+v", paths)
			}
			g := testSource("unraid-storage", now)
			g.Nodes = []model.Node{{ID: bind.ID, Name: bind.Name, Kind: bind.Kind,
				Attributes: map[string]string{"storage_resolution": "verified"}}}
			return g, nil
		},
	}
	dir := t.TempDir()
	open := fixtureOpener(dir)
	published, err := Capture(context.Background(), dir, providers, now, open)
	if err != nil {
		t.Fatal(err)
	}
	wantNetwork := map[string]bool{live: true, vmBridge: true}
	for _, node := range published.Nodes {
		if node.Kind == "network" {
			if !wantNetwork[node.ID] {
				t.Fatalf("unexpected network: %+v", node)
			}
			delete(wantNetwork, node.ID)
		}
		if node.ID == live {
			var aliases []string
			want := []string{removed, nameOnly, template}
			slices.Sort(want)
			if err := json.Unmarshal([]byte(node.Attributes[model.InventoryAliasesAttribute]), &aliases); err != nil || !slices.Equal(aliases, want) {
				t.Fatalf("unexpected aliases: %v (%v)", aliases, err)
			}
		}
		if node.ID == volume.ID || node.ID == bind.ID && node.Attributes["storage_resolution"] != "verified" {
			t.Fatalf("unexpected path identity or backing: %+v", node)
		}
	}
	if len(wantNetwork) != 0 || len(published.Edges) != 7 {
		t.Fatalf("network or evidence was lost: %+v", published.Edges)
	}
	for _, rel := range published.Edges {
		if rel.To == live {
			want := "configured_for"
			if rel.From == "container-running" {
				want = "attached_to"
			}
			marked := slices.ContainsFunc(rel.Evidence, func(ev model.Evidence) bool { return ev.Source == model.DockerUnresolvedNetworkEvidenceSource })
			if rel.Relation != want || rel.Confidence != "observed" || marked != (rel.From == "container-stopped") {
				t.Fatalf("relationship claims changed: %+v", rel)
			}
		}
		if rel.Relation == "mounts" && (rel.To != bind.ID || len(rel.Evidence) != 2) {
			t.Fatalf("path evidence did not survive merging: %+v", rel)
		}
	}
	generation, err := loadGeneration(open)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := graph.Decode(bytes.NewReader(generation.Sources["docker"]))
	if err != nil || !slices.ContainsFunc(raw.Nodes, func(n model.Node) bool { return n.ID == removed }) ||
		!slices.ContainsFunc(raw.Nodes, func(n model.Node) bool { return n.ID == volume.ID }) {
		t.Fatalf("raw source was canonicalized: %+v (%v)", raw.Nodes, err)
	}
	dockerUnavailable = true
	stale, err := Capture(context.Background(), dir, providers, now.Add(time.Minute), open)
	if err != nil || !slices.ContainsFunc(stale.Nodes, func(node model.Node) bool { return node.ID == removed }) ||
		slices.ContainsFunc(stale.Edges, func(edge model.Edge) bool {
			return slices.ContainsFunc(edge.Evidence, func(ev model.Evidence) bool { return ev.Source == model.DockerUnresolvedNetworkEvidenceSource })
		}) {
		t.Fatalf("stale list was taken as current: %+v (%v)", stale, err)
	}
}

func TestDockerNetworkReconciliationWithholdsAmbiguousAliases(t *testing.T) {
	const name = "fixture"
	stored := "docker-network:" + strings.Repeat("a", 64)
	live1 := "docker-network:" + strings.Repeat("b", 64)
	live2 := "docker-network:" + strings.Repeat("c", 64)
	g := testSource("docker", time.Now())
	g.Nodes = []model.Node{
		{ID: "container", Kind: "container", Name: "container"},
		{ID: model.StableID("docker-template-network", name), Kind: "network", Name: name,
			Attributes: map[string]string{"namespace": "docker-template"}},
	}
	for i, id := range []string{stored, live1, live2} {
		assertion := "present"
		if i == 0 {
			assertion = "missing"
		}
		g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: "network", Name: name, Attributes: map[string]string{
			"namespace": "docker", model.DockerNetworkInventoryAttribute: assertion,
		}})
	}
	g.Edges = []model.Edge{{From: "container", To: stored, Relation: "attached_to", Confidence: "observed",
		Evidence: []model.Evidence{{Source: "docker inspect", Detail: "Endpoint observed before the network disappeared."}}}}
	reconcileIdentities(&g, nil)
	if len(g.Nodes) != 5 || len(g.Edges) != 1 || g.Edges[0].To != stored || g.Edges[0].Relation != "configured_for" ||
		len(g.Edges[0].Evidence) != 2 {
		t.Fatalf("ambiguous reference was rerouted or left as a live endpoint: %+v", g)
	}
}

func TestExactPathAliasRetainsStaleBackingAfterIdentityChanges(t *testing.T) {
	now := time.Date(2026, 12, 9, 19, 0, 0, 0, time.UTC)
	const hostPath = "/mnt/cache/example"
	bind := model.Node{ID: model.StableID("mount", "bind", hostPath), Kind: "storage_path", Name: hostPath}
	volume := model.Node{ID: model.StableID("mount", "volume", hostPath), Kind: "storage_path", Name: hostPath,
		Attributes: map[string]string{"mount_type": "volume"}}
	var enginePath bool
	providers := Providers{
		Docker: func(context.Context) (model.Graph, error) {
			g := testSource("docker", now)
			g.Nodes = []model.Node{volume}
			return g, nil
		},
		Libvirt: func(context.Context) (model.Graph, error) { return testSource("libvirt", now), nil },
		DockerEngine: func(context.Context, model.Graph) (model.Graph, error) {
			g := testSource("docker-engine", now)
			if enginePath {
				g.Nodes = []model.Node{bind}
			}
			return g, nil
		},
		Storage: func(_ context.Context, paths []model.Node) (model.Graph, error) {
			if len(paths) != 1 || paths[0].ID != volume.ID {
				t.Fatalf("unexpected initial storage inputs: %+v", paths)
			}
			g := testSource("unraid-storage", now)
			g.Nodes = []model.Node{{ID: volume.ID, Name: hostPath, Kind: "storage_path", Attributes: map[string]string{
				"mount_type": "volume", "storage_resolution": "verified",
			}}, {ID: "pool:fixture", Name: "cache", Kind: "pool"}}
			g.Edges = []model.Edge{{From: volume.ID, To: "pool:fixture", Relation: "hosted_on", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "kernel mounts", Detail: "Verified from mount ID.", ObservedAt: g.CollectedAt}}}}
			return g, nil
		},
	}
	dir := t.TempDir()
	open := fixtureOpener(dir)
	if _, err := Capture(context.Background(), dir, providers, now, open); err != nil {
		t.Fatal(err)
	}
	enginePath = true
	g, err := CaptureScoped(context.Background(), dir, providers, now.Add(time.Minute), open, Scope{DeferStorage: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(g.Coverage, func(row model.Coverage) bool { return row.Source == "unraid-storage" && row.Stale }) ||
		!slices.ContainsFunc(g.Nodes, func(node model.Node) bool {
			return node.ID == bind.ID && node.Attributes["storage_resolution"] == "verified"
		}) || slices.ContainsFunc(g.Nodes, func(node model.Node) bool { return node.ID == volume.ID }) ||
		!slices.ContainsFunc(g.Edges, func(edge model.Edge) bool { return edge.From == bind.ID && edge.To == "pool:fixture" }) {
		t.Fatalf("carry-forward lost stale evidence or created a duplicate path: %+v", g)
	}
	generation, err := loadGeneration(open)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := graph.Decode(bytes.NewReader(generation.Sources["storage"]))
	if err != nil || !slices.ContainsFunc(raw.Nodes, func(node model.Node) bool { return node.ID == volume.ID }) ||
		slices.ContainsFunc(raw.Nodes, func(node model.Node) bool { return node.ID == bind.ID }) {
		t.Fatalf("carry-forward modified the last complete source: %+v (%v)", raw.Nodes, err)
	}
}

func TestPathAliasesRequireExactSafeHostIdentity(t *testing.T) {
	g := testSource("docker", time.Now())
	for _, name := range []string{"/mnt/cache/example", "/mnt/cache//example", "/mnt/cache/Example"} {
		g.Nodes = append(g.Nodes, model.Node{ID: model.StableID("mount", "bind", name), Kind: "storage_path", Name: name})
	}
	for _, name := range []string{"/mnt/cache/example", "/mnt/cache//example"} {
		g.Nodes = append(g.Nodes, model.Node{ID: model.StableID("mount", "volume", name), Kind: "storage_path", Name: name,
			Attributes: map[string]string{"mount_type": "volume"}})
	}
	reconcileIdentities(&g, storagePathAliases(g.Nodes))
	if len(g.Nodes) != 4 || !slices.ContainsFunc(g.Nodes, func(node model.Node) bool {
		return node.ID == model.StableID("mount", "bind", "/mnt/cache/example") && node.Attributes[model.InventoryAliasesAttribute] != ""
	}) {
		t.Fatalf("exact unverified path was not safely canonicalized: %+v", g.Nodes)
	}
}
