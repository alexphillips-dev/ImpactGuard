package history

import (
	"slices"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type vmProjection uint8

const (
	legacyVMProjection vmProjection = iota
	savedVMProjection
	currentVMProjection
	incomparableVMProjection
)

func comparableVMDefinitions(before, after model.Graph) (model.Graph, model.Graph, map[string]vmProjection, bool) {
	hasVM := func(node model.Node) bool { return node.Kind == "vm" }
	if !slices.ContainsFunc(before.Nodes, hasVM) && !slices.ContainsFunc(after.Nodes, hasVM) {
		return before, after, nil, false
	}
	oldVMs, newVMs := nodesByID(before.Nodes), nodesByID(after.Nodes)
	oldViews, newViews := vmDefinitionViews(before, oldVMs), vmDefinitionViews(after, newVMs)
	oldProjection, newProjection := make(map[string]vmProjection), make(map[string]vmProjection)
	incomparable := false
	for id, old := range oldVMs {
		if old.Kind != "vm" {
			continue
		}
		next, exists := newVMs[id]
		if !exists || next.Kind != "vm" {
			oldProjection[id] = singleVMProjection(oldViews[id])
			continue
		}
		oldView, newView := oldViews[id], newViews[id]
		if !hasSavedVMRead(old) && !hasSavedVMRead(next) && !oldView.definitionsIncomplete && !newView.definitionsIncomplete &&
			(oldView == (vmViews{}) || newView == (vmViews{})) {
			continue
		}
		switch {
		case oldView.saved && newView.saved:
			oldProjection[id], newProjection[id] = savedVMProjection, savedVMProjection
		case oldView.current && newView.current:
			oldProjection[id], newProjection[id] = currentVMProjection, currentVMProjection
		default:
			oldProjection[id], newProjection[id] = incomparableVMProjection, incomparableVMProjection
			incomparable = true
		}
	}
	for id, node := range newVMs {
		if node.Kind == "vm" && oldVMs[id].Kind != "vm" {
			newProjection[id] = singleVMProjection(newViews[id])
		}
	}
	before, oldExcluded := projectVMDefinitions(before, oldVMs, oldProjection)
	after, newExcluded := projectVMDefinitions(after, newVMs, newProjection)
	// A path or network referenced independently in either capture still
	// represents the same resource when present in the other capture.
	oldOmitted := func(id string) bool {
		return oldExcluded[id] && (newVMs[id].ID == "" || newExcluded[id])
	}
	newOmitted := func(id string) bool {
		return newExcluded[id] && (oldVMs[id].ID == "" || oldExcluded[id])
	}
	if len(oldExcluded) > 0 {
		before = omitVMDefinitionTargets(before, oldOmitted)
	}
	if len(newExcluded) > 0 {
		after = omitVMDefinitionTargets(after, newOmitted)
	}
	return before, after, oldProjection, incomparable
}

func completeLibvirtAtCapture(g model.Graph) bool {
	if g.Origin != "unraid-host" {
		return false
	}
	found := false
	for _, row := range g.Coverage {
		if row.Source != "libvirt" && row.Source != "libvirt-dependencies" {
			continue
		}
		if row.Status != "complete" || analysis.StorageSourceObservation(g, row.Source, time.Time{}).Recorded(row.ObservedAt) != "current" {
			return false
		}
		found = found || row.Source == "libvirt"
	}
	return found
}

func verifiedVMRemoval(key dependencyKey, prior dependencyFacts, current map[dependencyKey]dependencyFacts,
	oldNodes, newNodes map[string]model.Node, projection vmProjection,
) bool {
	if key.confidence != "observed" || oldNodes[key.from].Kind != "vm" || newNodes[key.from].Kind != "vm" {
		return false
	}
	target := oldNodes[key.to]
	switch key.relation {
	case "disk_on":
		if target.Kind != "storage_path" {
			return false
		}
	case model.WorkloadNetworkMembershipRelation:
		if target.Kind != "network" || target.Attributes["manager"] != "libvirt" {
			return false
		}
	default:
		return false
	}
	if !vmDefinitionOwnsEdge(prior.edge, projection) {
		return false
	}
	if present, exists := current[key]; exists && !vmDefinitionOwnsEdge(present.edge, projection) {
		return false
	}
	key.confidence = "inferred"
	_, mayRemain := current[key]
	return !mayRemain
}

func vmDefinitionOwnsEdge(edge model.Edge, projection vmProjection) bool {
	var matches func(model.Evidence) bool
	switch projection {
	case savedVMProjection:
		matches = savedVMFact
	case currentVMProjection:
		matches = liveVMFact
	default:
		return false
	}
	for _, fact := range edge.Evidence {
		if !matches(fact) {
			return false
		}
	}
	return len(edge.Evidence) != 0
}

func hasSavedVMRead(node model.Node) bool {
	return node.Kind == "vm" && node.Attributes[model.VMSavedDefinitionAttribute] != ""
}

type vmViews struct {
	saved, current        bool
	definitionsIncomplete bool
}

func vmDefinitionViews(g model.Graph, nodes map[string]model.Node) map[string]vmViews {
	incomplete := slices.ContainsFunc(g.Coverage, func(row model.Coverage) bool {
		return (row.Source == "libvirt" || row.Source == "libvirt-dependencies") && (row.Stale || row.Status != "complete")
	})
	current := make(map[string]bool)
	saved := make(map[string]bool)
	for _, edge := range g.Edges {
		if nodes[edge.From].Kind == "vm" {
			current[edge.From] = current[edge.From] || slices.ContainsFunc(edge.Evidence, liveVMFact)
			saved[edge.From] = saved[edge.From] || slices.ContainsFunc(edge.Evidence, savedVMFact)
		}
	}
	views := make(map[string]vmViews)
	for _, node := range g.Nodes {
		if node.Kind != "vm" {
			continue
		}
		quality, state := node.Attributes[model.VMSavedDefinitionAttribute], node.Attributes["state"]
		switch {
		case quality == "complete":
			views[node.ID] = vmViews{saved: true, current: true}
		case quality == "partial" || quality == "transient":
			views[node.ID] = vmViews{current: true}
		case !current[node.ID] && (!incomplete || saved[node.ID]) && (state == "shut off" || state == "crashed"):
			views[node.ID] = vmViews{saved: true}
		case current[node.ID]:
			views[node.ID] = vmViews{current: true}
		case incomplete:
			// A transition can leave only the inactive XML available, even
			// when dominfo reports a running guest. A state alone does not
			// prove an empty live device list in such a capture.
			views[node.ID] = vmViews{definitionsIncomplete: true}
		case !saved[node.ID]:
			switch state {
			case "running", "idle", "paused", "in shutdown", "pmsuspended", "blocked":
				views[node.ID] = vmViews{current: true}
			}
		}
	}
	return views
}

func singleVMProjection(view vmViews) vmProjection {
	switch {
	case view.saved:
		return savedVMProjection
	case view.current:
		return currentVMProjection
	default:
		return legacyVMProjection
	}
}

// Only definitions of the same kind can establish configuration changes.
func projectVMDefinitions(g model.Graph, own map[string]model.Node, projections map[string]vmProjection) (model.Graph, map[string]bool) {
	if len(projections) == 0 {
		return g, nil
	}
	edges := make([]model.Edge, 0, len(g.Edges))
	excluded, referenced := make(map[string]bool), make(map[string]bool)
	for _, edge := range g.Edges {
		vm, target := own[edge.From], own[edge.To]
		projection := projections[vm.ID]
		if projection != legacyVMProjection && vm.Kind == "vm" && (target.Kind == "storage_path" || target.Kind == "network") {
			switch projection {
			case savedVMProjection:
				edge.Evidence = slices.DeleteFunc(slices.Clone(edge.Evidence), liveVMFact)
			case currentVMProjection:
				edge.Evidence = slices.DeleteFunc(slices.Clone(edge.Evidence), savedVMFact)
			case incomparableVMProjection:
				edge.Evidence = slices.DeleteFunc(slices.Clone(edge.Evidence), func(e model.Evidence) bool {
					return e.Source == model.LibvirtDefinitionSource
				})
			}
			if len(edge.Evidence) == 0 {
				excluded[edge.To] = true
				continue
			}
		}
		edges = append(edges, edge)
		referenced[edge.To] = true
		if edge.Relation != "hosted_on" && edge.Relation != "within_share" {
			referenced[edge.From] = true
		}
	}
	for id := range excluded {
		if referenced[id] {
			delete(excluded, id)
		}
	}
	g.Edges = edges
	return g, excluded
}

func omitVMDefinitionTargets(g model.Graph, omitted func(string) bool) model.Graph {
	// The inventory also records backing for paths used only by an omitted
	// VM definition. Those paths and links are outside the comparison.
	g.Nodes = slices.DeleteFunc(slices.Clone(g.Nodes), func(node model.Node) bool { return omitted(node.ID) })
	g.Edges = slices.DeleteFunc(g.Edges, func(edge model.Edge) bool { return omitted(edge.From) || omitted(edge.To) })
	return g
}

func savedVMFact(evidence model.Evidence) bool {
	return model.VMDefinitionView(evidence) == "saved"
}

func liveVMFact(evidence model.Evidence) bool {
	return model.VMDefinitionView(evidence) == "current"
}
