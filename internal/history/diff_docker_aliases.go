package history

import (
	"slices"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// Older captures could publish a Docker template's ID selector as a separate
// network. A verified alias in the current graph allows comparing the same
// saved relationship when the older Engine inventory proves that selection too.
func normalizePriorSavedNetworkAliases(before, after model.Graph) model.Graph {
	if !hasDockerNetworkInventory(before) || !hasDockerNetworkInventory(after) {
		return before
	}
	claims := inventoryAliasClaims(after.Nodes)
	oldNodes, newNodes := nodesByID(before.Nodes), nodesByID(after.Nodes)
	blocked := make(map[string]bool)
	var oldListing []model.Node
	for _, node := range before.Nodes {
		if knownDockerNetwork(node) {
			oldListing = append(oldListing, node)
		}
	}
	for _, edge := range before.Edges {
		blocked[edge.From] = true
		if edge.Relation != "configured_for" || oldNodes[edge.From].Kind != "docker_template" {
			blocked[edge.To] = true
		}
	}
	aliases := make(map[string]string)
	for _, node := range before.Nodes {
		target := claims[node.ID]
		if target == "" || blocked[node.ID] || newNodes[node.ID].ID != "" || node.Kind != "network" ||
			node.Attributes["namespace"] != "docker-template" || node.ID != model.StableID("docker-template-network", node.Name) ||
			!knownDockerNetwork(oldNodes[target]) || !knownDockerNetwork(newNodes[target]) {
			continue
		}
		idPrefix := "docker-network:" + node.Name
		if target == idPrefix || strings.HasPrefix(target, idPrefix) && !slices.ContainsFunc(oldListing, func(candidate model.Node) bool {
			// A full ID or an exact name takes precedence over a prefix.
			return candidate.Name == node.Name || candidate.ID != target && strings.HasPrefix(candidate.ID, idPrefix)
		}) {
			aliases[node.ID] = target
		}
	}
	if len(aliases) == 0 {
		return before
	}
	before.Nodes = slices.DeleteFunc(slices.Clone(before.Nodes), func(node model.Node) bool { return aliases[node.ID] != "" })
	before.Edges = slices.Clone(before.Edges)
	for i := range before.Edges {
		if target := aliases[before.Edges[i].To]; target != "" {
			before.Edges[i].To = target
		}
	}
	return before
}

func knownDockerNetwork(node model.Node) bool {
	return dockerNetworkNode(node) && node.Attributes[model.DockerNetworkInventoryAttribute] == "present"
}
