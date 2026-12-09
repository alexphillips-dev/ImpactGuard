package analysis

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	maxDetailedImpacts   = 250
	maxDetailedPathNodes = 24
	maxEvidencePerImpact = 12
	maxEvidenceFieldSize = 1024
)

type Impacted struct {
	ID                string           `json:"id"`
	Name              string           `json:"name"`
	Kind              string           `json:"kind"`
	Classification    string           `json:"classification"`
	Depth             int              `json:"depth"`
	Path              []string         `json:"path"`
	Hops              []Hop            `json:"hops"`
	Evidence          []model.Evidence `json:"evidence"`
	Mechanism         string           `json:"mechanism"`
	Assumption        string           `json:"assumption"`
	PathTruncated     bool             `json:"path_truncated,omitempty"`
	EvidenceTruncated bool             `json:"evidence_truncated,omitempty"`
}

// Hop identifies the exact relationship selected for a visible path step.
type Hop struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Relation   string `json:"relation"`
	Confidence string `json:"confidence"`
}

type Report struct {
	Selected         model.Node       `json:"selected"`
	Scenario         string           `json:"scenario"`
	Assessment       Assessment       `json:"assessment"`
	Findings         []Finding        `json:"findings"`
	Risk             string           `json:"risk"`
	RiskScore        int              `json:"risk_score"`
	RiskExplanation  string           `json:"risk_explanation"`
	ObservedCount    int              `json:"observed_count"`
	InferredCount    int              `json:"inferred_count"`
	ByKind           map[string]int   `json:"by_kind"`
	Impacts          []Impacted       `json:"impacts"`
	DetailsLimited   bool             `json:"details_limited,omitempty"`
	Coverage         []model.Coverage `json:"coverage"`
	CoverageState    string           `json:"coverage_state"`
	CoverageLimits   []model.Coverage `json:"coverage_limits"`
	RelevantCoverage []model.Coverage `json:"-"` // Used by recovery to check observation age within this scenario.
	Warnings         []string         `json:"warnings,omitempty"`
	Disclaimer       string           `json:"disclaimer"`
}

type Assessment struct {
	Mechanism    string   `json:"mechanism"`
	Assumption   string   `json:"assumption"`
	ManualChecks []string `json:"manual_checks"`
}

type scenarioDefinition struct {
	Assessment
	observedWeight int
	inferredWeight int
}

var scenarios = map[string]scenarioDefinition{
	"failure": {Assessment{
		Mechanism: "availability_loss", Assumption: "A prerequisite becomes unavailable. Dependents may lose access while it is down.",
		ManualChecks: []string{"Confirm the component and its source coverage.", "Review the direct consumers and verify downstream services when access returns."},
	}, 12, 4},
	"remove": {Assessment{
		Mechanism: "permanent_removal", Assumption: "The component is removed without a working replacement. Existing references may remain.",
		ManualChecks: []string{"Identify and relocate required data or references before removal.", "Verify a replacement, recovery prerequisites, and a rollback option."},
	}, 14, 5},
	"update": {Assessment{
		Mechanism: "restart_or_recreation", Assumption: "An update can interrupt the current endpoint or replace its configuration when it restarts.",
		ManualChecks: []string{"Compare desired and current settings, then review restart requirements.", "Verify mounted data, published ports, and upstream service health after the update."},
	}, 7, 3},
	"migration": {Assessment{
		Mechanism: "migration_cutover", Assumption: "A cutover can change access to disks, paths, or endpoints until target mappings are verified.",
		ManualChecks: []string{"Verify target storage and network mappings before cutover.", "Confirm required data is available in the target and retain a rollback option."},
	}, 9, 4},
	"path_change": {Assessment{
		Mechanism: "storage_path_change", Assumption: "Consumers may retain the old path and lose access until their mappings are updated.",
		ManualChecks: []string{"Review bind destinations and VM disk references that use the selected path.", "Verify the new path, backing storage, and access after changing the mapping."},
	}, 11, 4},
	"network_change": {Assessment{
		Mechanism: "network_reachability_change", Assumption: "A network change may interrupt attached endpoints or change their addresses and routes.",
		ManualChecks: []string{"Review active attachments and stored attachments separately.", "Verify expected routes and endpoint connectivity after the network change."},
	}, 10, 4},
}

