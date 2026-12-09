package history

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type ResourceChange struct {
	ID     string      `json:"id"`
	Change string      `json:"change"`
	Before *model.Node `json:"before,omitempty"`
	After  *model.Node `json:"after,omitempty"`
}

type DependencyChange struct {
	From       string      `json:"from"`
	To         string      `json:"to"`
	Relation   string      `json:"relation"`
	Confidence string      `json:"confidence"`
	Change     string      `json:"change"`
	Before     *model.Edge `json:"before,omitempty"`
	After      *model.Edge `json:"after,omitempty"`
}

type Report struct {
	BaseSnapshotID                string             `json:"base_snapshot_id"`
	SnapshotID                    string             `json:"snapshot_id"`
	Resources                     []ResourceChange   `json:"resources"`
	Dependencies                  []DependencyChange `json:"dependencies"`
	SuppressedRemovedResources    int                `json:"suppressed_removed_resources"`
	SuppressedRemovedDependencies int                `json:"suppressed_removed_dependencies"`
	Warnings                      []string           `json:"warnings"`
}

func incomplete(coverage []model.Coverage) bool {
	if len(coverage) == 0 {
		return true
	}
	for _, source := range coverage {
		if source.Status != "complete" || source.Stale {
			return true
		}
	}
	return false
}

func sourceNames(g model.Graph) map[string]bool {
	sources := make(map[string]bool, len(g.Coverage))
	for _, coverage := range g.Coverage {
		sources[coverage.Source] = true
	}
	return sources
}

// Diff compares configuration observations. Source coverage changes and stale
// data can hide dependencies, so report additions separately from verified absence.
func Diff(before, after model.Graph) (Report, error) {
	before, oldJSON, err := Canonical(before)
	if err != nil {
		return Report{}, err
	}
	after, newJSON, err := Canonical(after)
	if err != nil {
		return Report{}, err
	}
	report := Report{
		BaseSnapshotID: ID(oldJSON), SnapshotID: ID(newJSON),
		Resources: []ResourceChange{}, Dependencies: []DependencyChange{}, Warnings: []string{},
	}
	before, after, comparableVMs, incomparableVMs := comparableVMDefinitions(before, after)
	canRemove := before.Origin == after.Origin && !incomplete(before.Coverage) && !incomplete(after.Coverage) &&
		maps.Equal(sourceNames(before), sourceNames(after))
	currentDockerCoverage := dockerCoverageComplete(before) && dockerCoverageComplete(after)
	if !completeLibvirtAtCapture(before) || !completeLibvirtAtCapture(after) {
		comparableVMs = nil
	}
	networkInventoryLost, priorAliases := compareDockerNetworkInventory(before, after)
	before, after = normalizePriorSavedNetworkAliases(before, after), normalizePriorSavedNetworkAliases(after, before)
	pathAliases := compareStoragePathAliases(before, after)
	suppressedAttributes := false
	oldTopology, newTopology := storageTopology(before), storageTopology(after)
	addedMembers := verifiedMembershipChanges(newTopology, oldTopology)
	removedMembers := verifiedMembershipChanges(oldTopology, newTopology)
	oldNodes := configurationNodes(before.Nodes, oldTopology, newTopology)
	newNodes := configurationNodes(after.Nodes, newTopology, oldTopology)
	for previousID, currentID := range pathAliases {
		previous, current := oldNodes[previousID], newNodes[currentID]
		// The node's preferred mount identity comes from its consumers.
		// Compare actual bind/volume settings through their edge evidence.
		delete(previous.Attributes, "mount_type")
		delete(current.Attributes, "mount_type")
		delete(oldNodes, previousID)
		oldNodes[currentID] = previous
	}
	for id, old := range oldNodes {
		current, exists := newNodes[id]
		if !exists {
			verified := canRemove || currentDockerCoverage && old.Kind == "container"
			if networkInventoryLost && dockerNetworkNode(old) {
				verified = false
			}
			if poolMemberDisk(old) {
				verified = removedMembers.disks[id]
			}
			if verified {
				report.Resources = append(report.Resources, ResourceChange{ID: id, Change: "removed", Before: &old})
			} else {
				report.SuppressedRemovedResources++
			}
			continue
		}
		changed, suppressed := configurationAttributeChanges(old, current, canRemove, currentDockerCoverage)
		suppressedAttributes = suppressedAttributes || suppressed
		if old.Name != current.Name || old.Kind != current.Kind || old.Criticality != current.Criticality || changed {
			report.Resources = append(report.Resources, ResourceChange{ID: id, Change: "modified", Before: &old, After: &current})
		}
	}
	for id, current := range newNodes {
		if _, exists := oldNodes[id]; !exists && priorAliases[id] == "" && (!poolMemberDisk(current) || addedMembers.disks[id]) {
			report.Resources = append(report.Resources, ResourceChange{ID: id, Change: "added", After: &current})
		}
	}
	sort.Slice(report.Resources, func(i, j int) bool { return report.Resources[i].ID < report.Resources[j].ID })
	diffDependencies(&report, before, after, oldNodes, newNodes, canRemove, currentDockerCoverage, networkInventoryLost,
		priorAliases, pathAliases, addedMembers, removedMembers, comparableVMs)
	if report.SuppressedRemovedResources > 0 || report.SuppressedRemovedDependencies > 0 || suppressedAttributes {
		report.Warnings = append(report.Warnings, "Some missing observations lack current, comparable source coverage. Their removal could not be verified.")
	}
	if incomparableVMs {
		report.Warnings = append(report.Warnings, "Some virtual machine disks and networks could not be compared because the captures show different VM definitions.")
	}
	return report, nil
}

