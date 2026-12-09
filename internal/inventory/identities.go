package inventory

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// The host path is the identity for local bind and volume references. Keep
// block devices, remote paths, and paths that need normalization separate.
func storagePathAliases(paths []model.Node) map[string]string {
	volumeIDs := make(map[string]string)
	bindIDs := make(map[string]string)
	aliases := make(map[string]string)
	for _, node := range paths {
		switch sharedHostMountType(node) {
		case "bind":
			bindIDs[node.Name] = node.ID
		case "volume":
			volumeIDs[node.Name] = node.ID
		}
	}
	for name, volume := range volumeIDs {
		if bind := bindIDs[name]; bind != "" {
			aliases[volume] = bind
		}
	}
	return aliases
}

func sharedHostMountType(node model.Node) string {
	if node.Kind != "storage_path" || !path.IsAbs(node.Name) || path.Clean(node.Name) != node.Name || strings.ContainsRune(node.Name, 0) {
		return ""
	}
	switch node.Attributes["mount_type"] {
	case "", "bind":
		// Docker engine paths already use the bind identity without a
		// workload mount type.
		if node.ID == model.StableID("mount", "bind", node.Name) {
			return "bind"
		}
	case "volume":
		if node.ID == model.StableID("mount", "volume", node.Name) {
			return "volume"
		}
	}
	return ""
}

// Carry last-known physical evidence forward if a current workload refers to
// the exact same host path under its other bind/volume identity.
func carryRetainedStoragePaths(storage *model.Graph, current map[string]string) {
	existing := make(map[string]bool, len(storage.Nodes))
	for _, node := range storage.Nodes {
		existing[node.ID] = true
	}
	aliases := make(map[string]string)
	for i, node := range storage.Nodes {
		if current[node.ID] == node.Name {
			continue
		}
		var mountType string
		switch sharedHostMountType(node) {
		case "bind":
			mountType = "volume"
		case "volume":
			mountType = "bind"
		default:
			continue
		}
		id := model.StableID("mount", mountType, node.Name)
		if current[id] == node.Name && !existing[id] {
			aliases[node.ID] = id
			node.ID = id
			node.Attributes = withIdentityAttribute(node.Attributes, "mount_type", mountType)
			storage.Nodes[i] = node
		}
	}
	rewriteAliasedEndpoints(storage.Edges, aliases)
}

// Reconcile the published graph only. Retain the raw collector identities
// and records for source reuse, future observations, and configuration checks.
func reconcileIdentities(g *model.Graph, pathAliases map[string]string) {
	nodes := make(map[string]model.Node, len(g.Nodes))
	templateTargets := make(map[string]string)
	for i, node := range g.Nodes {
		if target, ok := node.Attributes[model.DockerTemplateNetworkTargetAttribute]; ok {
			// The supplemental collector's hint is used only during this
			// reconciliation. It is never published in the snapshot.
			node.Attributes = maps.Clone(node.Attributes)
			delete(node.Attributes, model.DockerTemplateNetworkTargetAttribute)
			g.Nodes[i] = node
			templateTargets[node.ID] = target
		}
		nodes[node.ID] = node
	}
	aliases := make(map[string]string, len(pathAliases))
	maps.Copy(aliases, pathAliases)
	for _, edge := range g.Edges {
		// Keep an explicit relationship between two identities instead of
		// converting it to an invalid self edge.
		if aliases[edge.From] == edge.To {
			delete(aliases, edge.From)
		}
		if aliases[edge.To] == edge.From {
			delete(aliases, edge.To)
		}
	}
	reconcileDockerNetworks(g, nodes, aliases, templateTargets)

	replaced := make(map[string][]string)
	for alias, canonical := range aliases {
		replaced[canonical] = append(replaced[canonical], alias)
	}
	kept := g.Nodes[:0]
	for _, node := range g.Nodes {
		if aliases[node.ID] != "" {
			continue
		}
		if ids := replaced[node.ID]; len(ids) != 0 {
			slices.Sort(ids)
			raw, _ := json.Marshal(ids)
			node.Attributes = withIdentityAttribute(node.Attributes, model.InventoryAliasesAttribute, string(raw))
		}
		kept = append(kept, node)
	}
	g.Nodes = kept
	rewriteAliasedEndpoints(g.Edges, aliases)
}