type pathState struct {
	id       string
	inferred bool
	depth    int
	via      *model.Edge
	parent   *pathState
}

type visitKey struct {
	id       string
	inferred bool
}

type dependencyTrace struct {
	incoming map[string][]*model.Edge
	affected map[string]*pathState
}

// Analyze calculates potential impact from the supplied immutable snapshot.
// An observed explanation is preferred to an inferred one, then by depth.
// Path and evidence details are bounded independently of the total counts.
func Analyze(g model.Graph, selectedID, scenario string) (Report, error) {
	return AnalyzeAt(g, selectedID, scenario, time.Time{})
}

// AnalyzeAt assesses freshness at the requested time while preserving the captured relationships.
// A zero time evaluates the graph as of capture.
func AnalyzeAt(g model.Graph, selectedID, scenario string, now time.Time) (Report, error) {
	report, _, err := analyze(g, selectedID, scenario, coverageBySource(g, now), now, nil)
	return report, err
}

func analyze(g model.Graph, selectedID, scenario string, coverage map[string]model.Coverage, now time.Time, planPortFindings []Finding) (Report, dependencyTrace, error) {
	definition, supported := scenarios[scenario]
	if !supported {
		return Report{}, dependencyTrace{}, fmt.Errorf("unsupported scenario %q", scenario)
	}
	nodes := make(map[string]model.Node, len(g.Nodes))
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	selected, exists := nodes[selectedID]
	if !exists {
		return Report{}, dependencyTrace{}, fmt.Errorf("unknown node %q", selectedID)
	}
	if err := checkScenario(selected.Kind, scenario); err != nil {
		return Report{}, dependencyTrace{}, err
	}

	reverse := make(map[string][]*model.Edge)
	for i := range g.Edges {
		edge := &g.Edges[i]
		if configuredNetworkAssignment(*edge, nodes[edge.From], nodes[edge.To]) {
			continue
		}
		reverse[edge.To] = append(reverse[edge.To], edge)
	}
	for _, links := range reverse {
		sort.Slice(links, func(i, j int) bool { return edgeBefore(links[i], links[j]) })
	}
	found, unclassified := traceDependencies(reverse, selected, scenario)
	ordered := make([]*pathState, 0, len(found))
	for _, path := range found {
		ordered = append(ordered, path)
	}
	sort.Slice(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.inferred != b.inferred {
			return !a.inferred
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		if nodes[a.id].Name != nodes[b.id].Name {
			return nodes[a.id].Name < nodes[b.id].Name
		}
		return a.id < b.id
	})

	report := Report{
		Selected: selected, Scenario: scenario, Assessment: definition.Assessment,
		Coverage: model.ReportCoverage(g.Coverage),
		ByKind:   make(map[string]int), Impacts: make([]Impacted, 0, min(len(ordered), maxDetailedImpacts)),
		DetailsLimited: len(ordered) > maxDetailedImpacts,
		Disclaimer:     "Evidence-backed configuration dependencies do not guarantee an outage. Impact is a scenario estimate, not a command to change the system.",
	}
	report.Assessment.ManualChecks = slices.Clone(report.Assessment.ManualChecks)
	for _, path := range ordered {
		report.ByKind[nodes[path.id].Kind]++
		if path.inferred {
			report.InferredCount++
		} else {
			report.ObservedCount++
		}
		if len(report.Impacts) < maxDetailedImpacts {
			item := explainImpact(path, nodes[path.id], selectedID)
			report.DetailsLimited = report.DetailsLimited || item.PathTruncated || item.EvidenceTruncated
			report.Impacts = append(report.Impacts, item)
		}
	}

	checks := preflight(g, coverage, nodes, selected, scenario, found, unclassified, now, planPortFindings)
	report.Findings, report.CoverageState, report.CoverageLimits = checks.findings, checks.coverageState, model.ReportCoverage(checks.coverageLimits)
	report.RelevantCoverage = checks.relevantCoverage
	for _, warning := range g.Warnings {
		if warning != model.VirtualShareBackingWarning || checks.virtualShare {
			report.Warnings = append(report.Warnings, warning)
		}
	}
	if report.DetailsLimited {
		report.Warnings = append(report.Warnings, "Some impact details are abbreviated to keep this report usable. Counts include every discovered impact.")
	}
	if unclassified {
		report.Warnings = append(report.Warnings, "Some relationship types have no defined scenario semantics. They were excluded from the impact count.")
	}
	for _, source := range report.CoverageLimits {
		status := source.Status
		if source.Stale {
			status += ", stale"
		}
		report.Warnings = append(report.Warnings, "Coverage incomplete: "+source.Source+" ("+status+")")
	}
	if len(ordered) == 0 {
		report.Warnings = append(report.Warnings, "No downstream dependencies discovered; absence of evidence is not proof of safety.")
	}
	sort.Strings(report.Warnings)
	report.Warnings = slices.Compact(report.Warnings)
	scoreRisk(&report, ordered, nodes, definition, report.CoverageState != "complete")
	return report, dependencyTrace{incoming: reverse, affected: found}, nil
}

