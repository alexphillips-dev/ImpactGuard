package analysis

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const maxFindings = 100

type Finding struct {
	RuleID           string           `json:"rule_id"`
	Kind             string           `json:"kind"`
	Severity         string           `json:"severity"`
	ComponentIDs     []string         `json:"component_ids"`
	CheckStatus      string           `json:"check_status"`
	Evidence         []model.Evidence `json:"evidence"`
	ManualAction     string           `json:"manual_action"`
	AutoFixAvailable bool             `json:"auto_fix_available"`
}

type preflightResult struct {
	findings         []Finding
	coverageState    string
	coverageLimits   []model.Coverage
	relevantCoverage []model.Coverage
	virtualShare     bool
}

func preflight(graph model.Graph, coverage map[string]model.Coverage, nodes map[string]model.Node, selected model.Node, scenario string, affected map[string]*pathState, unclassified bool, now time.Time, planPortFindings []Finding) preflightResult {
	var findings []Finding
	scope := coverageScope{sources: make(map[string]bool)}
	scope.includeNode(selected)
	virtualShare := selected.Kind == "share"

	paths := make(map[string]bool)
	if selected.Kind == "storage_path" {
		paths[selected.ID] = true
	}
	for id := range affected {
		node := nodes[id]
		scope.includeNode(node)
		virtualShare = virtualShare || node.Kind == "share"
		if node.Kind == "storage_path" {
			paths[id] = true
		}
	}
	checkPrerequisites := scenario == "update" || scenario == "remove" || scenario == "migration" || scenario == "path_change"
	currentDockerMounts := graph.Origin != "unraid-host" || StorageSourceObservation(graph, "docker", now).state == "current"
	vmCoverage, vmKnown := coverage["libvirt"]
	currentVMDefinition := vmKnown && coverageQuality(vmCoverage, graph.Origin) <= coveragePartial
	if graph.Origin == "unraid-host" {
		currentVMDefinition = StorageSourceObservation(graph, "libvirt", now).state == "current"
	}
	for _, edge := range graph.Edges {
		if checkPrerequisites && edge.From == selected.ID && edge.Confidence == "observed" && nodes[edge.To].Kind == "storage_path" {
			switch edge.Relation {
			case "mounts":
				// The path itself can be checked by a fresh storage probe even
				// when the workload mapping comes from a retained Docker read.
				paths[edge.To] = paths[edge.To] || selected.Kind != "container" || currentDockerMounts
			case "disk_on":
				paths[edge.To] = paths[edge.To] || selected.Kind != "vm" || currentVMDefinition
			case "reads_from":
				paths[edge.To] = true
			case "configured_for":
				// A stored VM disk matters to maintenance on the guest. This
				// relationship is planning context, so it does not propagate outages.
				if selected.Kind == "vm" && currentVMDefinition && slices.ContainsFunc(edge.Evidence, func(e model.Evidence) bool {
					return model.VMDefinitionView(e) == "saved"
				}) {
					paths[edge.To] = true
				}
			}
		}
		if edge.Confidence == "observed" && configuredNetworkAssignment(edge, nodes[edge.From], nodes[edge.To]) &&
			(edge.To == selected.ID || edge.From == selected.ID && scenario == "update") {
			scope.includeNode(nodes[edge.From])
			scope.includeNode(nodes[edge.To])
			findings = append(findings, finding("IG-NETWORK-001", "configured_network_assignment", "info", "observed",
				"Check whether this stored assignment is still intended and verify it when the workload starts.",
				[]string{edge.From, edge.To}, edge.Evidence...))
		}
	}

	_, storageImpact := scope.sources["storage-path-resolution"]
	if len(paths) > 0 {
		scope.sources["storage-path-resolution"] = true
	}
	storageCoverage := coverage["storage-path-resolution"]
	storageFresh := currentStoragePaths(graph, coverage, now)
	var virtualPaths, unresolvedPaths []string
	for id, mappingCurrent := range paths {
		node := nodes[id]
		resolution := node.Attributes["storage_resolution"]
		if model.IsObservedMissingStoragePath(node) {
			if storageFresh && mappingCurrent {
				detail := "The collector could not find the configured local path beneath its verified mounted storage."
				if resolution == "virtual_share" {
					detail = "The configured share entry is missing."
				}
				findings = append(findings, finding("IG-STORAGE-001", "missing_configured_path", "blocker", "observed",
					"Confirm the storage is mounted and restore or correct the configured path before this change.", []string{id},
					model.Evidence{Source: "storage-path-resolution", ObservedAt: storageCoverage.ObservedAt, Detail: detail}))
			} else {
				unresolvedPaths = append(unresolvedPaths, id)
			}
			continue
		}
		if resolution == "" && node.Attributes["mount_type"] != "volume" &&
			(strings.HasPrefix(node.Name, "/mnt/user/") || strings.HasPrefix(node.Name, "/mnt/user0/")) {
			resolution = "virtual_share"
		}
		switch resolution {
		case "verified":
			if storageFresh {
				continue
			}
		case "virtual_share":
			virtualPaths = append(virtualPaths, id)
			continue
		}
		unresolvedPaths = append(unresolvedPaths, id)
	}
	if len(unresolvedPaths) > 0 {
		findings = append(findings, storagePathFinding(unresolvedPaths, storageCoverage.ObservedAt,
			"The current physical ownership or existence of the configured path has not been verified."))
	}
	if len(virtualPaths) > 0 {
		findings = append(findings, storagePathFinding(virtualPaths, storageCoverage.ObservedAt,
			"The path uses a virtual user share. The physical backing can span storage devices."))
	}

	unverifiedPaths := len(unresolvedPaths) > 0 || len(virtualPaths) > 0
	scope.directPathsAllChecked = !scope.all && !storageImpact && !unclassified && len(paths) > 0 && !unverifiedPaths
	state, limits, relevant := assessCoverage(graph.Origin, coverage, scope, unclassified || unverifiedPaths)
	for _, source := range limits {
		detail := "Source coverage is " + source.Status + "."
		if source.Stale {
			detail = "Source coverage is stale."
		}
		if source.Reason == "vm_manager_disabled" {
			detail += " VM Manager is disabled. Stored VM definitions could not be checked."
		}
		findings = append(findings, finding("IG-COVERAGE-001", "source_coverage", "warning", "unknown",
			"Review source coverage and collect an updated snapshot before judging the full change impact.",
			[]string{selected.ID}, model.Evidence{Source: source.Source, Detail: detail, ObservedAt: source.ObservedAt}))
	}

	switch scenario {
	case "remove", "migration", "path_change":
		switch selected.Kind {
		case "pool", "disk", "share", "storage_path", "vm":
			findings = append(findings, finding("IG-RECOVERY-001", "restore_evidence_required", "warning", "unknown",
				"Verify restoration from an independent backup covering the affected data and keep a rollback option.", []string{selected.ID}))
		}
	}
	if planPortFindings != nil {
		findings = append(findings, planPortFindings...)
	} else if docker, known := coverage["docker"]; known && coverageQuality(docker, graph.Origin) <= coveragePartial && selected.Kind == "container" && scenario == "update" {
		findings = append(findings, overlappingPortBindings(graph, selected, docker)...)
	}

	slices.SortFunc(findings, compareFinding)
	// Sort before deduplication and bound only after blockers and warnings are ordered.
	findings = slices.CompactFunc(findings, func(a, b Finding) bool { return compareFinding(a, b) == 0 })
	if len(findings) > maxFindings || len(virtualPaths) > maxDetailedImpacts || len(unresolvedPaths) > maxDetailedImpacts {
		findings = append(findings[:min(len(findings), maxFindings-1)], finding("IG-COVERAGE-002", "findings_abbreviated", "info", "unknown",
			"Review individual components for findings and references omitted from this large report.", []string{selected.ID}))
	}
	if findings == nil {
		findings = []Finding{}
	}
	return preflightResult{findings: findings, coverageState: state, coverageLimits: limits, relevantCoverage: relevant, virtualShare: virtualShare || len(virtualPaths) > 0}
}

