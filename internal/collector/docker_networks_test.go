package collector

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestDockerNetworkListingUsesOnlyCurrentIdentities(t *testing.T) {
	c, current, removed := strings.Repeat("c", 64), strings.Repeat("a", 64), strings.Repeat("b", 64)
	overlay := strings.Repeat("z", 25)
	networkList := fmt.Sprintf("{\"ID\":%q,\"Name\":\"bridge\"}\n{\"ID\":%q,\"Name\":\"overlay\"}\n", current, overlay)
	inspect := fmt.Sprintf(`{"Id":%q,"Name":"/test","Running":false,"Networks":{"bridge":{"NetworkID":%q}}}`, c, removed)
	var malformed bool
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch {
		case slices.Equal(args, []string{"container", "ls", "--all", "--quiet", "--no-trunc"}):
			return []byte(c), nil
		case slices.Equal(args, []string{"container", "inspect", "--format", dockerInspectFormat, c}):
			return []byte(inspect), nil
		case slices.Equal(args, []string{"network", "ls", "--no-trunc", "--format", dockerNetworkListFormat}):
			if malformed {
				return []byte(networkList + "{\"ID\":\"bad\",\"Name\":\"bridge\"}\n"), nil
			}
			return []byte(networkList), nil
		default:
			return nil, errors.New("unexpected Docker command")
		}
	}

	ctx := context.Background()
	captured, err := collectDockerWithNetworks(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{current: "present", overlay: "present", removed: "missing"}
	for _, node := range captured.Nodes {
		if node.Kind != "network" {
			continue
		}
		id := strings.TrimPrefix(node.ID, "docker-network:")
		if node.Attributes[model.DockerNetworkInventoryAttribute] != want[id] ||
			node.Attributes[model.DockerNetworkObservedAtAttribute] == "" {
			t.Fatalf("unexpected list assertion: %+v", node)
		}
		delete(want, id)
	}
	if len(want) != 0 || len(captured.Edges) != 1 || captured.Edges[0].To != "docker-network:"+removed ||
		captured.Edges[0].Relation != "configured_for" {
		t.Fatalf("list modified raw references or omitted live networks: %+v", captured)
	}

	malformed = true
	// Targeted refresh keeps an untouched container. A malformed list
	// must clear previously cached assertions even if no container changed.
	refreshed, err := refreshUnraidDockerWithNetworks(ctx, captured, nil, run)
	if err != nil || len(refreshed.Nodes) != 2 || len(refreshed.Edges) != 1 {
		t.Fatalf("targeted refresh failed: %+v, %v", refreshed, err)
	}
	for _, node := range refreshed.Nodes {
		if node.Attributes[model.DockerNetworkInventoryAttribute] != "" || node.Attributes[model.DockerNetworkObservedAtAttribute] != "" {
			t.Fatalf("previous list assertion survived a failed list: %+v", node)
		}
	}
}
