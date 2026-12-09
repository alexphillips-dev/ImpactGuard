package history

import (
	"slices"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	libvirtDefinitionSource = "libvirt domain XML"
	savedDefinitionSuffix   = " in the saved definition."
	liveDefinitionSuffix    = " in the current definition."
)

func comparableVMDefinitions(before, after model.Graph) (model.Graph, model.Graph) {
	if !slices.ContainsFunc(before.Nodes, hasSavedVMRead) && !slices.ContainsFunc(after.Nodes, hasSavedVMRead) {
		return before, after
	}
	oldVMs, newVMs := nodesByID(before.Nodes), nodesByID(after.Nodes)
	oldSaved, newSaved := savedVMDefinitions(before, oldVMs), savedVMDefinitions(after, newVMs)
	return projectVMDefinitions(before, oldVMs, newVMs, oldSaved, newSaved),
		projectVMDefinitions(after, newVMs, oldVMs, newSaved, oldSaved)
}

func hasSavedVMRead(node model.Node) bool {
	return node.Kind == "vm" && node.Attributes[model.VMSavedDefinitionAttribute] != ""
}

func savedVMDefinitions(g model.Graph, nodes map[string]model.Node) map[string]bool {
	live := make(map[string]bool)
	for _, edge := range g.Edges {
		if nodes[edge.From].Kind == "vm" && slices.ContainsFunc(edge.Evidence, liveVMFact) {
			live[edge.From] = true
		}
	}
	saved := make(map[string]bool)
	for _, node := range g.Nodes {
		if node.Kind != "vm" {
			continue
		}
		state := node.Attributes["state"]
		if node.Attributes[model.VMSavedDefinitionAttribute] == "complete" || !live[node.ID] && (state == "shut off" || state == "crashed") {
			saved[node.ID] = true
		}
	}
	return saved
}

// Prefer saved configuration when we observed it in both captures. To compare
// with a legacy running guest, compare its recorded live definition with the
// new live definition. Reading saved XML for the first time is not a change.
func projectVMDefinitions(g model.Graph, own, other map[string]model.Node, ownSaved, otherSaved map[string]bool) model.Graph {
	edges := make([]model.Edge, 0, len(g.Edges))
	excluded, referenced := make(map[string]bool), make(map[string]bool)
	for _, edge := range g.Edges {
		vm, target := own[edge.From], own[edge.To]
		if vm.Kind == "vm" && (target.Kind == "storage_path" || target.Kind == "network") {
			_, exists := other[vm.ID]
			switch {
			case ownSaved[vm.ID] && (!exists || otherSaved[vm.ID]):
				edge.Evidence = slices.DeleteFunc(slices.Clone(edge.Evidence), liveVMFact)
			case hasSavedVMRead(vm):
				edge.Evidence = slices.DeleteFunc(slices.Clone(edge.Evidence), savedVMFact)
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
	// The inventory also captures backing metadata for paths used only by
	// the omitted definition. Exclude those paths and their backing links.
	omitted := func(id string) bool { return excluded[id] && !referenced[id] }
	if len(excluded) > 0 {
		g.Nodes = slices.DeleteFunc(slices.Clone(g.Nodes), func(node model.Node) bool { return omitted(node.ID) })
	}
	g.Edges = slices.DeleteFunc(edges, func(edge model.Edge) bool { return omitted(edge.From) || omitted(edge.To) })
	return g
}

func savedVMFact(evidence model.Evidence) bool {
	return evidence.Source == libvirtDefinitionSource && strings.HasSuffix(evidence.Detail, savedDefinitionSuffix)
}

func liveVMFact(evidence model.Evidence) bool {
	return evidence.Source == libvirtDefinitionSource && strings.HasSuffix(evidence.Detail, liveDefinitionSuffix)
}