func configuredNetworkAssignment(edge model.Edge, from, to model.Node) bool {
	if to.Kind != "network" || from.Kind == "docker_template" {
		return false
	}
	if edge.Relation == "configured_for" {
		return true
	}
	if edge.Relation != "attached_to" || from.Kind != "vm" {
		return false
	}
	// Earlier snapshots labeled saved libvirt NICs as attached_to.
	inactive := from.Attributes["state"] == "shut off" || from.Attributes["state"] == "crashed"
	saved := false
	for _, observation := range edge.Evidence {
		if observation.Source != model.LibvirtDefinitionSource {
			continue
		}
		if inactive {
			return true
		}
		if model.VMDefinitionView(observation) == "current" {
			return false
		}
		saved = saved || model.VMDefinitionView(observation) == "saved"
	}
	return saved
}

func storagePathFinding(ids []string, observedAt, detail string) Finding {
	slices.Sort(ids)
	return finding("IG-STORAGE-002", "unverified_storage_path", "warning", "unknown",
		"Verify each path, its backing storage, and any mover or share settings before changing it.", ids[:min(len(ids), maxDetailedImpacts)],
		model.Evidence{Source: "storage-path-resolution", Detail: detail, ObservedAt: observedAt})
}

func finding(rule, kind, severity, status, manual string, ids []string, evidence ...model.Evidence) Finding {
	details := make([]model.Evidence, 0, min(len(evidence), maxEvidencePerImpact))
	for _, item := range evidence[:min(len(evidence), maxEvidencePerImpact)] {
		item.Source, _ = shorten(item.Source)
		item.Detail, _ = shorten(item.Detail)
		details = append(details, item)
	}
	return Finding{RuleID: rule, Kind: kind, Severity: severity, ComponentIDs: ids, CheckStatus: status, Evidence: details, ManualAction: manual}
}