func configurationNodes(nodes []model.Node, ownTopology, otherTopology topologyObservation) map[string]model.Node {
	result := make(map[string]model.Node, len(nodes))
	for _, node := range nodes {
		for _, transient := range []string{
			"unraid_api_array_state", "unraid_api_disk_status", "unraid_api_docker_state", "unraid_api_vm_state",
			"storage_health", "storage_array_access", "storage_smart", "storage_smart_observed_at", "storage_topology_observed_at", "storage_member_outcome",
			model.PoolMembershipObservedAtAttribute, model.StoragePoolFaultModelAttribute,
			model.DockerNetworkInventoryAttribute, model.DockerNetworkObservedAtAttribute, model.InventoryAliasesAttribute,
			model.VMSavedDefinitionAttribute,
		} {
			delete(node.Attributes, transient)
		}
		switch node.Kind {
		case "container":
			delete(node.Attributes, "state")
			delete(node.Attributes, "ports_live")
			delete(node.Attributes, "uptime")
		case "vm":
			delete(node.Attributes, "state")
		case "pool", "disk":
			delete(node.Attributes, "mount_state")
			delete(node.Attributes, "health")
			if node.Kind == "pool" {
				own, other := ownTopology.pools[node.ID], otherTopology.pools[node.ID]
				if !own.checked || !other.checked {
					delete(node.Attributes, "storage_members")
				}
				if !own.checked || !other.checked || own.profile == "" || other.profile == "" {
					delete(node.Attributes, "storage_redundancy")
				}
			} else if poolMemberDisk(node) {
				delete(node.Attributes, "storage_redundancy")
			}
		case "storage_path":
			for _, observation := range []string{
				"storage_resolution", "storage_existing_parent", "storage_missing_suffix", "storage_resolved_path",
				"storage_mount_kind", "storage_mount_point", "storage_backing_reported", "storage_backing_candidates",
				model.StorageUnresolvedReasonAttribute, model.StorageShareBackingReasonAttribute, model.StorageFileVerificationAttribute,
			} {
				delete(node.Attributes, observation)
			}
		case "share":
			delete(node.Attributes, "exclusive")
		}
		result[node.ID] = node
	}
	return result
}

func configurationAttributeChanges(old, current model.Node, canRemove, currentDockerCoverage bool) (changed, suppressed bool) {
	if canRemove {
		return !maps.Equal(old.Attributes, current.Attributes), false
	}
	for key, value := range current.Attributes {
		if previous, found := old.Attributes[key]; !found || value != previous {
			changed = true
		}
	}
	for key := range old.Attributes {
		if _, found := current.Attributes[key]; found {
			continue
		}
		// Docker inspect omits this attribute when the container has no configured ports.
		if currentDockerCoverage && old.Kind == "container" && current.Kind == "container" && key == "ports_configured" {
			changed = true
		} else {
			suppressed = true
		}
	}
	return changed, suppressed
}

type dependencyKey struct{ from, to, relation, confidence string }

type dependencyFacts struct {
	edge  model.Edge
	facts map[model.Evidence]bool
}

