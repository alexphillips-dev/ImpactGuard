package recovery

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
)

type Catalog struct {
	Version string   `json:"schema_version"`
	Records []Record `json:"records"`
}

type Record struct {
	ScopeID             string `json:"scope_id"`
	ArtifactSHA256      string `json:"artifact_sha256"`
	BackupAt            string `json:"backup_at"`
	ReadableAt          string `json:"readable_at"`
	IndependentLocation bool   `json:"independent_failure_domain"`
	Restore             *Drill `json:"restore_drill"`
}

type Drill struct {
	ArtifactSHA256 string `json:"artifact_sha256"`
	ScopeID        string `json:"scope_id"`
	CompletedAt    string `json:"completed_at"`
	Result         string `json:"result"`
	Validation     string `json:"validation"`
}

type Plan struct {
	ScopeID       string           `json:"scope_id"`
	Selected      string           `json:"selected"`
	CollectedAt   string           `json:"collected_at"`
	Scenario      string           `json:"scenario"`
	Readiness     string           `json:"readiness"`
	Basis         string           `json:"basis"`
	Order         []string         `json:"restore_order"`
	Unresolved    []string         `json:"unresolved_order"`
	Prerequisites []string         `json:"external_prerequisites"`
	Checks        []string         `json:"checks"`
	Coverage      []model.Coverage `json:"coverage"`
}

var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func DecodeCatalog(input io.Reader) (Catalog, error) {
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(raw) > limit {
		return Catalog{}, errors.New("backup catalog exceeds size limit or could not be read")
	}
	if err := strictjson.Check(raw, ""); err != nil {
		return Catalog{}, errors.New("invalid backup evidence document")
	}
	var catalog Catalog
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&catalog); err != nil || catalog.Version != "1.0" || catalog.Records == nil || len(catalog.Records) > 1000 {
		return Catalog{}, errors.New("invalid backup evidence catalog")
	}
	for _, record := range catalog.Records {
		if !digest.MatchString(record.ScopeID) || !digest.MatchString(record.ArtifactSHA256) {
			return Catalog{}, errors.New("backup evidence requires exact scope and artifact SHA-256")
		}
		if _, err := time.Parse(time.RFC3339, record.BackupAt); err != nil {
			return Catalog{}, errors.New("backup evidence has invalid backup_at")
		}
		if _, err := time.Parse(time.RFC3339, record.ReadableAt); err != nil {
			return Catalog{}, errors.New("backup evidence has invalid readable_at")
		}
	}
	return catalog, nil
}

type scopeRelation struct {
	From     string
	To       string
	Relation string
}

type scopeFact struct {
	Source string
	Detail string
}

type scopeLink struct {
	scopeRelation
	Facts []scopeFact `json:",omitempty"`
}

type vmDefinitionScope struct {
	VM      string
	Current []scopeLink
	Saved   []scopeLink
}

type vmDefinitionFacts struct {
	current map[scopeRelation][]scopeFact
	saved   map[scopeRelation][]scopeFact
}

func addVMDefinitionFact(views map[string]vmDefinitionFacts, key scopeRelation, fact scopeFact, view string) {
	if view != "current" && view != "saved" {
		return
	}
	facts, exists := views[key.From]
	if !exists {
		facts = vmDefinitionFacts{current: make(map[scopeRelation][]scopeFact), saved: make(map[scopeRelation][]scopeFact)}
		views[key.From] = facts
	}
	if view == "current" {
		facts.current[key] = append(facts.current[key], fact)
	} else {
		facts.saved[key] = append(facts.saved[key], fact)
	}
}

func divergentVMDefinitions(vms map[string]vmDefinitionFacts) []vmDefinitionScope {
	var divergent []vmDefinitionScope
	for id, views := range vms {
		current, saved := orderedScopeLinks(views.current), orderedScopeLinks(views.saved)
		if !slices.EqualFunc(current, saved, func(a, b scopeLink) bool {
			return a.scopeRelation == b.scopeRelation && slices.Equal(a.Facts, b.Facts)
		}) {
			divergent = append(divergent, vmDefinitionScope{VM: id, Current: current, Saved: saved})
		}
	}
	slices.SortFunc(divergent, func(a, b vmDefinitionScope) int { return cmp.Compare(a.VM, b.VM) })
	return divergent
}