func compareFinding(a, b Finding) int {
	severityRank := func(value string) int {
		switch value {
		case "blocker":
			return 0
		case "warning":
			return 1
		default:
			return 2
		}
	}
	if order := cmp.Compare(severityRank(a.Severity), severityRank(b.Severity)); order != 0 {
		return order
	}
	if order := cmp.Compare(a.RuleID, b.RuleID); order != 0 {
		return order
	}
	if order := slices.Compare(a.ComponentIDs, b.ComponentIDs); order != 0 {
		return order
	}
	return slices.CompareFunc(a.Evidence, b.Evidence, func(a, b model.Evidence) int {
		if order := cmp.Compare(a.Source, b.Source); order != 0 {
			return order
		}
		if order := cmp.Compare(a.Detail, b.Detail); order != 0 {
			return order
		}
		return cmp.Compare(a.ObservedAt, b.ObservedAt)
	})
}

type portBinding struct {
	address  netip.Addr
	protocol string
	port     uint16
}

type dockerBinding struct{ HostIP, HostPort string }

func parseBindings(raw string, allowDefault bool) []portBinding {
	if raw == "" || len(raw) > 64<<10 {
		return nil
	}
	var bindings map[string][]dockerBinding
	if err := json.Unmarshal([]byte(raw), &bindings); err != nil {
		return nil
	}
	var parsed []portBinding
	for key, list := range bindings {
		containerPort, protocol, ok := strings.Cut(key, "/")
		if _, err := strconv.ParseUint(containerPort, 10, 16); !ok || err != nil {
			continue
		}
		switch protocol {
		case "tcp", "udp", "sctp":
		default:
			continue
		}
		for _, binding := range list {
			address, ipErr := netip.ParseAddr(binding.HostIP)
			port, portErr := strconv.ParseUint(binding.HostPort, 10, 16)
			defaultAddress := allowDefault && binding.HostIP == ""
			if (ipErr != nil && !defaultAddress) || portErr != nil || port == 0 || address.Zone() != "" {
				continue
			}
			parsed = append(parsed, portBinding{address.Unmap(), protocol, uint16(port)})
		}
	}
	slices.SortFunc(parsed, func(a, b portBinding) int {
		if order := cmp.Compare(a.protocol, b.protocol); order != 0 {
			return order
		}
		if order := cmp.Compare(a.port, b.port); order != 0 {
			return order
		}
		return a.address.Compare(b.address)
	})
	return slices.Compact(parsed)
}

