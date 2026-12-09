package analysis

import (
	"slices"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// Docker can prefer a stored network ID for a user-defined network. A
// same-name replacement does not establish that the original ID is usable.
func missingConfiguredDockerNetwork(edge model.Edge, network model.Node) (bool, string) {
	if edge.Confidence != "observed" || (edge.Relation != "configured_for" && edge.Relation != "attached_to") ||
		network.Kind != "network" || network.Attributes["namespace"] != "docker" ||
		!slices.ContainsFunc(edge.Evidence, func(e model.Evidence) bool { return e.Source == "docker inspect" }) {
		return false, ""
	}
	switch network.Name {
	case "", "bridge", "default", "host", "none":
		// Docker resolves built-in network modes by name.
		return false, ""
	}
	for _, evidence := range edge.Evidence {
		if evidence.Source == model.DockerUnresolvedNetworkEvidenceSource {
			return true, evidence.ObservedAt
		}
	}
	return network.Attributes[model.DockerNetworkInventoryAttribute] == "missing", network.Attributes[model.DockerNetworkObservedAtAttribute]
}

func dockerPortBindingsApply(node model.Node) bool {
	mode := node.Attributes["network_mode"]
	return mode != "host" && mode != "none" && !strings.HasPrefix(mode, "container:")
}

func plannerPortChecks(selected model.Node, nodes []model.Node, active map[string]PlannerStep, components []SimulationComponent, restart plannerRestartEvidence) ([]PlannerBlocker, []Finding) {
	findings := []Finding{}
	if !dockerPortBindingsApply(selected) {
		return nil, findings
	}
	requested := indexPortRequests(parseBindings(selected.Attributes["ports_configured"], true))
	if len(requested) == 0 {
		return nil, findings
	}
	impacted := make(map[string]bool, len(components))
	for _, component := range components {
		impacted[component.ID] = true
	}
	var blockers []PlannerBlocker
	for _, peer := range nodes {
		if peer.Kind != "container" || peer.ID == selected.ID || !dockerPortBindingsApply(peer) || active[peer.ID].Action != "" {
			continue
		}
		var bindings []portBinding
		var current bool
		provenance := plannerBlockerCapture
		if restart.started[peer.ID] {
			bindings = parseBindings(peer.Attributes["ports_configured"], true)
			current, provenance = restart.dockerCurrentAtPin, plannerBlockerPlan
		} else if peer.Attributes["state"] == "running" || peer.Attributes["state"] == "paused" {
			bindings = parseBindings(peer.Attributes["ports_live"], false)
			current = restart.dockerCurrent
		}
		address, overlap := portOverlap(requested, bindings)
		if overlap.port == 0 {
			continue
		}
		if address.IsValid() && current && !impacted[peer.ID] {
			blockers = append(blockers, PlannerBlocker{ID: peer.ID, Reason: "host_port_conflict", Provenance: provenance})
			if provenance == plannerBlockerCapture {
				findings = append(findings, capturedPortFinding(selected.ID, peer.ID, address, overlap, restart.dockerObservedAt))
			} else {
				findings = append(findings, hostPortFinding(selected.ID, peer.ID, "unknown", model.Evidence{
					Source: "Maintenance Planner", Detail: "An earlier simulated start would publish the same host port.",
				}))
			}
		} else {
			blockers = append(blockers, PlannerBlocker{ID: peer.ID, Reason: "prerequisite_uncertain", Provenance: plannerBlockerUncertain})
			findings = append(findings, hostPortFinding(selected.ID, peer.ID, "unknown", model.Evidence{
				Source: "Maintenance Planner", Detail: "The plan cannot establish whether the other container will publish the same host port.",
			}))
		}
	}
	return blockers, findings
}
