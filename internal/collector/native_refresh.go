package collector

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const maxTargetedWorkloads = 24

var errFullInventoryRequired = errors.New("targeted observation requires a complete workload refresh")

func nativeDockerRun(ctx context.Context, _ string, args ...string) ([]byte, error) {
	env := []string{"LANG=C", "PATH=/usr/bin:/bin", "DOCKER_CONFIG=/run/impactguard/docker-cli", "HOME=/"}
	return runBounded(ctx, dockerInspectLimit, env, "/usr/bin/docker", append([]string{"--host", "unix:///var/run/docker.sock"}, args...)...)
}

// RefreshUnraidDocker verifies the daemon's complete identity list, then
// reinspects changed containers and new identities. The coordinator runs the
// full collector if the cached and fresh relationships cannot be combined.
func RefreshUnraidDocker(ctx context.Context, cached model.Graph, changed []string) (model.Graph, error) {
	return refreshUnraidDockerWithNetworks(ctx, cached, changed, nativeDockerRun)
}

func refreshUnraidDockerWithNetworks(ctx context.Context, cached model.Graph, changed []string, run commandRunner) (model.Graph, error) {
	graph, err := refreshUnraidDocker(ctx, withoutDockerNetworkInventory(cached), changed, run)
	if err == nil {
		observeDockerNetworks(ctx, &graph, run)
	}
	return graph, err
}

func refreshUnraidDocker(ctx context.Context, cached model.Graph, changed []string, run commandRunner) (model.Graph, error) {
	for _, node := range cached.Nodes {
		if node.Kind == "container" && strings.HasPrefix(node.Attributes["network_mode"], "container:") {
			return model.Graph{}, errFullInventoryRequired
		}
	}
	out, err := run(ctx, "docker", "container", "ls", "--all", "--quiet", "--no-trunc")
	if err != nil {
		return model.Graph{}, errFullInventoryRequired
	}
	return refreshWorkloads(ctx, cached, "container", "docker", strings.Fields(string(out)), changed, dockerContainerLimit,
		dockerID.MatchString, func(id string) string { return "container:" + id },
		func(ctx context.Context, ids []string) (model.Graph, error) {
			return collectDocker(ctx, func(ctx context.Context, command string, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "container" && args[1] == "ls" {
					return []byte(strings.Join(ids, "\n")), nil
				}
				return run(ctx, command, args...)
			})
		})
}

// RefreshLibvirtDomains uses the full live UUID list to account for domain
// definition changes. Event names select matching known domain identities;
// unknown or ambiguous names safely trigger the complete inventory path.
func RefreshLibvirtDomains(ctx context.Context, cached model.Graph, changed []string) (model.Graph, error) {
	if libvirtManagerDisabled(ctx, libvirtConfig) {
		return model.Graph{}, errFullInventoryRequired
	}
	return refreshLibvirtDomains(ctx, cached, changed, runVirsh)
}

func refreshLibvirtDomains(ctx context.Context, cached model.Graph, changed []string, run virshRunner) (model.Graph, error) {
	out, err := run(ctx, "list", "--all", "--uuid")
	if err != nil {
		return model.Graph{}, errFullInventoryRequired
	}
	current := strings.Fields(strings.ToLower(string(out)))
	ids := make(map[string]string, len(current))
	for _, id := range current {
		ids[model.StableID("vm", id)] = id
	}
	known := make(map[string]string)
	for _, node := range cached.Nodes {
		if node.Kind != "vm" {
			continue
		}
		if _, duplicate := known[node.Name]; duplicate {
			return model.Graph{}, errFullInventoryRequired
		}
		known[node.Name] = node.ID
	}
	var dirtyIDs []string
	for _, name := range changed {
		stable, found := known[name]
		if !found {
			return model.Graph{}, errFullInventoryRequired
		}
		if id, present := ids[stable]; present {
			dirtyIDs = append(dirtyIDs, id)
		}
	}
	return refreshWorkloads(ctx, cached, "vm", "libvirt", current, dirtyIDs, libvirtMaxVMs,
		libvirtUUID.MatchString, func(id string) string { return model.StableID("vm", id) },
		func(ctx context.Context, selected []string) (model.Graph, error) {
			return collectLibvirt(ctx, func(ctx context.Context, args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == "list" {
					return []byte(strings.Join(selected, "\n")), nil
				}
				return run(ctx, args...)
			}, false)
		})
}

