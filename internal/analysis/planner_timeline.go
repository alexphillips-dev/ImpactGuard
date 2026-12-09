package analysis

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const MaxPlannerSteps = 8

type PlannerStep struct {
	Node   string `json:"node"`
	Action string `json:"action"`
}

type PlannerBlocker struct {
	ID         string `json:"id"`
	Reason     string `json:"reason"`
	Provenance string `json:"provenance"`
}

const (
	plannerBlockerPlan      = "plan"
	plannerBlockerCapture   = "capture"
	plannerBlockerUncertain = "uncertain"
)

type PlannerStepSummary struct {
	PlannerStep
	Components        []SimulationComponent `json:"components"`
	KeepsAccess       []SimulationComponent `json:"keeps_access,omitempty"`
	Status            string                `json:"status"`
	Blockers          []PlannerBlocker      `json:"blockers,omitempty"`
	StorageAssessment string                `json:"storage_assessment,omitempty"`
	RebuildPhase      string                `json:"rebuild_phase,omitempty"`
}

type plannerEffectKey struct {
	step     PlannerStep
	forecast diskForecast
}

type plannerRestartEvidence struct {
	pathCurrent        bool
	dockerCurrent      bool
	dockerCurrentAtPin bool
	dockerObservedAt   string
	reference          time.Time
	started            map[string]bool
}

// SimulateTimeline applies hypothetical changes in order to a pinned graph.
// No step changes graph configuration or the snapshot. The response contains
// compact summaries plus the complete overlay for the requested index.
func SimulateTimeline(g model.Graph, steps []PlannerStep, selected int, now time.Time, includeStorageVerification bool) (Simulation, []PlannerStepSummary, error) {
	if len(steps) == 0 || len(steps) > MaxPlannerSteps || selected < 0 || selected >= len(steps) {
		return Simulation{}, nil, errors.New("invalid planner step count or index")
	}
	nodes := make(map[string]model.Node, len(g.Nodes))
	for _, node := range g.Nodes {
		nodes[node.ID] = node
	}
	for _, step := range steps {
		definition, supported := simulationActions[plannerEffectAction(step.Action)]
		if !supported || nodes[step.Node].Kind != definition.kind {
			return Simulation{}, nil, errors.New("unsupported planner action or target")
		}
	}
	prerequisites := make(map[string][]model.Edge)
	poolMembers := make(map[string][]string)
	for _, edge := range g.Edges {
		if edge.Relation == "pool_member" {
			poolMembers[edge.From] = append(poolMembers[edge.From], edge.To)
		}
		allowed, _ := impactRelation(edge.Relation, "failure", "container", true)
		missingNetwork, _ := missingConfiguredDockerNetwork(edge, nodes[edge.To])
		if nodes[edge.From].Kind == "container" &&
			(allowed && !configuredNetworkAssignment(edge, nodes[edge.From], nodes[edge.To]) || missingNetwork) {
			prerequisites[edge.From] = append(prerequisites[edge.From], edge)
		}
	}

	active := make(map[string]PlannerStep)
	dockerObservation := StorageSourceObservation(g, "docker", now)
	restartEvidence := plannerRestartEvidence{
		pathCurrent:        includeStorageVerification && currentStoragePaths(g, coverageBySource(g, now), now),
		dockerCurrent:      dockerObservation.state == "current",
		dockerCurrentAtPin: StorageSourceObservation(g, "docker", time.Time{}).state == "current",
		dockerObservedAt:   dockerObservation.at.Format(time.RFC3339Nano),
		reference:          assessmentReference(g, now),
		started:            make(map[string]bool),
	}
	cache := make(map[plannerEffectKey]Simulation)
	var previous Simulation
	var displayed Simulation
	summaries := make([]PlannerStepSummary, 0, len(steps))
	for i, step := range steps {
		node := nodes[step.Node]
		var portBlockers []PlannerBlocker
		var portFindings []Finding
		if step.Action == "start_container" {
			portBlockers, portFindings = plannerPortChecks(node, g.Nodes, active, previous.Components, restartEvidence)
		}
		status, blockers := applyPlannerStep(step, node, active, previous.Components, prerequisites[step.Node], poolMembers[step.Node], nodes, g, now, includeStorageVerification, restartEvidence, portBlockers)
		forecasts := plannerForecasts(g, nodes, active, now, includeStorageVerification)
		baseStep := PlannerStep{Node: step.Node, Action: plannerEffectAction(step.Action)}
		base, err := plannerEffect(g, baseStep, forecasts[step.Node], cache, now, includeStorageVerification)
		if err != nil {
			return Simulation{}, nil, err
		}
		combined := base
		if i == selected && (step.Action == "start_container" || step.Action == "restore_pool" || step.Action == "finish_rebuild") {
			// Restarting a workload and restoring access require the captured
			// prerequisites, while a hypothetical outage evaluates consumers.
			combined.Report, _, err = analyze(g, step.Node, "update", coverageBySource(g, now), now, portFindings)
			if err != nil {
				return Simulation{}, nil, err
			}
		}
		combined.Action = step.Action
		combined.Components = nil
		combined.Relationships = nil
		combined.StorageVerification = nil
		combined.KeepsAccess = nil
		combined.Explanations = nil
		combined.StorageAssessment = ""
		combined.StorageOutcomeUnknown = false
		if active[step.Node].Node != "" {
			combined.StorageAssessment = base.StorageAssessment
			combined.StorageOutcomeUnknown = base.StorageOutcomeUnknown
		}
		var phase string
		switch {
		case step.Action == "finish_rebuild" && status == "applied":
			phase = "rebuild_complete"
			combined.StorageAssessment = "pool_expected_available"
		case active[step.Node].Action == "replace_disk":
			forecast := forecasts[step.Node]
			phase = "replacement_pending"
			if forecast.state == "pool_expected_available" && active[forecast.pool].Action != "offline_pool" {
				phase = "rebuild_in_progress"
			}
			if step.Action == "replace_disk" && status == "applied" && phase == "replacement_pending" {
				status = "conditional"
				blocker := PlannerBlocker{ID: step.Node, Reason: "rebuild_survivability_unverified", Provenance: plannerBlockerUncertain}
				switch {
				case active[forecast.pool].Action == "offline_pool":
					blocker.Reason, blocker.Provenance = "rebuild_storage_unavailable", plannerBlockerPlan
				case forecast.state == "pool_expected_unavailable":
					blocker.Reason, blocker.Provenance = "rebuild_storage_unavailable", plannerBlockerCapture
				}
				blockers = []PlannerBlocker{blocker}
			}
		}

		err = combinePlannerEffects(&combined, g, nodes, active, forecasts, cache, now, includeStorageVerification)
		if err != nil {
			return Simulation{}, nil, err
		}
		summaries = append(summaries, PlannerStepSummary{
			PlannerStep: step, Components: combined.Components, KeepsAccess: combined.KeepsAccess,
			Status: status, Blockers: blockers, StorageAssessment: combined.StorageAssessment, RebuildPhase: phase,
		})
		if i == selected {
			displayed = combined
		}
		previous = combined
	}
	return displayed, summaries, nil
}