func scopeLinks(graph model.Graph, wanted map[string]bool) ([]scopeLink, []vmDefinitionScope, []vmDefinitionScope) {
	nodes := make(map[string]model.Node, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
	}
	vmDisks, vmNetworks := make(map[string]vmDefinitionFacts), make(map[string]vmDefinitionFacts)
	links := make(map[scopeRelation][]scopeFact)
	for _, edge := range graph.Edges {
		if edge.Confidence != "observed" || edge.Relation == "protected_by" || !wanted[edge.From] {
			continue
		}
		relation := edge.Relation
		from, to := nodes[edge.From], nodes[edge.To]
		if model.IsWorkloadNetworkMembership(relation, from.Kind, to.Kind) {
			relation = model.WorkloadNetworkMembershipRelation
		} else if relation == "configured_for" {
			if from.Kind != "vm" || to.Kind != "storage_path" || !slices.ContainsFunc(edge.Evidence, func(e model.Evidence) bool {
				return model.VMDefinitionView(e) == "saved"
			}) {
				continue
			}
			relation = "disk_on"
		}
		key := scopeRelation{From: edge.From, To: edge.To, Relation: relation}
		facts := links[key]
		tracksViews := from.Kind == "vm" && from.Attributes[model.VMSavedDefinitionAttribute] == "complete"
		for _, evidence := range edge.Evidence {
			detail := evidence.Detail
			view := model.VMDefinitionView(evidence)
			switch {
			case relation == "mounts" && evidence.Source == "docker inspect":
				// The host path identifies the node. The record also describes destination and access mode.
			case relation == "disk_on" && evidence.Source == model.LibvirtDefinitionSource:
				if edge.Relation == "configured_for" && view != "saved" {
					continue
				}
				detail = strings.TrimSuffix(detail, model.VMCurrentDefinitionSuffix)
				detail = strings.TrimSuffix(detail, model.VMSavedDefinitionSuffix)
			case relation == model.WorkloadNetworkMembershipRelation && tracksViews && evidence.Source == model.LibvirtDefinitionSource:
				detail = strings.TrimSuffix(detail, model.VMCurrentDefinitionSuffix)
				detail = strings.TrimSuffix(detail, model.VMSavedDefinitionSuffix)
				// Keep the legacy union fingerprint for matching views.
				addVMDefinitionFact(vmNetworks, key, scopeFact{Source: evidence.Source, Detail: detail}, view)
				continue
			default:
				continue
			}
			fact := scopeFact{Source: evidence.Source, Detail: detail}
			facts = append(facts, fact)
			if tracksViews && relation == "disk_on" && to.Kind == "storage_path" {
				addVMDefinitionFact(vmDisks, key, fact, view)
			}
		}
		links[key] = facts
	}
	return orderedScopeLinks(links), divergentVMDefinitions(vmDisks), divergentVMDefinitions(vmNetworks)
}

func orderedScopeLinks(links map[scopeRelation][]scopeFact) []scopeLink {
	scoped := make([]scopeLink, 0, len(links))
	for relation, facts := range links {
		slices.SortFunc(facts, func(a, b scopeFact) int {
			return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Detail, b.Detail))
		})
		scoped = append(scoped, scopeLink{scopeRelation: relation, Facts: slices.Compact(facts)})
	}
	slices.SortFunc(scoped, func(a, b scopeLink) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Relation, b.Relation))
	})
	return scoped
}

// Build derives a manual checklist from observed configuration. No evidence
// catalog can establish recoverability outside its exact scope and artifact.
func Build(graph model.Graph, report analysis.Report, catalog Catalog, now time.Time) Plan {
	selected := report.Selected.ID
	wanted := map[string]bool{selected: true}
	for _, item := range report.Impacts {
		if item.Classification == "observed" {
			wanted[item.ID] = true
		}
	}
	rank := make(map[string]int, len(wanted))
	for id := range wanted {
		rank[id] = 0
	}
	dependents := make(map[string][]string)
	external := make(map[string]bool)
	links, vmDisks, vmNetworks := scopeLinks(graph, wanted)
	for _, link := range links {
		if !wanted[link.To] {
			external[link.To] = true
			continue
		}
		rank[link.From]++
		dependents[link.To] = append(dependents[link.To], link.From)
	}
	version := 2
	if len(vmDisks) > 0 || len(vmNetworks) > 0 {
		version = 3
	}
	scope, _ := json.Marshal(struct {
		Version    int
		Selected   string
		Relations  []scopeLink
		VMDisks    []vmDefinitionScope `json:",omitempty"`
		VMNetworks []vmDefinitionScope `json:",omitempty"`
	}{Version: version, Selected: selected, Relations: links, VMDisks: vmDisks, VMNetworks: vmNetworks})
	scopeID := fmt.Sprintf("%x", sha256.Sum256(scope))
	readiness, basis := assessCurrentScope(scopeID, graph, report, wanted, catalog, now)
	plan := Plan{
		ScopeID: scopeID, Selected: selected, CollectedAt: graph.CollectedAt, Scenario: report.Scenario,
		Readiness: readiness, Basis: basis, Order: []string{}, Unresolved: []string{},
		Prerequisites: []string{}, Coverage: model.ReportCoverage(graph.Coverage),
		Checks: []string{
			"Capture current workload, storage, and network mappings and retain a rollback copy.",
			"Confirm the selected component and all physical backing paths in Unraid.",
			"Review independent backup scope and complete a restore drill before destructive maintenance.",
			"Use the appropriate Unraid manual procedure and validate workload access before ending maintenance.",
			"If validation fails, stop changes, preserve source data, and follow the independently verified rollback procedure.",
		},
	}
	if report.InferredCount > 0 {
		plan.Checks = append(plan.Checks, "Verify possible dependencies separately. The restore order covers observed relationships.")
	}
	for id := range external {
		plan.Prerequisites = append(plan.Prerequisites, id)
	}
	sort.Strings(plan.Prerequisites)
	if len(plan.Prerequisites) > 256 {
		plan.Prerequisites = plan.Prerequisites[:256]
		plan.Checks = append(plan.Checks, "Verify additional external prerequisites in the full inventory.")
	}
	for id, degree := range rank {
		if degree == 0 {
			plan.Order = append(plan.Order, id)
		}
	}
	sort.Strings(plan.Order)
	for i := 0; i < len(plan.Order); i++ {
		id := plan.Order[i]
		delete(rank, id)
		start := len(plan.Order)
		for _, dependent := range dependents[id] {
			rank[dependent]--
			if rank[dependent] == 0 {
				plan.Order = append(plan.Order, dependent)
			}
		}
		sort.Strings(plan.Order[start:])
	}
	for id := range rank {
		plan.Unresolved = append(plan.Unresolved, id)
	}
	if len(plan.Unresolved) != 0 {
		sort.Strings(plan.Unresolved)
		plan.Checks = append(plan.Checks, "Resolve cyclic dependency ordering manually before attempting recovery.")
	}
	if readiness != "verified_restore" {
		plan.Checks = append(plan.Checks, "Pause destructive maintenance until the needed restore evidence is available.")
	}
	return plan
}

