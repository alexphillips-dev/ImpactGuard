package analysis

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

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

func preflight(graph model.Graph, nodes map[string]model.Node, selected model.Node, scenario string, affected map[string]*pathState, unclassified bool) ([]Finding, bool) {
	var findings []Finding
	incomplete := len(graph.Coverage) == 0 || unclassified
	coverage := make(map[string]model.Coverage, len(graph.Coverage))
	for _, source := range graph.Coverage {
		// A duplicate coverage row cannot mask an incomplete observation.
		existing, exists := coverage[source.Source]
		if !exists || (!existing.Stale && (source.Stale || existing.Status == "complete")) {
			coverage[source.Source] = source
		}
		if source.Status == "complete" && !source.Stale || source.Status == "demo" && graph.Origin == "synthetic-demo" {
			continue
		}
		incomplete = true
		detail := "Source coverage is " + source.Status + "."
		if source.Stale {
			detail = "Source observations are from a previous capture."
		}
		findings = append(findings, finding("IG-COVERAGE-001", "source_coverage", "warning", "unknown",
			"Review source coverage and collect an updated snapshot before judging the full change impact.",
			[]string{selected.ID}, model.Evidence{Source: source.Source, Detail: detail, ObservedAt: source.ObservedAt}))
	}

	paths := make(map[string]bool)
	if selected.Kind == "storage_path" {
		paths[selected.ID] = true
	}
	for id := range affected {
		if nodes[id].Kind == "storage_path" {
			paths[id] = true
		}
	}
	for _, edge := range graph.Edges {
		if edge.From == selected.ID && edge.Confidence == "observed" && nodes[edge.To].Kind == "storage_path" {
			switch edge.Relation {
			case "mounts", "disk_on", "reads_from":
				paths[edge.To] = true
			}
		}
		if edge.Confidence == "observed" && edge.Relation == "configured_for" &&
			(edge.To == selected.ID || edge.From == selected.ID && scenario == "update") {
			findings = append(findings, finding("IG-NETWORK-001", "configured_network_assignment", "info", "observed",
				"Check whether this stored assignment is still intended and verify it when the workload starts.",
				[]string{edge.From, edge.To}, edge.Evidence...))
		}
	}

	storageCoverage, storageKnown := coverage["storage-path-resolution"]
	storageFresh := storageKnown && !storageCoverage.Stale && storageCoverage.Status != "unavailable"
	for id := range paths {
		node := nodes[id]
		resolution := node.Attributes["storage_resolution"]
		if resolution == "" && node.Attributes["mount_type"] != "volume" &&
			(strings.HasPrefix(node.Name, "/mnt/user/") || strings.HasPrefix(node.Name, "/mnt/user0/")) {
			resolution = "virtual_share"
		}
		evidence := model.Evidence{Source: "storage-path-resolution", ObservedAt: storageCoverage.ObservedAt}
		switch resolution {
		case "missing":
			if storageFresh {
				evidence.Detail = "The collector could not find the configured local path beneath its verified mounted storage."
				findings = append(findings, finding("IG-STORAGE-001", "missing_configured_path", "blocker", "observed",
					"Confirm the storage is mounted and restore or correct the configured path before this change.", []string{id}, evidence))
				break
			}
			fallthrough
		case "unresolved", "virtual_share":
			incomplete = true
			evidence.Detail = "The current physical ownership or existence of the configured path has not been verified."
			if resolution == "virtual_share" {
				evidence.Detail = "The path uses a virtual user share. The physical backing can span storage devices."
			}
			findings = append(findings, finding("IG-STORAGE-002", "unverified_storage_path", "warning", "unknown",
				"Verify the path, its backing storage, and any mover or share settings before changing it.", []string{id}, evidence))
		}
	}

	switch scenario {
	case "remove", "migration", "path_change":
		switch selected.Kind {
		case "pool", "disk", "share", "storage_path", "vm":
			findings = append(findings, finding("IG-RECOVERY-001", "restore_evidence_required", "warning", "unknown",
				"Verify restoration from an independent backup covering the affected data and keep a rollback option.", []string{selected.ID}))
		}
	}
	if docker, known := coverage["docker"]; known && !docker.Stale && docker.Status != "unavailable" && selected.Kind == "container" && scenario == "update" {
		findings = append(findings, overlappingPortBindings(graph, selected, docker)...)
	}

	slices.SortFunc(findings, compareFinding)
	// Sort before deduplication and bound only after blockers and warnings are ordered.
	findings = slices.CompactFunc(findings, func(a, b Finding) bool { return compareFinding(a, b) == 0 })
	if len(findings) > maxFindings {
		findings = append(findings[:maxFindings-1], finding("IG-COVERAGE-002", "findings_abbreviated", "info", "unknown",
			"Review individual components for findings omitted from this large report.", []string{selected.ID}))
	}
	if findings == nil {
		findings = []Finding{}
	}
	return findings, incomplete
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

func parseBindings(raw string) []portBinding {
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
			if ipErr != nil || portErr != nil || port == 0 || address.Zone() != "" {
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

func overlappingPortBindings(graph model.Graph, selected model.Node, docker model.Coverage) []Finding {
	configured := parseBindings(selected.Attributes["ports_configured"])
	if len(configured) == 0 {
		return nil
	}
	type portProtocol struct {
		port     uint16
		protocol string
	}
	type familyRequests struct {
		addresses     map[netip.Addr]bool
		firstByFamily map[int]netip.Addr
	}
	requested := make(map[portProtocol]familyRequests)
	for _, binding := range configured {
		key := portProtocol{binding.port, binding.protocol}
		group, exists := requested[key]
		if !exists {
			group = familyRequests{make(map[netip.Addr]bool), make(map[int]netip.Addr)}
			requested[key] = group
		}
		group.addresses[binding.address] = true
		if bits := binding.address.BitLen(); !group.firstByFamily[bits].IsValid() {
			group.firstByFamily[bits] = binding.address
		}
	}
	var findings []Finding
	for _, peer := range graph.Nodes {
		if peer.ID == selected.ID || peer.Kind != "container" {
			continue
		}
		if state := peer.Attributes["state"]; state != "running" && state != "paused" {
			continue
		}
		for _, binding := range parseBindings(peer.Attributes["ports_live"]) {
			group := requested[portProtocol{binding.port, binding.protocol}]
			wildcard := netip.IPv6Unspecified()
			if binding.address.Is4() {
				wildcard = netip.IPv4Unspecified()
			}
			// A wildcard overlaps addresses in its own family. Do not assume IPv6 dual-stack behavior.
			var overlap netip.Addr
			switch {
			case group.addresses[binding.address]:
				overlap = binding.address
			case group.addresses[wildcard]:
				overlap = wildcard
			case binding.address.IsUnspecified():
				overlap = group.firstByFamily[binding.address.BitLen()]
			}
			if !overlap.IsValid() {
				continue
			}
			detail := fmt.Sprintf("The selected container requests %s/%s. Another container publishes the overlapping %s/%s.",
				netip.AddrPortFrom(overlap, binding.port), binding.protocol, netip.AddrPortFrom(binding.address, binding.port), binding.protocol)
			findings = append(findings, finding("IG-NETWORK-002", "overlapping_host_port", "warning", "observed",
				"Check both host port mappings before recreating the selected container.", []string{selected.ID, peer.ID},
				model.Evidence{Source: "docker inspect", Detail: detail, ObservedAt: docker.ObservedAt}))
			break
		}
	}
	return findings
}