func diffDependencies(report *Report, before, after model.Graph, oldNodes, newNodes map[string]model.Node,
	canRemove, currentDockerCoverage, networkInventoryLost bool, priorAliases, pathAliases map[string]string, addedMembers, removedMembers membershipChanges,
	comparableVMs map[string]vmProjection,
) {
	old, current := configurationEdges(before, pathAliases), configurationEdges(after, nil)
	for key, previous := range old {
		present, exists := current[key]
		change := DependencyChange{From: key.from, To: key.to, Relation: key.relation, Confidence: key.confidence, Before: &previous.edge}
		vmVerified := comparableVMs[key.from] != legacyVMProjection &&
			verifiedVMRemoval(key, previous, current, oldNodes, newNodes, comparableVMs[key.from])
		if !exists {
			dockerVerified := currentDockerCoverage && verifiedDockerRemoval(key, previous, current, oldNodes, newNodes)
			verified := canRemove || dockerVerified || vmVerified
			_, workloadStillPresent := newNodes[key.from]
			if networkInventoryLost && dockerNetworkNode(oldNodes[key.to]) && (workloadStillPresent || !dockerVerified) {
				verified = false
			}
			if key.relation == "pool_member" {
				verified = removedMembers.links[poolMembershipKey{key.from, key.to}]
			}
			if verified {
				change.Change = "removed"
				report.Dependencies = append(report.Dependencies, change)
			} else {
				report.SuppressedRemovedDependencies++
			}
			continue
		}
		canRemoveFacts := canRemove || vmVerified || currentDockerCoverage && key.relation == "mounts" &&
			verifiedDockerRemoval(key, previous, current, oldNodes, newNodes)
		if changedFacts(previous.facts, present.facts, canRemoveFacts) {
			change.Change = "modified"
			change.After = &present.edge
			report.Dependencies = append(report.Dependencies, change)
		}
	}
	for key, present := range current {
		if previousTarget := priorAliases[key.to]; previousTarget != "" {
			previousKey := key
			previousKey.to = previousTarget
			if _, existed := old[previousKey]; existed {
				continue
			}
		}
		if _, exists := old[key]; !exists &&
			(key.relation != "pool_member" || addedMembers.links[poolMembershipKey{key.from, key.to}]) {
			report.Dependencies = append(report.Dependencies, DependencyChange{
				From: key.from, To: key.to, Relation: key.relation, Confidence: key.confidence, Change: "added", After: &present.edge,
			})
		}
	}
	sort.Slice(report.Dependencies, func(i, j int) bool {
		a, b := report.Dependencies[i], report.Dependencies[j]
		return slices.Compare(
			[]string{a.From, a.To, a.Relation, a.Confidence},
			[]string{b.From, b.To, b.Relation, b.Confidence},
		) < 0
	})
}

func dockerNetworkNode(node model.Node) bool {
	return node.Kind == "network" && node.Attributes["namespace"] == "docker"
}

func hasDockerNetworkInventory(g model.Graph) bool {
	return dockerCoverageComplete(g) && slices.ContainsFunc(g.Nodes, func(node model.Node) bool {
		return dockerNetworkNode(node) && node.Attributes[model.DockerNetworkInventoryAttribute] == "present"
	})
}

func compareDockerNetworkInventory(before, after model.Graph) (bool, map[string]string) {
	if !hasDockerNetworkInventory(before) || hasDockerNetworkInventory(after) {
		return false, nil
	}
	unconfirmed := make(map[string]bool)
	for _, node := range after.Nodes {
		if node.Kind == "network" && (node.Attributes["namespace"] == "docker" || node.Attributes["namespace"] == "docker-template") &&
			node.Attributes[model.DockerNetworkInventoryAttribute] != "present" {
			unconfirmed[node.ID] = true
		}
	}
	// A reference can reappear under its original ID when the Engine list is
	// unavailable. Use prior aliases to suppress duplicate additions only.
	aliases := make(map[string]string)
	for _, node := range before.Nodes {
		if !dockerNetworkNode(node) || node.Attributes[model.DockerNetworkInventoryAttribute] != "present" {
			continue
		}
		var ids []string
		if json.Unmarshal([]byte(node.Attributes[model.InventoryAliasesAttribute]), &ids) == nil {
			for _, id := range ids {
				if unconfirmed[id] {
					aliases[id] = node.ID
				}
			}
		}
	}
	return true, aliases
}

func dockerCoverageComplete(g model.Graph) bool {
	if g.Origin != "unraid-host" {
		return false
	}
	found := false
	for _, row := range g.Coverage {
		if row.Source == "docker" {
			if found || row.Status != "complete" || row.Stale {
				return false
			}
			found = true
		}
	}
	return found
}