func assessCurrentScope(scopeID string, graph model.Graph, report analysis.Report, wanted map[string]bool, catalog Catalog, now time.Time) (string, string) {
	if report.DetailsLimited {
		return "unknown", "This report contains only part of the affected inventory. Confirm the full recovery scope before validating a backup."
	}
	if graph.Origin == "synthetic-demo" && len(catalog.Records) == 0 {
		return assess(scopeID, catalog, now)
	}
	if !analysis.ObservationCurrent(graph.CollectedAt, now) {
		return "unknown", "Refresh stale inventory before comparing restore evidence with configuration."
	}
	for _, source := range report.RelevantCoverage {
		if source.Stale || source.ObservedAt != "" && !analysis.ObservationCurrent(source.ObservedAt, now) {
			return "unknown", "Refresh stale inventory before comparing restore evidence with configuration."
		}
	}
	if report.CoverageState != "complete" || !completeVMScope(graph, wanted, now) {
		return "unknown", "This report contains only part of the affected inventory. Confirm the full recovery scope before validating a backup."
	}
	return assess(scopeID, catalog, now)
}

func completeVMScope(graph model.Graph, wanted map[string]bool, now time.Time) bool {
	if graph.Origin != "unraid-host" {
		return true
	}
	includesVM := false
	for _, node := range graph.Nodes {
		if !wanted[node.ID] || node.Kind != "vm" {
			continue
		}
		includesVM = true
		quality, state := node.Attributes[model.VMSavedDefinitionAttribute], node.Attributes["state"]
		switch {
		case quality == "complete", quality == "transient":
		case quality == "" && (state == "shut off" || state == "crashed"):
		default:
			return false
		}
	}
	if !includesVM {
		return true
	}
	inventory := 0
	for _, source := range graph.Coverage {
		if source.Source == "libvirt" {
			inventory++
		}
		if (source.Source == "libvirt" || source.Source == "libvirt-dependencies") &&
			(source.Status != "complete" || source.Stale || !analysis.ObservationCurrent(source.ObservedAt, now)) {
			return false
		}
	}
	return inventory == 1
}

func assess(scope string, catalog Catalog, now time.Time) (string, string) {
	unverified := false
	for _, record := range catalog.Records {
		if record.ScopeID != scope || !record.IndependentLocation {
			continue
		}
		backup, err1 := time.Parse(time.RFC3339, record.BackupAt)
		readable, err2 := time.Parse(time.RFC3339, record.ReadableAt)
		if err1 != nil || err2 != nil || readable.Before(backup) || readable.After(now) || now.Sub(backup) > 30*24*time.Hour {
			continue
		}
		unverified = true
		drill := record.Restore
		if drill == nil || drill.ArtifactSHA256 != record.ArtifactSHA256 || drill.ScopeID != scope || drill.Result != "passed" || strings.TrimSpace(drill.Validation) == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, drill.CompletedAt)
		if err == nil && !at.Before(backup) && !at.After(now) {
			return "verified_restore", "Operator evidence records a successful drill of the same artifact and dependency scope."
		}
	}
	if unverified {
		return "backup_present_unverified", "Operator evidence records a readable independent backup for this scope."
	}
	return "unknown", "Current matching backup or restore-drill evidence is unavailable."
}
