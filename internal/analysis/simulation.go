package analysis

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type Simulation struct {
	Action                string                   `json:"action"`
	Report                Report                   `json:"report"`
	Components            []SimulationComponent    `json:"components"`
	Relationships         []SimulationRelationship `json:"relationships"`
	StorageOutcomeUnknown bool                     `json:"storage_outcome_unknown"`
	StorageAssessment     string                   `json:"storage_assessment,omitempty"`
	StorageVerification   []PoolPathVerification   `json:"storage_verification,omitempty"`
	KeepsAccess           []SimulationComponent    `json:"keeps_access,omitempty"`
	Explanations          []SimulationExplanation  `json:"explanations,omitempty"`
}

type SimulationComponent struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type SimulationRelationship struct {
	Hop
	State string `json:"state"`
}

type SimulationExplanation struct {
	ID            string   `json:"id"`
	TargetID      string   `json:"target_id"`
	Reason        string   `json:"reason"`
	Path          []string `json:"path"`
	Hops          []Hop    `json:"hops"`
	PathTruncated bool     `json:"path_truncated,omitempty"`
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
	return SimulateAt(g, selectedID, action, time.Time{}, includeStorageVerification)
}

// SimulateAt applies the current freshness limits to a simulation over a pinned graph.
// A zero time evaluates the graph as of capture.
func SimulateAt(g model.Graph, selectedID, action string, now time.Time, includeStorageVerification bool) (Simulation, error) {
	return simulateAt(g, selectedID, action, now, includeStorageVerification, nil, false)
}

type diskForecast struct {
	state string
	pool  string
}

