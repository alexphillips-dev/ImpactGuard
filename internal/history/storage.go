package history

import (
	"slices"
	"strconv"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type poolMembershipKey struct{ pool, member string }

type poolObservation struct {
	name, profile string
	memberCount   int
	checked       bool
}

type topologyObservation struct {
	origin  string
	at      time.Time
	pools   map[string]poolObservation
	members map[poolMembershipKey]bool
}

func storageTopology(g model.Graph) topologyObservation {
	result := topologyObservation{
		origin: g.Origin, pools: make(map[string]poolObservation), members: make(map[poolMembershipKey]bool),
	}
	if g.Origin != "unraid-host" && g.Origin != "unraid-storage" {
		return result
	}
	for _, row := range g.Coverage {
		if row.Source != "unraid-storage" {
			continue
		}
		if !result.at.IsZero() || row.Status != "complete" || row.Stale {
			result.at = time.Time{}
			return result
		}
		observed := row.ObservedAt
		if observed == "" && g.Origin == "unraid-storage" {
			// A raw storage collector graph has not passed through capture staging.
			observed = g.CollectedAt
		}
		result.at, _ = time.Parse(time.RFC3339, observed)
		if result.at.IsZero() {
			return result
		}
	}
	if result.at.IsZero() {
		return result
	}
	disks := make(map[string]bool)
	for _, node := range g.Nodes {
		switch {
		case node.Kind == "pool":
			at, err := time.Parse(time.RFC3339, node.Attributes[model.PoolMembershipObservedAtAttribute])
			expected, countErr := strconv.Atoi(node.Attributes["storage_members"])
			profile := node.Attributes["storage_redundancy"]
			if profile == "unknown" {
				profile = ""
			}
			result.pools[node.ID] = poolObservation{
				name: node.Name, profile: profile, memberCount: expected,
				checked: err == nil && at.Equal(result.at) && countErr == nil && expected > 0,
			}
		case poolMemberDisk(node):
			disks[node.ID] = true
		}
	}
	for _, edge := range g.Edges {
		if edge.Relation == "pool_member" {
			key := poolMembershipKey{edge.From, edge.To}
			// A present but unverified relationship also prevents a claim of absence.
			result.members[key] = result.members[key] || disks[key.member] && observedTopologyEdge(edge, result.at)
		}
	}
	mapped := make(map[string]int)
	for key, observed := range result.members {
		if observed {
			mapped[key.pool]++
		} else if pool, exists := result.pools[key.pool]; exists {
			pool.checked = false
			result.pools[key.pool] = pool
		}
	}
	for id, pool := range result.pools {
		pool.checked = pool.checked && pool.memberCount == mapped[id]
		result.pools[id] = pool
	}
	return result
}

func observedTopologyEdge(edge model.Edge, at time.Time) bool {
	return edge.Confidence == "observed" && slices.ContainsFunc(edge.Evidence, func(evidence model.Evidence) bool {
		observed, err := time.Parse(time.RFC3339, evidence.ObservedAt)
		return evidence.Source == model.NativePoolTopologyEvidenceSource && err == nil && observed.Equal(at)
	})
}

type membershipChanges struct {
	links map[poolMembershipKey]bool
	disks map[string]bool
}

// Membership is a positive observation in present. Only a complete census of
// that same pool in absent can establish absence. An older positive observation
// remains valid even if its capture predates the per-pool census marker.
func verifiedMembershipChanges(present, absent topologyObservation) membershipChanges {
	result := membershipChanges{links: make(map[poolMembershipKey]bool), disks: make(map[string]bool)}
	if present.origin != absent.origin || present.at.IsZero() || absent.at.IsZero() || present.at.Equal(absent.at) {
		return result
	}
	for key, verified := range present.members {
		_, stillPresent := absent.members[key]
		observedPool, comparedPool := present.pools[key.pool], absent.pools[key.pool]
		if verified && !stillPresent && comparedPool.checked && observedPool.name == comparedPool.name {
			result.links[key] = true
			result.disks[key.member] = true
		}
	}
	return result
}

func poolMemberDisk(node model.Node) bool {
	return node.Kind == "disk" && node.Attributes["storage_device_class"] == "pool_member"
}
