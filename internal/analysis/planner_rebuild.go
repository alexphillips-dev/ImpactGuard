package analysis

import (
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// assessPlannerPool evaluates combined member losses over the pinned capture.
// The unavailable set includes a removed member until its simulated rebuild
// finishes. A new replacement member supplies no redundancy before that step.
func assessPlannerPool(g model.Graph, now time.Time, include bool, selectedID string, unavailable map[string]bool) (state, poolID string) {
	const unknown = "pool_outcome_unknown"
	const available = "pool_expected_available"
	const lost = "pool_expected_unavailable"
	paths := StorageSourceObservation(g, "storage-path-resolution", now)
	topology := StorageSourceObservation(g, "unraid-storage", now).RequireSameTime(paths)
	if !include || topology.state != "current" {
		return unknown, ""
	}
	nodes := make(map[string]model.Node, len(g.Nodes))
	for _, node := range g.Nodes {
		nodes[node.ID] = node
	}
	selected := nodes[selectedID]
	if selected.Kind != "disk" || selected.Attributes["storage_device_class"] != "pool_member" {
		return unknown, ""
	}
	membershipCounts := make(map[string]int)
	for _, edge := range g.Edges {
		if edge.Relation != "pool_member" {
			continue
		}
		membershipCounts[edge.To]++
		if edge.To == selectedID && plannerNativeMemberEdge(edge, topology) {
			poolID = edge.From
		}
	}
	pool := nodes[poolID]
	if membershipCounts[selectedID] != 1 || pool.Kind != "pool" {
		return unknown, ""
	}
	encoded := pool.Attributes[model.StoragePoolFaultModelAttribute]
	fault, ok := model.DecodePoolFaultModel(encoded)
	if !ok || pool.Attributes["storage_health"] != "healthy" || topology.Recorded(fault.ObservedAt) != "current" ||
		topology.Recorded(pool.Attributes[model.PoolMembershipObservedAtAttribute]) != "current" {
		// Older captures record single-loss forecasts only after proving the
		// pool's full membership. Count other losses in that pool before using
		// one of those forecasts. Losses elsewhere do not spend its redundancy.
		if encoded == "" && unavailable[selectedID] {
			for _, edge := range g.Edges {
				if edge.From == poolID && edge.Relation == "pool_member" && edge.To != selectedID && unavailable[edge.To] {
					return unknown, poolID
				}
			}
			state, _ := assessSimulationStorage(g, now, paths, selectedID, "fail_disk", include)
			if state == available || state == lost {
				return state, poolID
			}
		}
		return unknown, poolID
	}
	members := make(map[string]bool)
	for _, edge := range g.Edges {
		if edge.From == poolID && edge.Relation == "pool_member" {
			member := nodes[edge.To]
			if member.Kind != "disk" || member.Attributes["storage_device_class"] != "pool_member" ||
				member.Attributes["storage_health"] != "healthy" || membershipCounts[edge.To] != 1 || !plannerNativeMemberEdge(edge, topology) {
				return unknown, poolID
			}
			members[edge.To] = true
		}
	}
	outcome := available
	for _, group := range fault.Groups {
		failed := 0
		for _, id := range group.Members {
			if !members[id] {
				return unknown, poolID
			}
			delete(members, id)
			if unavailable[id] {
				failed++
			}
		}
		if failed == len(group.Members) || group.Exact && failed > group.ToleratedLosses {
			outcome = lost
		} else if failed > group.ToleratedLosses && outcome != lost {
			outcome = unknown
		}
	}
	if len(members) != 0 {
		return unknown, poolID
	}
	return outcome, poolID
}

func plannerNativeMemberEdge(edge model.Edge, topology StorageObservation) bool {
	if edge.Confidence != "observed" {
		return false
	}
	for _, evidence := range edge.Evidence {
		if evidence.Source == model.NativePoolTopologyEvidenceSource && topology.Recorded(evidence.ObservedAt) == "current" {
			return true
		}
	}
	return false
}
