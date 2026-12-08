package analysis

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type Simulation struct {
	Action                string                   `json:"action"`
	Report                Report                   `json:"report"`
	Components            []SimulationComponent    `json:"components"`
	Relationships         []SimulationRelationship `json:"relationships"`
	StorageOutcomeUnknown bool                     `json:"storage_outcome_unknown"`
	StorageVerification   []PoolPathVerification   `json:"storage_verification,omitempty"`
}

type SimulationComponent struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type SimulationRelationship struct {
	Hop
	State string `json:"state"`
}

type PoolPathVerification struct {
	PathID            string `json:"path_id"`
	ObservedAt        string `json:"observed_at"`
	FilesOnPool       int    `json:"files_on_pool"`
	FilesElsewhere    int    `json:"files_elsewhere"`
	MultipleLocations int    `json:"multiple_locations"`
	Unverified        int    `json:"unverified"`
	Complete          bool   `json:"complete"`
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
	return SimulateWithStorageVerification(g, selectedID, action, true)
}

// SimulateWithStorageVerification allows the caller to omit file checks when
// the capture is too old to use its recorded observations.
func SimulateWithStorageVerification(g model.Graph, selectedID, action string, includeStorageVerification bool) (Simulation, error) {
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
	var verifiedPaths map[string]PoolPathVerification
	if includeStorageVerification && action == "offline_pool" {
		verifiedPaths = poolPathVerifications(g, trace.direct, selectedID)
		for _, path := range verifiedPaths {
			simulation.StorageVerification = append(simulation.StorageVerification, path)
		}
		slices.SortFunc(simulation.StorageVerification, func(a, b PoolPathVerification) int {
			return cmp.Compare(a.PathID, b.PathID)
		})
	}
	// Disk hardware failure does not establish whether the array still exposes the slot.
	// Removal assumes the slot is absent from the resulting configuration.
	conditional := action == "fail_disk"
	relationships := make(map[Hop]string)
	visited := make(map[*pathState]bool)
	for id, path := range trace.affected {
		state := simulatedPathState(path, conditional)
		if state == "uncertain" && verifiedPaths[id].FilesOnPool > 0 {
			state = "partial"
		}
		simulation.Components = append(simulation.Components, SimulationComponent{ID: id, State: state})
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
			state := simulatedConnectionState(edge, conditional)
			if isInferredPoolBacking(edge) && verifiedPaths[edge.From].FilesOnPool > 0 {
				state = "partial"
			}
			relationships[hopForEdge(edge)] = state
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

func isInferredPoolBacking(edge *model.Edge) bool {
	return edge.Relation == "hosted_on" && edge.Confidence == "inferred"
}

func poolPathVerifications(g model.Graph, connections []*model.Edge, poolID string) map[string]PoolPathVerification {
	if len(connections) == 0 {
		return nil
	}
	source := coverageBySource(g)["storage-path-resolution"]
	capturedAt, captureErr := time.Parse(time.RFC3339, g.CollectedAt)
	sourceObservedAt, err := time.Parse(time.RFC3339, source.ObservedAt)
	if captureErr != nil || err != nil || sourceObservedAt.Before(capturedAt) ||
		source.Stale || (source.Status != "complete" && source.Status != "partial") {
		return nil
	}
	candidates := make(map[string]bool, len(connections))
	for _, edge := range connections {
		if isInferredPoolBacking(edge) {
			candidates[edge.From] = true
		}
	}
	verified := make(map[string]PoolPathVerification)
	for _, node := range g.Nodes {
		if !candidates[node.ID] || node.Kind != "storage_path" || node.Attributes["storage_resolution"] != "virtual_share" ||
			!strings.HasPrefix(node.Name, "/mnt/user/") {
			continue
		}
		value, valid := model.DecodeStorageFileVerification(node.Attributes[model.StorageFileVerificationAttribute])
		if !valid {
			continue
		}
		observedAt, _ := time.Parse(time.RFC3339, value.ObservedAt)
		if !sourceObservedAt.Equal(observedAt) {
			continue
		}
		var filesOnPool int
		for _, pool := range value.Pools {
			if pool.PoolID == poolID {
				filesOnPool = pool.Files
				break
			}
		}
		verified[node.ID] = PoolPathVerification{
			PathID: node.ID, ObservedAt: value.ObservedAt, FilesOnPool: filesOnPool,
			FilesElsewhere: value.Verified - filesOnPool, MultipleLocations: value.MultipleLocations,
			Unverified: value.Unverified, Complete: value.Complete,
		}
	}
	return verified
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
