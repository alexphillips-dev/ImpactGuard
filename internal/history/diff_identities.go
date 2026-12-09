package history

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// Compare only the exact bind/volume aliases emitted by inventory. A path
// name, type change, or arbitrary alias on its own cannot resolve identity.
func compareStoragePathAliases(before, after model.Graph) map[string]string {
	result := make(map[string]string)
	if before.Origin != after.Origin {
		return result
	}
	oldNodes, newNodes := nodesByID(before.Nodes), nodesByID(after.Nodes)
	oldClaims, newClaims := inventoryAliasClaims(before.Nodes), inventoryAliasClaims(after.Nodes)
	for _, old := range before.Nodes {
		if _, remains := newNodes[old.ID]; remains || old.Kind != "storage_path" ||
			!path.IsAbs(old.Name) || path.Clean(old.Name) != old.Name || strings.ContainsRune(old.Name, 0) {
			continue
		}
		var counterpart string
		switch {
		case isMountIdentity(old, "bind"):
			counterpart = "volume"
		case isMountIdentity(old, "volume"):
			counterpart = "bind"
		default:
			continue
		}
		id := model.StableID("mount", counterpart, old.Name)
		current := newNodes[id]
		_, alreadyDistinct := oldNodes[id]
		if alreadyDistinct || current.Kind != "storage_path" || current.Name != old.Name || !isMountIdentity(current, counterpart) {
			continue
		}
		prior, priorClaimed := oldClaims[id]
		next, nextClaimed := newClaims[old.ID]
		if priorClaimed && prior != old.ID || nextClaimed && next != id {
			continue
		}
		if priorClaimed || nextClaimed {
			result[old.ID] = id
		}
	}
	return result
}

func isMountIdentity(node model.Node, kind string) bool {
	knownType := node.Attributes["mount_type"]
	return (knownType == "" || knownType == kind) && node.ID == model.StableID("mount", kind, node.Name)
}

func nodesByID(nodes []model.Node) map[string]model.Node {
	index := make(map[string]model.Node, len(nodes))
	for _, node := range nodes {
		index[node.ID] = node
	}
	return index
}

func inventoryAliasClaims(nodes []model.Node) map[string]string {
	claims := make(map[string]string)
	for _, node := range nodes {
		var aliases []string
		raw := node.Attributes[model.InventoryAliasesAttribute]
		if raw == "" || json.Unmarshal([]byte(raw), &aliases) != nil {
			continue
		}
		for _, id := range aliases {
			if owner, seen := claims[id]; seen && owner != node.ID {
				claims[id] = ""
			} else {
				claims[id] = node.ID
			}
		}
	}
	return claims
}
