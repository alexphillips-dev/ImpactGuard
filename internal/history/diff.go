package history

import (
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
	canRemove := before.Origin == after.Origin && !incomplete(before.Coverage) && !incomplete(after.Coverage) &&
		maps.Equal(sourceNames(before), sourceNames(after))
	if !canRemove {
		report.Warnings = append(report.Warnings, "Source coverage was incomplete, stale, or changed. Missing observations cannot establish removals.")
	}
	oldNodes := configurationNodes(before.Nodes)
	newNodes := configurationNodes(after.Nodes)
	for id, old := range oldNodes {
		current, exists := newNodes[id]
		if !exists {
			if canRemove {
				report.Resources = append(report.Resources, ResourceChange{ID: id, Change: "removed", Before: &old})
			} else {
				report.SuppressedRemovedResources++
			}
			continue
		}
		if old.Name != current.Name || old.Kind != current.Kind || old.Criticality != current.Criticality ||
			changedConfigurationAttributes(old.Attributes, current.Attributes, canRemove) {
			report.Resources = append(report.Resources, ResourceChange{ID: id, Change: "modified", Before: &old, After: &current})
		}
	}
	for id, current := range newNodes {
		if _, exists := oldNodes[id]; !exists {
			report.Resources = append(report.Resources, ResourceChange{ID: id, Change: "added", After: &current})
		}
	}
	sort.Slice(report.Resources, func(i, j int) bool { return report.Resources[i].ID < report.Resources[j].ID })
	diffDependencies(&report, before, after, canRemove)
	return report, nil
}

func configurationNodes(nodes []model.Node) map[string]model.Node {
	result := make(map[string]model.Node, len(nodes))
	for _, node := range nodes {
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
		case "storage_path":
			delete(node.Attributes, model.StorageUnresolvedReasonAttribute)
		case "share":
			delete(node.Attributes, "exclusive")
		}
		result[node.ID] = node
	}
	return result
}

func changedConfigurationAttributes(old, current map[string]string, canRemove bool) bool {
	if canRemove {
		return !maps.Equal(old, current)
	}
	for key, value := range current {
		if previous, found := old[key]; !found || value != previous {
			return true
		}
	}
	return false
}

type dependencyKey struct{ from, to, relation, confidence string }

type dependencyFacts struct {
	edge  model.Edge
	facts map[model.Evidence]bool
}

func diffDependencies(report *Report, before, after model.Graph, canRemove bool) {
	old, current := configurationEdges(before), configurationEdges(after)
	for key, previous := range old {
		present, exists := current[key]
		change := DependencyChange{From: key.from, To: key.to, Relation: key.relation, Confidence: key.confidence, Before: &previous.edge}
		if !exists {
			if canRemove {
				change.Change = "removed"
				report.Dependencies = append(report.Dependencies, change)
			} else {
				report.SuppressedRemovedDependencies++
			}
			continue
		}
		if changedFacts(previous.facts, present.facts, canRemove) {
			change.Change = "modified"
			change.After = &present.edge
			report.Dependencies = append(report.Dependencies, change)
		}
	}
	for key, present := range current {
		if _, exists := old[key]; !exists {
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

func configurationEdges(g model.Graph) map[dependencyKey]dependencyFacts {
	nodes := make(map[string]model.Node, len(g.Nodes))
	for _, node := range g.Nodes {
		nodes[node.ID] = node
	}
	edges := make(map[dependencyKey]dependencyFacts, len(g.Edges))
	for _, edge := range g.Edges {
		key := dependencyKey{edge.From, edge.To, edge.Relation, edge.Confidence}
		dockerNetwork := (edge.Relation == "attached_to" || edge.Relation == "configured_for") &&
			nodes[edge.From].Kind == "container" && nodes[edge.To].Attributes["namespace"] == "docker"
		if dockerNetwork {
			key.relation = "network_membership"
		}
		record, exists := edges[key]
		if !exists {
			record = dependencyFacts{edge: edge, facts: map[model.Evidence]bool{}}
			record.edge.Relation = key.relation
			record.edge.Evidence = nil
		}
		record.edge.Evidence = append(record.edge.Evidence, edge.Evidence...)
		for _, evidence := range edge.Evidence {
			evidence.ObservedAt = ""
			switch {
			case dockerNetwork && evidence.Source == "docker inspect":
				// A container stop can retain the same network assignment without an active endpoint.
				evidence.Detail = "Docker network membership"
			case evidence.Source == "libvirt domain XML":
				// Running and stopped domains may report the same fact from different views.
				evidence.Detail = strings.TrimSuffix(evidence.Detail, " in the current definition.")
				evidence.Detail = strings.TrimSuffix(evidence.Detail, " in the saved definition.")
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