func simulateAt(g model.Graph, selectedID, action string, now time.Time, includeStorageVerification bool, forecast *diskForecast, pruneSurvivingPaths bool) (Simulation, error) {
	definition, supported := simulationActions[action]
	if !supported {
		return Simulation{}, fmt.Errorf("unsupported simulation action %q", action)
	}
	reference := assessmentReference(g, now)
	pathObservation := StorageSourceObservation(g, "storage-path-resolution", now)
	storageChanging := !includeStorageVerification
	includeStorageVerification = includeStorageVerification && ObservationCurrent(g.CollectedAt, reference)
	assessment := ""
	var assessedPool string
	if definition.kind == "disk" {
		assessment, assessedPool = assessSimulationStorage(g, now, pathObservation, selectedID, action, includeStorageVerification)
		if forecast != nil && action == "fail_disk" {
			assessment, assessedPool = forecast.state, forecast.pool
		}
	}
	if assessment == "pool_expected_available" {
		// A supported redundant layout can tolerate the selected member
		// loss. Preserve the captured graph and exclude just this path from
		// the simulated failure traversal.
		g.Edges = slices.DeleteFunc(slices.Clone(g.Edges), func(edge model.Edge) bool {
			return edge.From == assessedPool && edge.To == selectedID && edge.Relation == "pool_member"
		})
	}
	var verifiedPaths map[string]PoolPathVerification
	lostPool := ""
	if action == "offline_pool" {
		lostPool = selectedID
	} else if assessment == "pool_expected_unavailable" {
		lostPool = assessedPool
	}
	if includeStorageVerification && lostPool != "" && pathObservation.state == "current" {
		verifiedPaths = poolPathVerifications(g, pathObservation, lostPool)
		if pruneSurvivingPaths {
			g.Edges = slices.DeleteFunc(slices.Clone(g.Edges), func(edge model.Edge) bool {
				return edge.To == lostPool && edge.Relation == "hosted_on" && edge.Confidence == "inferred" && pathKeepsAccess(verifiedPaths[edge.From])
			})
		}
	}
	coverage := coverageBySource(g, now)
	report, trace, err := analyze(g, selectedID, definition.scenario, coverage, now, nil)
	if err != nil {
		return Simulation{}, err
	}
	if report.Selected.Kind != definition.kind {
		return Simulation{}, fmt.Errorf("simulation action %q requires a %s component", action, definition.kind)
	}

	simulation := Simulation{
		Action: action, Report: report, Components: make([]SimulationComponent, 0, len(trace.affected)),
		StorageOutcomeUnknown: definition.kind == "disk" && assessment != "pool_expected_available" && assessment != "pool_expected_unavailable",
		StorageAssessment:     assessment,
	}
	if len(verifiedPaths) > 0 {
		for _, path := range verifiedPaths {
			simulation.StorageVerification = append(simulation.StorageVerification, path)
		}
		slices.SortFunc(simulation.StorageVerification, func(a, b PoolPathVerification) int {
			return cmp.Compare(a.PathID, b.PathID)
		})
	}
	// Disk hardware failure does not establish whether the array still exposes the slot.
	// Removal assumes the slot is absent from the resulting configuration.
	conditional := action == "fail_disk" && assessment != "pool_expected_unavailable" ||
		action == "remove_disk" && assessment != "pool_expected_unavailable" && report.Selected.Attributes["storage_device_class"] == "pool_member"
	// Current physical loss depends on the native path observations. Keep
	// recorded link confidence while qualifying the corresponding simulation.
	_, hasPathSource := coverage["storage-path-resolution"]
	if (definition.kind == "pool" || definition.kind == "disk") && g.Origin != "synthetic-demo" &&
		(hasPathSource || g.Origin == "unraid-host") && pathObservation.state != "current" {
		conditional = true
	}
	verifiedImpact := make(map[string]bool)
	verifiedLinks := make(map[Hop]bool)
	for id, proof := range verifiedPaths {
		if proof.FilesOnPool == 0 {
			continue
		}
		verifiedImpact[id] = true
		verifiedLinks[Hop{From: id, To: lostPool, Relation: "hosted_on", Confidence: "inferred"}] = true
		for _, edge := range trace.incoming[id] {
			if _, affected := trace.affected[edge.From]; !affected || edge.Confidence != "observed" {
				continue
			}
			switch edge.Relation {
			case "mounts", "disk_on", "reads_from", "hosted_on":
				// The recorded consumer loses access to these files. A
				// partial loss does not establish a downstream outage.
				verifiedImpact[edge.From] = true
				verifiedLinks[hopForEdge(edge)] = true
			}
		}
	}
	relationships := make(map[Hop]string)
	visited := make(map[*pathState]bool)
	for id, path := range trace.affected {
		state := simulatedPathState(path, conditional)
		if state == "uncertain" && verifiedImpact[id] {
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
	for _, edge := range trace.incoming[selectedID] {
		if allowed, _ := impactRelation(edge.Relation, definition.scenario, definition.kind, true); allowed {
			relationships[hopForEdge(edge)] = simulatedConnectionState(edge, conditional)
		}
	}
	for hop := range verifiedLinks {
		if state := relationships[hop]; state == "" || state == "uncertain" {
			relationships[hop] = "partial"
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
	explainSimulation(&simulation, g, conditional, verifiedPaths, lostPool, pathObservation, storageChanging)
	return simulation, nil
}

func explainSimulation(result *Simulation, g model.Graph, conditional bool, verifiedPaths map[string]PoolPathVerification, lostPool string, observation StorageObservation, storageChanging bool) {
	states := make(map[string]string, len(result.Components))
	for _, component := range result.Components {
		states[component.ID] = component.State
	}
	virtualPaths := make(map[string]bool)
	if lostPool != "" {
		for _, node := range g.Nodes {
			if node.Kind == "storage_path" && node.Attributes["storage_resolution"] == "virtual_share" {
				virtualPaths[node.ID] = true
			}
		}
	}
	for _, impact := range result.Report.Impacts {
		reason := "recorded_dependency"
		state := states[impact.ID]
		switch {
		case state == "partial":
			reason = "verified_file_impact"
		case state == "uncertain":
			switch {
			case storageChanging && (result.Report.Selected.Kind == "disk" || result.Report.Selected.Kind == "pool"):
				reason = "storage_changing"
			case conditional && observation.state != "current" && g.Origin == "unraid-host":
				reason = "storage_evidence_stale"
			case result.StorageOutcomeUnknown && !(result.Action == "remove_disk" && !conditional):
				if result.Report.Selected.Attributes["storage_device_class"] == "pool_member" {
					reason = "pool_outcome_unknown"
				} else {
					reason = "disk_access_unverified"
				}
			case impact.Classification == "inferred":
				reason = "inferred_dependency"
				for _, id := range impact.Path {
					if !virtualPaths[id] {
						continue
					}
					if _, exists := verifiedPaths[id]; exists {
						reason = "file_placement_incomplete"
					} else {
						reason = "file_placement_not_captured"
					}
					break
				}
			}
		}
		result.Explanations = append(result.Explanations, SimulationExplanation{
			ID: impact.ID, TargetID: result.Report.Selected.ID, Reason: reason,
			Path: impact.Path, Hops: impact.Hops, PathTruncated: impact.PathTruncated,
		})
	}
	for _, proof := range result.StorageVerification {
		if pathKeepsAccess(proof) && states[proof.PathID] == "" {
			result.KeepsAccess = append(result.KeepsAccess, SimulationComponent{ID: proof.PathID, State: "keeps_access"})
			if len(result.Explanations) < maxDetailedImpacts {
				result.Explanations = append(result.Explanations, SimulationExplanation{
					ID: proof.PathID, TargetID: result.Report.Selected.ID, Reason: "placement_verified_elsewhere",
					Path: []string{proof.PathID, lostPool}, Hops: []Hop{{From: proof.PathID, To: lostPool, Relation: "hosted_on", Confidence: "inferred"}},
				})
			}
		}
	}
}

func pathKeepsAccess(proof PoolPathVerification) bool {
	return proof.Complete && proof.FilesOnPool == 0 && proof.FilesElsewhere > 0 && proof.MultipleLocations == 0 && proof.Unverified == 0
}

func assessSimulationStorage(g model.Graph, now time.Time, paths StorageObservation, selectedID, action string, include bool) (string, string) {
	var selected model.Node
	for _, node := range g.Nodes {
		if node.ID == selectedID {
			selected = node
			break
		}
	}
	if selected.Kind != "disk" {
		return "", ""
	}
	poolMember := selected.Attributes["storage_device_class"] == "pool_member"
	unknownAssessment := ""
	if poolMember {
		unknownAssessment = "pool_outcome_unknown"
	}
	if !include || action != "fail_disk" {
		return unknownAssessment, ""
	}
	storage := StorageSourceObservation(g, "unraid-storage", now)
	observedAt := selected.Attributes["storage_topology_observed_at"]
	if storage.RequireSameTime(paths).Recorded(observedAt) != "current" {
		return unknownAssessment, ""
	}
	if !poolMember {
		if selected.Attributes["storage_array_access"] == "emulated" && selected.Attributes["mount_state"] == "mounted" {
			return "array_slot_emulated", ""
		}
		return "", ""
	}
	observed, _ := time.Parse(time.RFC3339, observedAt) // Validated by Recorded above.
	poolID := ""
	for _, edge := range g.Edges {
		if edge.To != selectedID || edge.Relation != "pool_member" {
			continue
		}
		if poolID != "" || edge.Confidence != "observed" {
			return unknownAssessment, ""
		}
		for _, evidence := range edge.Evidence {
			at, err := time.Parse(time.RFC3339, evidence.ObservedAt)
			if err == nil && at.Equal(observed) && evidence.Source == "Native filesystem topology" {
				poolID = edge.From
				break
			}
		}
		if poolID == "" {
			return unknownAssessment, ""
		}
	}
	for _, node := range g.Nodes {
		if node.ID != poolID || node.Kind != "pool" {
			continue
		}
		switch selected.Attributes["storage_member_outcome"] {
		case "available":
			if node.Attributes["storage_health"] == "healthy" {
				return "pool_expected_available", poolID
			}
		case "unavailable":
			return "pool_expected_unavailable", poolID
		}
		break
	}
	return unknownAssessment, ""
}

func poolPathVerifications(g model.Graph, source StorageObservation, poolID string) map[string]PoolPathVerification {
	candidates := FilePlacementCandidates(g)
	verified := make(map[string]PoolPathVerification)
	for _, node := range g.Nodes {
		if !candidates[node.ID][poolID] {
			continue
		}
		value, _, state := ShareFilePlacement(node, candidates[node.ID], source)
		if state != "complete" && state != "incomplete" {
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
