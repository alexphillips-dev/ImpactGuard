package collector

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCapturePublishesVerifiedDockerTemplateNetworkAliasesAsOneIdentity(t *testing.T) {
	const name = "MediaLAN"
	cid, nid, eid := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	otherID := nid[:12] + strings.Repeat("d", 52)
	for _, tc := range []struct {
		name, selector                                  string
		ambiguous, unavailable, configuredOnly, partial bool
		wantAlias                                       bool
	}{
		{name: "exact name", selector: name, wantAlias: true},
		{name: "exact ID", selector: nid, wantAlias: true},
		{name: "unique prefix", selector: nid[:12], wantAlias: true},
		{name: "ambiguous prefix", selector: nid[:12], ambiguous: true},
		{name: "prefix without listing", selector: nid[:12], unavailable: true},
		{name: "exact live ID without listing", selector: nid, unavailable: true, wantAlias: true},
		{name: "exact configured-only ID without listing", selector: nid, unavailable: true, configuredOnly: true},
		{name: "exact live ID with partial Docker census", selector: nid, unavailable: true, partial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			template, err := parseDockerTemplate([]byte(`<Container version="2"><Name>example</Name><Network>` + tc.selector + `</Network></Container>`))
			if err != nil {
				t.Fatal(err)
			}
			now, dir := time.Now().UTC(), t.TempDir()
			open := func(name string, _ int64) (*os.File, error) { return os.Open(filepath.Join(dir, name)) }
			providers := inventory.Providers{
				Docker: func(ctx context.Context) (model.Graph, error) {
					return collectDockerWithNetworks(ctx, func(_ context.Context, _ string, args ...string) ([]byte, error) {
						switch args[0] + " " + args[1] {
						case "network ls":
							if tc.unavailable {
								return nil, errors.New("Docker network listing unavailable")
							}
							rows := `{"ID":"` + nid + `","Name":"` + name + `"}`
							if tc.ambiguous {
								rows += "\n" + `{"ID":"` + otherID + `","Name":"OtherLAN"}`
							}
							return []byte(rows), nil
						case "container ls":
							if tc.partial {
								return []byte(cid + "\n" + otherID), nil
							}
							return []byte(cid), nil
						case "container inspect":
							if args[len(args)-1] != cid {
								return nil, errors.New("container disappeared during inspection")
							}
							endpoint := eid
							if tc.configuredOnly {
								endpoint = ""
							}
							return []byte(`{"Id":"` + cid + `","Name":"/example","NetworkMode":"` + name +
								`","Running":true,"Networks":{"` + name + `":{"NetworkID":"` + nid + `","EndpointID":"` + endpoint + `"}}}`), nil
						default:
							return nil, errors.New("unexpected Docker read")
						}
					})
				},
				Libvirt: func(context.Context) (model.Graph, error) {
					return model.Graph{Origin: "libvirt", SchemaVersion: "1.0", CollectedAt: now.Format(time.RFC3339Nano),
						Coverage: []model.Coverage{{Source: "libvirt", Status: "complete"}}}, nil
				},
				DockerTemplates: func(ctx context.Context, observed model.Graph) (model.Graph, error) {
					return collectDockerTemplates(ctx, observed, []dockerTemplate{template}, nil, false)
				},
				Storage: func(ctx context.Context, paths []model.Node) (model.Graph, error) {
					return collectStorage(ctx, paths, fixtureStorageReader(storageTestDisks, storageTestShares, storageTestMounts), nil, nil, nil)
				},
			}
			current, err := inventory.Capture(context.Background(), dir, providers, now, open)
			if err != nil {
				t.Fatal(err)
			}
			templateID := model.StableID("docker-template", "example")
			rawAlias := model.StableID("docker-template-network", tc.selector)
			liveID := "docker-network:" + nid
			aliasListed := false
			live := model.Node{}
			for _, node := range current.Nodes {
				if _, leaked := node.Attributes[model.DockerTemplateNetworkTargetAttribute]; leaked {
					t.Fatalf("internal resolution hint was published: %+v", node)
				}
				aliasListed = aliasListed || node.ID == rawAlias
				if node.ID == liveID {
					live = node
				}
			}
			if aliasListed == tc.wantAlias || live.ID == "" {
				t.Fatalf("unexpected published network identities: %+v", current.Nodes)
			}
			var aliases []string
			_ = json.Unmarshal([]byte(live.Attributes[model.InventoryAliasesAttribute]), &aliases)
			if slices.Contains(aliases, rawAlias) != tc.wantAlias {
				t.Fatalf("unexpected alias proof on the Engine network: %v", aliases)
			}
			savedTarget := rawAlias
			if tc.wantAlias {
				savedTarget = liveID
			}
			runtimeRelation := "attached_to"
			if tc.configuredOnly {
				runtimeRelation = "configured_for"
			}
			if !slices.ContainsFunc(current.Edges, func(edge model.Edge) bool {
				return edge.From == templateID && edge.To == savedTarget && edge.Relation == "configured_for"
			}) || !slices.ContainsFunc(current.Edges, func(edge model.Edge) bool {
				return edge.From == "container:"+cid && edge.To == liveID && edge.Relation == runtimeRelation
			}) || templateAttributes(current, templateID)["network_mode"] != tc.selector {
				t.Fatalf("saved selector or either relationship was lost: %+v", current.Edges)
			}
			if tc.wantAlias && tc.selector != name && !tc.unavailable {
				assertLegacyTemplateAliasComparability(t, current, templateID, rawAlias, tc.selector, liveID, otherID)
			}
		})
	}
}

func assertLegacyTemplateAliasComparability(t *testing.T, current model.Graph, templateID, rawAlias, selector, liveID, otherID string) {
	t.Helper()
	legacy := current
	legacy.Nodes = slices.Clone(current.Nodes)
	legacy.Edges = slices.Clone(current.Edges)
	legacy.Nodes = append(legacy.Nodes, model.Node{ID: rawAlias, Kind: "network", Name: selector,
		Attributes: map[string]string{"namespace": "docker-template"}})
	for i := range legacy.Nodes {
		if legacy.Nodes[i].ID == liveID {
			legacy.Nodes[i].Attributes = maps.Clone(legacy.Nodes[i].Attributes)
			delete(legacy.Nodes[i].Attributes, model.InventoryAliasesAttribute)
		}
	}
	for i := range legacy.Edges {
		if legacy.Edges[i].From == templateID {
			legacy.Edges[i].To = rawAlias
		}
	}
	for _, pair := range [][2]model.Graph{{legacy, current}, {current, legacy}} {
		diff, err := history.Diff(pair[0], pair[1])
		if err != nil || len(diff.Resources) != 0 || len(diff.Dependencies) != 0 {
			t.Fatalf("inventory deduplication appeared as a configuration change: %+v, %v", diff, err)
		}
	}
	if "docker-network:"+selector != liveID {
		legacy.Nodes = append(legacy.Nodes, model.Node{ID: "docker-network:" + otherID, Name: "OtherLAN", Kind: "network",
			Attributes: map[string]string{"namespace": "docker", model.DockerNetworkInventoryAttribute: "present"}})
		for _, pair := range [][2]model.Graph{{legacy, current}, {current, legacy}} {
			diff, err := history.Diff(pair[0], pair[1])
			if err != nil || len(diff.Dependencies) == 0 {
				t.Fatalf("an ambiguous historical selector was treated as the same network: %+v, %v", diff, err)
			}
		}
	}
}
