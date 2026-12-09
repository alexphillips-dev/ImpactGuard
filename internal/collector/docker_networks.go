package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	dockerNetworkLimit      = 500
	dockerNetworkListLimit  = 256 << 10
	dockerNetworkListFormat = `{"ID":{{json .ID}},"Name":{{json .Name}}}`
)

// Docker's local network IDs are hexadecimal. Swarm network IDs use a
// 25-character, lowercase base-36 identifier.
var dockerNetworkID = regexp.MustCompile(`^(?:[0-9a-f]{64}|[0-9a-z]{25})$`)

func collectDockerWithNetworks(ctx context.Context, run commandRunner) (model.Graph, error) {
	graph, err := collectDocker(ctx, run)
	if err == nil {
		observeDockerNetworks(ctx, &graph, run)
	}
	return graph, err
}

// A malformed, missing, or truncated listing cannot establish absence or
// uniqueness. Leave container inspect evidence intact when it is unavailable.
func observeDockerNetworks(ctx context.Context, graph *model.Graph, run commandRunner) {
	timed, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := run(timed, "docker", "network", "ls", "--no-trunc", "--format", dockerNetworkListFormat)
	if err != nil || timed.Err() != nil || len(raw) > dockerNetworkListLimit {
		return
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) > dockerNetworkLimit {
		return
	}
	observedAt := time.Now().UTC().Format(time.RFC3339)
	seen := make(map[string]model.Node, len(lines))
	for _, line := range lines {
		var row struct{ ID, Name string }
		if json.Unmarshal(line, &row) != nil || !dockerNetworkID.MatchString(row.ID) ||
			strings.TrimSpace(row.Name) != row.Name || row.Name == "" || len(row.Name) > 256 ||
			strings.ContainsAny(row.Name, "\x00\r\n\t") {
			return
		}
		id := "docker-network:" + row.ID
		if _, duplicate := seen[id]; duplicate {
			return
		}
		seen[id] = model.Node{ID: id, Kind: "network", Name: row.Name, Attributes: map[string]string{
			"namespace": "docker", model.DockerNetworkInventoryAttribute: "present", model.DockerNetworkObservedAtAttribute: observedAt,
		}}
	}
	for i, node := range graph.Nodes {
		if node.Kind != "network" || node.Attributes["namespace"] != "docker" {
			continue
		}
		if current, found := seen[node.ID]; found {
			graph.Nodes[i] = current
			delete(seen, node.ID)
		} else if id, recorded := strings.CutPrefix(node.ID, "docker-network:"); recorded && dockerNetworkID.MatchString(id) {
			node.Attributes = maps.Clone(node.Attributes)
			node.Attributes[model.DockerNetworkInventoryAttribute] = "missing"
			node.Attributes[model.DockerNetworkObservedAtAttribute] = observedAt
			graph.Nodes[i] = node
		}
	}
	for _, node := range seen {
		graph.Nodes = append(graph.Nodes, node)
	}
	graph.Normalize()
}

// A scoped collector compares the cached raw workload dependencies with fresh
// inspect records before refreshing the optional Engine-wide network list.
func withoutDockerNetworkInventory(graph model.Graph) model.Graph {
	graph.Nodes = slices.Clone(graph.Nodes)
	for i := range graph.Nodes {
		node := &graph.Nodes[i]
		if _, found := node.Attributes[model.DockerNetworkInventoryAttribute]; found {
			node.Attributes = maps.Clone(node.Attributes)
			delete(node.Attributes, model.DockerNetworkInventoryAttribute)
			delete(node.Attributes, model.DockerNetworkObservedAtAttribute)
		}
	}
	return graph
}