func withIdentityAttribute(attributes map[string]string, key, value string) map[string]string {
	result := make(map[string]string, len(attributes)+1)
	maps.Copy(result, attributes)
	result[key] = value
	return result
}

func rewriteAliasedEndpoints(edges []model.Edge, aliases map[string]string) {
	for i, edge := range edges {
		if id := aliases[edge.From]; id != "" {
			edges[i].From = id
		}
		if id := aliases[edge.To]; id != "" {
			edges[i].To = id
		}
	}
}

func reconcileDockerNetworks(g *model.Graph, nodes map[string]model.Node, aliases, templateTargets map[string]string) {
	fresh := slices.IndexFunc(g.Coverage, func(row model.Coverage) bool {
		return row.Source == "docker" && (row.Status == "complete" || row.Status == "partial") && !row.Stale
	})
	if fresh == -1 {
		return
	}
	listedByName := make(map[string]string)
	for _, node := range g.Nodes {
		if node.Kind != "network" || node.Attributes["namespace"] != "docker" ||
			node.Attributes[model.DockerNetworkInventoryAttribute] != "present" {
			continue
		}
		if _, duplicate := listedByName[node.Name]; duplicate {
			listedByName[node.Name] = ""
		} else {
			listedByName[node.Name] = node.ID
		}
	}
	blocked := make(map[string]bool)
	inspectAttachments := make(map[string]bool)
	for i, edge := range g.Edges {
		blocked[edge.From] = true
		target := nodes[edge.To]
		namespace := target.Attributes["namespace"]
		if target.Kind != "network" || namespace != "docker" && namespace != "docker-template" {
			continue
		}
		isDockerObservation := namespace == "docker" &&
			nodes[edge.From].Kind == "container" && edge.Confidence == "observed" &&
			(edge.Relation == "configured_for" || edge.Relation == "attached_to") &&
			slices.ContainsFunc(edge.Evidence, func(ev model.Evidence) bool { return ev.Source == "docker inspect" })
		if isDockerObservation && target.Attributes[model.DockerNetworkInventoryAttribute] == "missing" {
			// The attachment may have been inspected immediately before a
			// network was removed. Preserve the evidence as history for the
			// configured reference, without presenting it as a live endpoint.
			edge.Relation = "configured_for"
			edge.Evidence = append(slices.Clone(edge.Evidence), model.Evidence{
				Source:     model.DockerUnresolvedNetworkEvidenceSource,
				Detail:     "The recorded Docker network ID is absent from the current inventory.",
				ObservedAt: target.Attributes[model.DockerNetworkObservedAtAttribute],
			})
			g.Edges[i] = edge
		} else if isDockerObservation && edge.Relation == "attached_to" {
			inspectAttachments[edge.To] = true
		}
		if edge.Relation != "configured_for" {
			blocked[edge.To] = true
		}
	}
	if g.Coverage[fresh].Status != "complete" {
		return
	}
	for _, node := range g.Nodes {
		if node.Kind != "network" || blocked[node.ID] {
			continue
		}
		targetID := listedByName[node.Name]
		switch node.Attributes["namespace"] {
		case "docker":
			if node.Attributes[model.DockerNetworkInventoryAttribute] != "missing" &&
				node.ID != model.StableID("docker-network-name", node.Name) {
				continue
			}
		case "docker-template":
			if node.ID != model.StableID("docker-template-network", node.Name) {
				continue
			}
			if resolved, ok := templateTargets[node.ID]; ok {
				target, present := nodes[resolved]
				listed := target.Attributes[model.DockerNetworkInventoryAttribute] == "present" && strings.HasPrefix(resolved, "docker-network:"+node.Name)
				inspected := len(listedByName) == 0 && resolved == "docker-network:"+node.Name && inspectAttachments[resolved]
				if !present || target.Kind != "network" || target.Attributes["namespace"] != "docker" ||
					!listed && !inspected {
					continue
				}
				targetID = resolved
			}
		default:
			continue
		}
		if targetID != "" {
			aliases[node.ID] = targetID
		}
	}
}