func plannerEffectAction(action string) string {
	switch action {
	case "start_container":
		return "stop_container"
	case "restore_pool":
		return "offline_pool"
	case "replace_disk", "finish_rebuild":
		return "fail_disk"
	default:
		return action
	}
}

func applyPlannerStep(step PlannerStep, node model.Node, active map[string]PlannerStep, components []SimulationComponent, prerequisites []model.Edge, members []string, nodes map[string]model.Node, graph model.Graph, now time.Time, include bool, restart plannerRestartEvidence, portBlockers []PlannerBlocker) (string, []PlannerBlocker) {
	blocked := func(reason, provenance string) (string, []PlannerBlocker) {
		return "blocked", []PlannerBlocker{{ID: step.Node, Reason: reason, Provenance: provenance}}
	}
	current := active[step.Node].Action
	switch step.Action {
	case "start_container":
		if current == "remove_container" {
			return blocked("target_removed", plannerBlockerPlan)
		}
		if current != "stop_container" {
			return blocked("nothing_to_restore", plannerBlockerPlan)
		}
		status, blockers := containerRestartBlockers(node, prerequisites, components, nodes, graph.Origin == "unraid-host", restart)
		for _, blocker := range portBlockers {
			blockers = append(blockers, blocker)
			if blocker.Reason == "host_port_conflict" {
				status = "blocked"
			} else if status != "blocked" {
				status = "conditional"
			}
		}
		if len(blockers) > 0 {
			return status, sortPlannerBlockers(blockers)
		}
		delete(active, step.Node)
		restart.started[step.Node] = true
	case "restore_pool":
		if current != "offline_pool" {
			return blocked("nothing_to_restore", plannerBlockerPlan)
		}
		if include && node.Attributes["storage_health"] == "unavailable" &&
			StorageSourceObservation(graph, "unraid-storage", now).state == "current" {
			return blocked("prerequisite_unavailable", plannerBlockerCapture)
		}
		unavailable := unavailableDisks(nodes, active)
		status := "applied"
		var blockers []PlannerBlocker
		for _, member := range members {
			if !unavailable[member] {
				continue
			}
			state, pool := assessTimelinePool(graph, now, include, member, unavailable, active)
			if pool == step.Node && state == "pool_expected_available" {
				continue
			}
			if pool == step.Node && state == "pool_expected_unavailable" {
				status = "blocked"
				blockers = append(blockers, PlannerBlocker{ID: member, Reason: "prerequisite_unavailable", Provenance: plannerBlockerCapture})
			} else {
				if status != "blocked" {
					status = "conditional"
				}
				blockers = append(blockers, PlannerBlocker{ID: member, Reason: "prerequisite_uncertain", Provenance: plannerBlockerUncertain})
			}
		}
		if len(blockers) > 0 {
			return status, sortPlannerBlockers(blockers)
		}
		delete(active, step.Node)
	case "replace_disk":
		if node.Attributes["storage_device_class"] != "pool_member" {
			return blocked("replacement_not_pool_member", plannerBlockerPlan)
		}
		if current == "remove_disk" {
			return blocked("target_removed", plannerBlockerPlan)
		}
		if current == "replace_disk" {
			return blocked("already_unavailable", plannerBlockerPlan)
		}
		active[step.Node] = step
	case "finish_rebuild":
		if current != "replace_disk" {
			return blocked("rebuild_not_started", plannerBlockerPlan)
		}
		state, pool := assessTimelinePool(graph, now, include, step.Node, unavailableDisks(nodes, active), active)
		if active[pool].Action == "offline_pool" {
			return blocked("rebuild_storage_unavailable", plannerBlockerPlan)
		}
		if state == "pool_expected_unavailable" {
			return blocked("rebuild_storage_unavailable", plannerBlockerCapture)
		}
		if state != "pool_expected_available" {
			return "conditional", []PlannerBlocker{{ID: step.Node, Reason: "rebuild_survivability_unverified", Provenance: plannerBlockerUncertain}}
		}
		delete(active, step.Node)
	default:
		if current == "remove_container" || current == "remove_disk" {
			return blocked("target_removed", plannerBlockerPlan)
		}
		if current == step.Action || current == "replace_disk" || current == "fail_disk" && step.Action != "remove_disk" ||
			current == "stop_container" && step.Action != "remove_container" {
			return blocked("already_unavailable", plannerBlockerPlan)
		}
		active[step.Node] = step
	}
	return "applied", nil
}