func verifiedDockerRemoval(key dependencyKey, prior dependencyFacts, current map[dependencyKey]dependencyFacts, oldNodes, newNodes map[string]model.Node) bool {
	newSource, survives := newNodes[key.from]
	if key.confidence != "observed" || oldNodes[key.from].Kind != "container" || survives && newSource.Kind != "container" {
		return false
	}
	oldTarget := oldNodes[key.to]
	switch key.relation {
	case "mounts":
		if oldTarget.Kind != "storage_path" {
			return false
		}
	case model.WorkloadNetworkMembershipRelation:
		if oldTarget.Kind != "network" || oldTarget.Attributes["namespace"] != "docker" {
			return false
		}
	case "shares_network_namespace":
		if survives || oldTarget.Kind != "container" {
			return false
		}
	default:
		return false
	}
	if !dockerInspectionFacts(prior.facts) {
		return false
	}
	if present, exists := current[key]; exists && (newNodes[key.to].Kind != oldTarget.Kind || !dockerInspectionFacts(present.facts)) {
		return false
	}
	// A relationship with weaker confidence still exists in the new capture.
	key.confidence = "inferred"
	_, mayRemain := current[key]
	return !mayRemain
}

func dockerInspectionFacts(facts map[model.Evidence]bool) bool {
	for fact := range facts {
		if fact.Source != "docker inspect" {
			return false
		}
	}
	return len(facts) > 0
}

func configurationEdges(g model.Graph, aliases map[string]string) map[dependencyKey]dependencyFacts {
	nodes := nodesByID(g.Nodes)
	edges := make(map[dependencyKey]dependencyFacts, len(g.Edges))
	for _, edge := range g.Edges {
		key := dependencyKey{edge.From, edge.To, edge.Relation, edge.Confidence}
		from, to := nodes[edge.From], nodes[edge.To]
		if edge.Relation == "hosted_on" && from.Kind == "storage_path" && (to.Kind == "pool" || to.Kind == "disk") {
			// This edge describes measured backing, not the configured workload path.
			continue
		}
		networkRelation := model.IsWorkloadNetworkMembership(edge.Relation, from.Kind, to.Kind)
		dockerNetwork := networkRelation && from.Kind == "container" && to.Attributes["namespace"] == "docker"
		libvirtNetwork := networkRelation && from.Kind == "vm" && to.Attributes["manager"] == "libvirt" &&
			!slices.ContainsFunc(edge.Evidence, func(e model.Evidence) bool { return e.Source != model.LibvirtDefinitionSource })
		if from.Kind == "vm" && to.Kind == "storage_path" && edge.Relation == "configured_for" &&
			!slices.ContainsFunc(edge.Evidence, func(e model.Evidence) bool { return !savedVMFact(e) }) {
			key.relation = "disk_on"
		} else if dockerNetwork || libvirtNetwork {
			key.relation = model.WorkloadNetworkMembershipRelation
		}
		if id := aliases[key.from]; id != "" {
			key.from = id
		}
		if id := aliases[key.to]; id != "" {
			key.to = id
		}
		record, exists := edges[key]
		if !exists {
			record = dependencyFacts{edge: edge, facts: map[model.Evidence]bool{}}
			record.edge.Relation = key.relation
			record.edge.Evidence = nil
		}
		record.edge.Evidence = append(record.edge.Evidence, edge.Evidence...)
		for _, evidence := range edge.Evidence {
			if evidence.Source == model.DockerUnresolvedNetworkEvidenceSource {
				continue
			}
			evidence.ObservedAt = ""
			switch {
			case dockerNetwork && evidence.Source == "docker inspect":
				// A container stop can retain the same network assignment without an active endpoint.
				evidence.Detail = "Docker network membership"
			case evidence.Source == model.LibvirtDefinitionSource:
				// Running and stopped domains may report the same fact from different views.
				evidence.Detail = strings.TrimSuffix(evidence.Detail, model.VMCurrentDefinitionSuffix)
				evidence.Detail = strings.TrimSuffix(evidence.Detail, model.VMSavedDefinitionSuffix)
			}
			record.facts[evidence] = true
		}
		edges[key] = record
	}
	return edges
}

func changedFacts(old, current map[model.Evidence]bool, canRemove bool) bool {
	if canRemove {
		return !maps.Equal(old, current)
	}
	for fact := range current {
		if !old[fact] {
			return true
		}
	}
	return false
}
