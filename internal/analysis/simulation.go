package analysis

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type Simulation struct {
	Action                string                   `json:"action"`
	Report                Report                   `json:"report"`
	Components            []SimulationComponent    `json:"components"`
	Relationships         []SimulationRelationship `json:"relationships"`
	StorageOutcomeUnknown bool                     `json:"storage_outcome_unknown"`
}

type SimulationComponent struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type SimulationRelationship struct {
	Hop
	State string `json:"state"`
}

type simulationAction struct {
	kind     string
	scenario string
}

var simulationActions = map[string]simulationAction{
	"stop_container":   {kind: "container", scenario: "failure"},
	"remove_container": {kind: "container", scenario: "remove"},
	"offline_pool":     {kind: "pool", scenario: "failure"},
	"fail_disk":        {kind: "disk", scenario: "failure"},
	"remove_disk":      {kind: "disk", scenario: "remove"},
}

// Simulate describes the effects of one hypothetical action over the immutable graph.
// The overlay includes exact relationships and remains complete when report details are abbreviated.
func Simulate(g model.Graph, selectedID, action string) (Simulation, error) {
	definition, supported := simulationActions[action]
	if !supported {
		return Simulation{}, fmt.Errorf("unsupported simulation action %q", action)
	}
	report, trace, err := analyze(g, selectedID, definition.scenario)
	if err != nil {
		return Simulation{}, err
	}
	if report.Selected.Kind != definition.kind {
		return Simulation{}, fmt.Errorf("simulation action %q requires a %s component", action, definition.kind)
	}

	simulation := Simulation{
		Action: action, Report: report, Components: make([]SimulationComponent, 0, len(trace.affected)),
		StorageOutcomeUnknown: definition.kind == "disk",
	}
	// Disk hardware failure does not establish whether the array still exposes the slot.
	// Removal assumes the slot is absent from the resulting configuration.
	conditional := action == "fail_disk"
	relationships := make(map[Hop]string)
	visited := make(map[*pathState]bool)
	for id, path := range trace.affected {
		simulation.Components = append(simulation.Components, SimulationComponent{ID: id, State: simulatedPathState(path, conditional)})
		// Preferred paths share prefixes. Visit each trace step once even for long chains.
		for step := path; step.depth > 1 && !visited[step]; step = step.parent {
			visited[step] = true
			hop := hopForEdge(step.via)
			if relationships[hop] != "affected" {
				relationships[hop] = simulatedPathState(step, conditional)
			}
		}
	}
	for _, edge := range trace.direct {
		if allowed, _ := impactRelation(edge.Relation, definition.scenario, definition.kind, true); allowed {
			relationships[hopForEdge(edge)] = simulatedConnectionState(edge, conditional)
		}
	}
	if definition.kind == "container" {
		for i := range g.Edges {
			edge := &g.Edges[i]
			if edge.From != selectedID {
				continue
			}
			allowed, _ := impactRelation(edge.Relation, definition.scenario, definition.kind, true)
			// Removal severs this container's captured relationships. A stop affects active endpoints;
			// its configured mounts, stored references and other resources remain in the captured graph.
			if allowed && (action == "remove_container" || edge.Relation == "attached_to") {
				relationships[hopForEdge(edge)] = simulatedConnectionState(edge, false)
			}
		}
	}

	slices.SortFunc(simulation.Components, func(a, b SimulationComponent) int { return cmp.Compare(a.ID, b.ID) })
	simulation.Relationships = make([]SimulationRelationship, 0, len(relationships))
	for hop, state := range relationships {
		simulation.Relationships = append(simulation.Relationships, SimulationRelationship{Hop: hop, State: state})
	}
	slices.SortFunc(simulation.Relationships, func(a, b SimulationRelationship) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Relation, b.Relation), cmp.Compare(a.Confidence, b.Confidence))
	})
	return simulation, nil
}

func simulatedPathState(path *pathState, conditional bool) string {
	if conditional || path.inferred {
		return "uncertain"
	}
	return "affected"
}

func simulatedConnectionState(edge *model.Edge, conditional bool) string {
	if conditional || edge.Confidence != "observed" {
		return "uncertain"
	}
	return "broken"
}