func containerRestartBlockers(node model.Node, prerequisites []model.Edge, components []SimulationComponent, nodes map[string]model.Node, native bool, restart plannerRestartEvidence) (string, []PlannerBlocker) {
	states := make(map[string]string, len(components))
	for _, component := range components {
		states[component.ID] = component.State
	}
	status := "applied"
	var blockers []PlannerBlocker
	resolvedNamespace := false
	for _, edge := range prerequisites {
		state := states[edge.To]
		provenance := plannerBlockerUncertain
		if state == "unavailable" {
			provenance = plannerBlockerPlan
		}
		peer := nodes[edge.To]
		if missingNetwork, observedAt := missingConfiguredDockerNetwork(edge, peer); missingNetwork {
			if restart.dockerCurrent && ObservationCurrent(observedAt, restart.reference) {
				blockers = append(blockers, PlannerBlocker{ID: peer.ID, Reason: "configured_network_missing", Provenance: plannerBlockerCapture})
				status = "blocked"
			} else {
				blockers = append(blockers, PlannerBlocker{ID: peer.ID, Reason: "prerequisite_uncertain", Provenance: plannerBlockerUncertain})
				if status != "blocked" {
					status = "conditional"
				}
			}
			continue
		}
		namespace := edge.Relation == "shares_network_namespace" && peer.Kind == "container"
		resolvedNamespace = resolvedNamespace || namespace && edge.Confidence == "observed"
		switch {
		case peer.Kind == "storage_path":
			resolution := peer.Attributes["storage_resolution"]
			missing := model.IsObservedMissingStoragePath(peer)
			mountCurrent := !native || edge.Relation != "mounts" || restart.dockerCurrent
			switch {
			case restart.pathCurrent && mountCurrent && missing && state != "unavailable":
				state, provenance = "unavailable", plannerBlockerCapture
			case !mountCurrent:
				state, provenance = "uncertain", plannerBlockerUncertain
			case state == "" && (missing || resolution == "unresolved" ||
				native && (resolution == "" || !restart.pathCurrent)):
				state = "uncertain"
			}
		case namespace && native && !restart.dockerCurrentAtPin:
			state, provenance = "uncertain", plannerBlockerUncertain
		case namespace && !restart.started[peer.ID] && state != "unavailable":
			// Docker needs a running namespace provider at startup. A stopped
			// provider does not imply that an already running consumer went down.
			if restart.dockerCurrent {
				switch peer.Attributes["state"] {
				case "created", "exited", "dead", "removing", "stopped":
					state, provenance = "unavailable", plannerBlockerCapture
				case "running", "paused":
				default:
					if state == "" {
						state = "uncertain"
					}
				}
			} else if native && state == "" {
				state = "uncertain"
			}
		}
		if state == "" {
			continue
		}
		reason := "prerequisite_uncertain"
		if edge.Confidence == "observed" && state == "unavailable" {
			status, reason = "blocked", "prerequisite_unavailable"
		} else {
			provenance = plannerBlockerUncertain
			if status != "blocked" {
				status = "conditional"
			}
		}
		blockers = append(blockers, PlannerBlocker{ID: edge.To, Reason: reason, Provenance: provenance})
	}
	if _, explicit := strings.CutPrefix(node.Attributes["network_mode"], "container:"); explicit && !resolvedNamespace {
		if status != "blocked" {
			status = "conditional"
		}
		blockers = append(blockers, PlannerBlocker{ID: node.ID, Reason: "prerequisite_uncertain", Provenance: plannerBlockerUncertain})
	}
	return status, blockers
}