func hopForEdge(edge *model.Edge) Hop {
	return Hop{From: edge.From, To: edge.To, Relation: edge.Relation, Confidence: edge.Confidence}
}

func edgeBefore(a, b *model.Edge) bool {
	if a.Confidence != b.Confidence {
		return a.Confidence == "observed"
	}
	if a.From != b.From {
		return a.From < b.From
	}
	return a.Relation < b.Relation
}

func traceDependencies(reverse map[string][]*model.Edge, selected model.Node, scenario string) (map[string]*pathState, bool) {
	queue := []*pathState{{id: selected.ID}}
	visited := map[visitKey]bool{{id: selected.ID}: true, {id: selected.ID, inferred: true}: true}
	found := make(map[string]*pathState)
	unclassified := false
	for head := 0; head < len(queue); head++ {
		current := queue[head]
		for _, edge := range reverse[current.id] {
			allowed, known := impactRelation(edge.Relation, scenario, selected.Kind, current.depth == 0)
			unclassified = unclassified || !known
			if !allowed {
				continue
			}
			inferred := current.inferred || edge.Confidence != "observed"
			key := visitKey{edge.From, inferred}
			if visited[key] {
				continue
			}
			visited[key] = true
			next := &pathState{id: edge.From, inferred: inferred, depth: current.depth + 1, via: edge, parent: current}
			queue = append(queue, next)
			previous, exists := found[edge.From]
			if !exists || (previous.inferred && !inferred) {
				found[edge.From] = next
			}
		}
	}
	return found, unclassified
}

func impactRelation(relation, scenario, selectedKind string, direct bool) (allowed, known bool) {
	switch relation {
	case "configured_for", "protected_by":
		return false, true // Saved settings and backup associations describe planning context.
	case "pool_member":
		return direct && selectedKind == "disk" && (scenario == "failure" || scenario == "remove"), true
	}
	switch relation {
	case "requires", "routes_to", "shares_network_namespace":
		return true, true
	case "mounts", "disk_on", "reads_from", "hosted_on", "within_share", "attached_to":
	default:
		return false, false
	}
	if !direct || scenario == "failure" || scenario == "remove" {
		return true, true
	}
	storageRelation := relation != "attached_to"
	switch scenario {
	case "network_change":
		return !storageRelation, true
	case "path_change":
		return storageRelation, true
	case "migration":
		return selectedKind != "vm" && storageRelation, true
	case "update":
		switch selectedKind {
		case "network":
			return !storageRelation, true
		case "pool", "disk", "share", "storage_path":
			return storageRelation, true
		default:
			return false, true
		}
	}
	return false, true
}