func refreshWorkloads(ctx context.Context, cached model.Graph, kind, primary string, current, changed []string, limit int,
	valid func(string) bool, stableID func(string) string, inspect func(context.Context, []string) (model.Graph, error),
) (model.Graph, error) {
	if len(current) > limit {
		return model.Graph{}, errFullInventoryRequired
	}
	oldNodes := make(map[string]model.Node, len(cached.Nodes))
	for _, node := range cached.Nodes {
		oldNodes[node.ID] = node
	}
	touched := make(map[string]bool, len(changed))
	for _, id := range changed {
		if !valid(id) {
			return model.Graph{}, errFullInventoryRequired
		}
		touched[stableID(id)] = true
	}
	live := make(map[string]bool, len(current))
	var targets []string
	for _, id := range current {
		key := stableID(id)
		if !valid(id) || live[key] {
			return model.Graph{}, errFullInventoryRequired
		}
		live[key] = true
		if touched[key] || oldNodes[key].Kind != kind {
			targets = append(targets, id)
			touched[key] = true
		}
	}
	if len(targets) > maxTargetedWorkloads {
		return model.Graph{}, errFullInventoryRequired
	}
	fresh, err := inspect(ctx, targets)
	if err != nil || !slices.ContainsFunc(fresh.Coverage, func(row model.Coverage) bool {
		return row.Source == primary && row.Status == "complete" && !row.Stale
	}) {
		return model.Graph{}, errFullInventoryRequired
	}
	// A partial dependency classification may apply to either side of the
	// merge, so let the full collector resolve it across all workloads.
	for _, graph := range []model.Graph{cached, fresh} {
		if slices.ContainsFunc(graph.Coverage, func(row model.Coverage) bool {
			return row.Source != primary || row.Status != "complete"
		}) {
			return model.Graph{}, errFullInventoryRequired
		}
	}
	nodes := make(map[string]model.Node, len(cached.Nodes))
	for id, node := range oldNodes {
		if node.Kind == kind && live[id] && !touched[id] {
			nodes[id] = node
		}
	}
	for _, node := range fresh.Nodes {
		if kind == "container" && strings.HasPrefix(node.Attributes["network_mode"], "container:") {
			return model.Graph{}, errFullInventoryRequired
		}
		nodes[node.ID] = node
	}
	for _, edge := range cached.Edges {
		source := oldNodes[edge.From]
		if source.Kind != kind || oldNodes[edge.To].Kind == kind {
			return model.Graph{}, errFullInventoryRequired
		}
		if !live[edge.From] || touched[edge.From] {
			continue
		}
		target := oldNodes[edge.To]
		if current, found := nodes[edge.To]; found && (current.Kind != target.Kind ||
			current.Name != target.Name || !maps.Equal(current.Attributes, target.Attributes)) {
			return model.Graph{}, errFullInventoryRequired
		}
		nodes[target.ID] = target
		fresh.Edges = append(fresh.Edges, edge)
	}
	fresh.Nodes = fresh.Nodes[:0]
	for _, node := range nodes {
		fresh.Nodes = append(fresh.Nodes, node)
	}
	for _, id := range current {
		if nodes[stableID(id)].Kind != kind {
			return model.Graph{}, errFullInventoryRequired
		}
	}
	if primary == "libvirt" && len(current) > 0 {
		fresh.Coverage[0].Reason = ""
		fresh.Coverage[0].Detail = "Local active and inactive VM definitions were enumerated."
	}
	fresh.Normalize()
	return fresh, fresh.Validate()
}