func sortPlannerBlockers(blockers []PlannerBlocker) []PlannerBlocker {
	slices.SortFunc(blockers, func(a, b PlannerBlocker) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Reason, b.Reason), cmp.Compare(a.Provenance, b.Provenance))
	})
	return slices.Compact(blockers)
}

func unavailableDisks(nodes map[string]model.Node, active map[string]PlannerStep) map[string]bool {
	result := make(map[string]bool)
	for id := range active {
		if nodes[id].Kind == "disk" {
			result[id] = true
		}
	}
	return result
}

func plannerForecasts(graph model.Graph, nodes map[string]model.Node, active map[string]PlannerStep, now time.Time, include bool) map[string]diskForecast {
	unavailable := unavailableDisks(nodes, active)
	forecasts := make(map[string]diskForecast, len(unavailable))
	for id := range unavailable {
		if nodes[id].Attributes["storage_device_class"] == "pool_member" {
			state, pool := assessTimelinePool(graph, now, include, id, unavailable, active)
			forecasts[id] = diskForecast{state, pool}
		}
	}
	return forecasts
}

func assessTimelinePool(graph model.Graph, now time.Time, include bool, member string, unavailable map[string]bool, active map[string]PlannerStep) (string, string) {
	state, pool := assessPlannerPool(graph, now, include, member, unavailable)
	if state == "pool_outcome_unknown" {
		return state, pool
	}
	// Physical failure and rebuild use the captured layout. A logical
	// removal can change the allocation and redundancy of that same pool.
	for _, edge := range graph.Edges {
		if edge.From == pool && edge.Relation == "pool_member" && active[edge.To].Action == "remove_disk" {
			return "pool_outcome_unknown", pool
		}
	}
	return state, pool
}

func plannerEffect(g model.Graph, step PlannerStep, disk diskForecast, cache map[plannerEffectKey]Simulation, now time.Time, include bool) (Simulation, error) {
	key := plannerEffectKey{step, disk}
	if result, ok := cache[key]; ok {
		return result, nil
	}
	var forecast *diskForecast
	if disk.state != "" {
		forecast = &disk
	}
	result, err := simulateAt(g, step.Node, step.Action, now, include, forecast, true)
	if err == nil {
		cache[key] = result
	}
	return result, err
}