func explainImpact(path *pathState, node model.Node, selectedID string) Impacted {
	classification := "observed"
	if path.inferred {
		classification = "inferred"
	}
	mechanism, assumption := impactDescription(path.depth, path.via.Relation)
	impact := Impacted{
		ID: node.ID, Name: node.Name, Kind: node.Kind, Classification: classification, Depth: path.depth,
		Mechanism: mechanism, Assumption: assumption, Path: make([]string, 0, min(path.depth+1, maxDetailedPathNodes)),
		Hops:     make([]Hop, 0, min(path.depth, maxDetailedPathNodes-1)),
		Evidence: make([]model.Evidence, 0),
	}
	seenEvidence := make(map[model.Evidence]bool)
	var previous *model.Edge
	for step := path; step != nil; step = step.parent {
		if len(impact.Path) == maxDetailedPathNodes-1 && step.parent != nil {
			impact.PathTruncated = true
			// End the abbreviated path with the real target. The flag identifies the omitted hops.
			impact.Path = append(impact.Path, selectedID)
			break
		}
		impact.Path = append(impact.Path, step.id)
		if previous != nil {
			impact.Hops = append(impact.Hops, hopForEdge(previous))
		}
		previous = step.via
		if step.via == nil {
			continue
		}
		for _, evidence := range step.via.Evidence {
			if seenEvidence[evidence] {
				continue
			}
			if len(impact.Evidence) == maxEvidencePerImpact {
				impact.EvidenceTruncated = true
				break
			}
			seenEvidence[evidence] = true
			var cutSource, cutDetail bool
			evidence.Source, cutSource = shorten(evidence.Source)
			evidence.Detail, cutDetail = shorten(evidence.Detail)
			impact.EvidenceTruncated = impact.EvidenceTruncated || cutSource || cutDetail
			impact.Evidence = append(impact.Evidence, evidence)
		}
	}
	impact.EvidenceTruncated = impact.EvidenceTruncated || impact.PathTruncated
	return impact
}

func shorten(text string) (string, bool) {
	if len(text) <= maxEvidenceFieldSize {
		return text, false
	}
	return strings.ToValidUTF8(text[:maxEvidenceFieldSize], "") + "…", true
}

func impactDescription(depth int, relation string) (mechanism, assumption string) {
	if depth > 1 {
		return "downstream_dependency", "An intermediate dependency would need to be disrupted first."
	}
	switch relation {
	case "mounts", "reads_from", "hosted_on", "within_share":
		return "storage_access", "The consumer still relies on the recorded storage or path reference."
	case "disk_on":
		return "vm_disk_access", "The virtual disk source must remain reachable under its recorded mapping."
	case "attached_to":
		return "network_attachment", "The recorded network attachment or route must continue to work."
	case "shares_network_namespace":
		return "shared_network_namespace", "The consumer relies on the target container's network namespace."
	default:
		return "service_endpoint", "The consumer needs the recorded dependency to remain reachable."
	}
}

func scoreRisk(report *Report, paths []*pathState, nodes map[string]model.Node, definition scenarioDefinition, incomplete bool) {
	score := min(100, report.ObservedCount*definition.observedWeight+report.InferredCount*definition.inferredWeight)
	for _, path := range paths {
		if !path.inferred && nodes[path.id].Criticality == "high" {
			score = min(100, score+15)
		}
	}
	if report.Selected.Criticality == "high" {
		score = min(100, score+10)
	}
	blocker := false
	for _, finding := range report.Findings {
		blocker = blocker || finding.Severity == "blocker"
	}
	if blocker {
		score = max(score, 55)
	}
	report.RiskScore, report.Risk = score, "low"
	report.RiskExplanation = "Qualitative estimate based on the scenario, dependency counts, criticality, and observed blockers."
	if incomplete {
		report.RiskExplanation += " Incomplete coverage or evidence limits the scope of the assessment."
	}
	switch {
	case incomplete && report.ObservedCount == 0 && !blocker:
		report.Risk = "unknown"
		report.RiskExplanation = "Coverage or evidence is incomplete. The assessment cannot establish risk for this change."
	case score >= 80:
		report.Risk = "critical"
	case score >= 55:
		report.Risk = "high"
	case score >= 25:
		report.Risk = "moderate"
	}
}

func checkScenario(kind, scenario string) error {
	switch scenario {
	case "network_change":
		if kind != "network" {
			return errors.New("network_change requires a network node")
		}
	case "path_change":
		if kind != "storage_path" && kind != "pool" {
			return errors.New("path_change requires storage_path or pool")
		}
	case "migration":
		if kind != "pool" && kind != "storage_path" && kind != "vm" {
			return errors.New("migration requires pool, storage_path, or vm")
		}
	}
	return nil
}