type portProtocol struct {
	port     uint16
	protocol string
}

type familyPortRequests struct {
	addresses      map[netip.Addr]bool
	firstByFamily  map[int]netip.Addr
	defaultAddress bool
}

func indexPortRequests(bindings []portBinding) map[portProtocol]*familyPortRequests {
	requested := make(map[portProtocol]*familyPortRequests)
	for _, binding := range bindings {
		key := portProtocol{binding.port, binding.protocol}
		group, exists := requested[key]
		if !exists {
			group = &familyPortRequests{addresses: make(map[netip.Addr]bool), firstByFamily: make(map[int]netip.Addr)}
			requested[key] = group
		}
		if !binding.address.IsValid() {
			group.defaultAddress = true
			continue
		}
		group.addresses[binding.address] = true
		if bits := binding.address.BitLen(); !group.firstByFamily[bits].IsValid() {
			group.firstByFamily[bits] = binding.address
		}
	}
	return requested
}

func portOverlap(requested map[portProtocol]*familyPortRequests, bindings []portBinding) (address netip.Addr, peer portBinding) {
	var possible portBinding
	for _, binding := range bindings {
		group := requested[portProtocol{binding.port, binding.protocol}]
		if group == nil {
			continue
		}
		if !binding.address.IsValid() {
			if possible.port == 0 {
				possible = binding
			}
			continue
		}
		wildcard := netip.IPv6Unspecified()
		if binding.address.Is4() {
			wildcard = netip.IPv4Unspecified()
		}
		// A wildcard overlaps addresses in its own family. Do not assume IPv6 dual-stack behavior.
		switch {
		case group.addresses[binding.address]:
			return binding.address, binding
		case group.addresses[wildcard]:
			return wildcard, binding
		case binding.address.IsUnspecified():
			if overlap := group.firstByFamily[binding.address.BitLen()]; overlap.IsValid() {
				return overlap, binding
			}
		}
		if group.defaultAddress && possible.port == 0 {
			possible = binding
		}
	}
	return netip.Addr{}, possible
}

func overlappingPortBindings(graph model.Graph, selected model.Node, docker model.Coverage) []Finding {
	if !dockerPortBindingsApply(selected) {
		return nil
	}
	requested := indexPortRequests(parseBindings(selected.Attributes["ports_configured"], true))
	if len(requested) == 0 {
		return nil
	}
	var findings []Finding
	for _, peer := range graph.Nodes {
		if peer.ID == selected.ID || peer.Kind != "container" || !dockerPortBindingsApply(peer) {
			continue
		}
		if state := peer.Attributes["state"]; state != "running" && state != "paused" {
			continue
		}
		overlap, binding := portOverlap(requested, parseBindings(peer.Attributes["ports_live"], false))
		if binding.port == 0 {
			continue
		}
		findings = append(findings, capturedPortFinding(selected.ID, peer.ID, overlap, binding, docker.ObservedAt))
	}
	return findings
}

func capturedPortFinding(selectedID, peerID string, overlap netip.Addr, binding portBinding, observedAt string) Finding {
	var detail string
	status := "observed"
	if overlap.IsValid() {
		detail = fmt.Sprintf("The selected container requests %s/%s. Another container publishes the overlapping %s/%s.",
			netip.AddrPortFrom(overlap, binding.port), binding.protocol, netip.AddrPortFrom(binding.address, binding.port), binding.protocol)
	} else {
		detail = fmt.Sprintf("Another container publishes %s/%s. The selected mapping uses an unverified default host address.",
			netip.AddrPortFrom(binding.address, binding.port), binding.protocol)
		status = "unknown"
	}
	return hostPortFinding(selectedID, peerID, status, model.Evidence{Source: "docker inspect", Detail: detail, ObservedAt: observedAt})
}

func hostPortFinding(selectedID, peerID, status string, evidence model.Evidence) Finding {
	return finding("IG-NETWORK-002", "overlapping_host_port", "warning", status,
		"Check both host port mappings before recreating the selected container.", []string{selectedID, peerID}, evidence)
}
