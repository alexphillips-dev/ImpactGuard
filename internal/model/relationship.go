package model

// WorkloadNetworkMembershipRelation identifies the configuration relationship
// shared by an active attachment and a saved workload network assignment.
// It is used in configuration projections, not as an inventory edge relation.
const WorkloadNetworkMembershipRelation = "network_membership"

func IsWorkloadNetworkMembership(relation, fromKind, toKind string) bool {
	return (relation == "attached_to" || relation == "configured_for") &&
		(fromKind == "container" || fromKind == "vm") && toKind == "network"
}