func combinePlannerEffects(result *Simulation, g model.Graph, nodes map[string]model.Node, active map[string]PlannerStep, forecasts map[string]diskForecast, cache map[plannerEffectKey]Simulation, now time.Time, include bool) error {
	components := make(map[string]string)
	relationships := make(map[Hop]string)
	explanations := make(map[string]SimulationExplanation)
	proofs := make(map[string]PoolPathVerification)
	kept := make(map[string]bool)
	seenLostPools := make(map[string]bool)
	unknownDiskOutcome := false
	ids := make([]string, 0, len(active))
	for id := range active {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		step := active[id]
		step.Action = plannerEffectAction(step.Action)
		forecast := forecasts[id]
		effect, err := plannerEffect(g, step, forecast, cache, now, include)
		if err != nil {
			return err
		}
		components[id] = "unavailable"
		explanations[id] = SimulationExplanation{ID: id, TargetID: id, Reason: "simulated_unavailable", Path: []string{id}, Hops: []Hop{}}
		unknownDiskOutcome = unknownDiskOutcome || nodes[id].Kind == "disk" && effect.StorageOutcomeUnknown
		effectExplanations := make(map[string]SimulationExplanation, len(effect.Explanations))
		for _, explanation := range effect.Explanations {
			effectExplanations[explanation.ID] = explanation
		}
		for _, component := range effect.Components {
			previous := components[component.ID]
			if plannerStateRank(component.State) > plannerStateRank(previous) {
				components[component.ID] = component.State
				if explanation, ok := effectExplanations[component.ID]; ok {
					explanations[component.ID] = explanation
				} else {
					delete(explanations, component.ID)
				}
			}
		}
		for _, relationship := range effect.Relationships {
			if plannerStateRank(relationship.State) > plannerStateRank(relationships[relationship.Hop]) {
				relationships[relationship.Hop] = relationship.State
			}
		}
		if forecast.state == "pool_expected_available" {
			// Capture evidence that membership is interrupted while redundancy
			// keeps the pool accessible in this scenario.
			relationships[Hop{From: forecast.pool, To: id, Relation: "pool_member", Confidence: "observed"}] = "broken"
		}
		for _, access := range effect.KeepsAccess {
			kept[access.ID] = true
			if components[access.ID] == "" && explanations[access.ID].ID == "" {
				if explanation, ok := effectExplanations[access.ID]; ok {
					explanations[access.ID] = explanation
				}
			}
		}
		pool := forecast.pool
		if step.Action == "offline_pool" {
			pool = id
		}
		if len(effect.StorageVerification) > 0 && !seenLostPools[pool] {
			seenLostPools[pool] = true
			for _, verification := range effect.StorageVerification {
				if previous, exists := proofs[verification.PathID]; exists {
					// These counters share a capture and the same verified sample.
					// Counts assigned to one pool are disjoint from other pools.
					verification.FilesOnPool += previous.FilesOnPool
					verification.FilesElsewhere -= previous.FilesOnPool
				}
				proofs[verification.PathID] = verification
			}
		}
	}
	result.Components = make([]SimulationComponent, 0, len(components))
	for id, state := range components {
		result.Components = append(result.Components, SimulationComponent{ID: id, State: state})
	}
	slices.SortFunc(result.Components, func(a, b SimulationComponent) int { return cmp.Compare(a.ID, b.ID) })
	result.Relationships = make([]SimulationRelationship, 0, len(relationships))
	for hop, state := range relationships {
		result.Relationships = append(result.Relationships, SimulationRelationship{Hop: hop, State: state})
	}
	slices.SortFunc(result.Relationships, func(a, b SimulationRelationship) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Relation, b.Relation), cmp.Compare(a.Confidence, b.Confidence))
	})
	for id, proof := range proofs {
		result.StorageVerification = append(result.StorageVerification, proof)
		if kept[id] && components[id] == "" && !unknownDiskOutcome && pathKeepsAccess(proof) {
			result.KeepsAccess = append(result.KeepsAccess, SimulationComponent{ID: id, State: "keeps_access"})
		} else if explanations[id].Reason == "placement_verified_elsewhere" {
			delete(explanations, id)
		}
	}
	slices.SortFunc(result.StorageVerification, func(a, b PoolPathVerification) int { return cmp.Compare(a.PathID, b.PathID) })
	slices.SortFunc(result.KeepsAccess, func(a, b SimulationComponent) int { return cmp.Compare(a.ID, b.ID) })
	for _, explanation := range explanations {
		result.Explanations = append(result.Explanations, explanation)
	}
	slices.SortFunc(result.Explanations, func(a, b SimulationExplanation) int {
		// Keep the selected action's paths first when the cumulative overlay
		// includes multiple earlier steps with large numbers of dependents.
		selectedID := result.Report.Selected.ID
		if (a.TargetID == selectedID) != (b.TargetID == selectedID) {
			if a.TargetID == selectedID {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(len(a.Path), len(b.Path)), cmp.Compare(a.ID, b.ID))
	})
	result.Explanations = result.Explanations[:min(len(result.Explanations), maxDetailedImpacts)]
	return nil
}

func plannerStateRank(state string) int {
	switch state {
	case "unavailable", "broken":
		return 4
	case "affected":
		return 3
	case "partial":
		return 2
	case "uncertain":
		return 1
	default:
		return 0
	}
}
