package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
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
	if err := graph.CheckDocument(raw); err != nil {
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
	var relations [][3]string
	for _, edge := range graph.Edges {
		if edge.Confidence != "observed" || edge.Relation == "protected_by" || edge.Relation == "configured_for" || !wanted[edge.From] {
			continue
		}
		relations = append(relations, [3]string{edge.From, edge.To, edge.Relation})
		if !wanted[edge.To] {
			external[edge.To] = true
			continue
		}
		rank[edge.From]++
		dependents[edge.To] = append(dependents[edge.To], edge.From)
	}
	sort.Slice(relations, func(i, j int) bool {
		a, b := relations[i], relations[j]
		for k := range a {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return false
	})
	scope, _ := json.Marshal(struct {
		Selected  string
		Relations [][3]string
	}{selected, relations})
	scopeID := fmt.Sprintf("%x", sha256.Sum256(scope))
	readiness, basis := assess(scopeID, catalog, now)
	for _, source := range graph.Coverage {
		if source.Stale {
			readiness = "unknown"
			basis = "Refresh stale inventory before comparing restore evidence with configuration."
			break
		}
	}
	if report.DetailsLimited {
		readiness = "unknown"
		basis = "This report contains only part of the affected inventory. Confirm the full recovery scope before validating a backup."
	}
	plan := Plan{
		ScopeID: scopeID, Selected: selected, CollectedAt: graph.CollectedAt, Scenario: report.Scenario,
		Readiness: readiness, Basis: basis, Order: []string{}, Unresolved: []string{},
		Prerequisites: []string{}, Coverage: append([]model.Coverage{}, graph.Coverage...),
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
		if drill == nil || drill.ArtifactSHA256 != record.ArtifactSHA256 || drill.ScopeID != scope || drill.Result != "passed" || drill.Validation == "" {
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
