package analysis

import (
	"cmp"
	"slices"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const CaptureStaleAfter = 15 * time.Minute

// ObservationCurrent uses the same age and clock bounds for current assessments.
func ObservationCurrent(when string, now time.Time) bool {
	at, err := time.Parse(time.RFC3339, when)
	return err == nil && ObservationState(at, now, false) == "current"
}

// ObservationState applies the common clock and freshness bounds while
// retaining the reason current evidence could not be used.
func ObservationState(at, now time.Time, stale bool) string {
	switch {
	case at.IsZero():
		return "malformed"
	case at.After(now):
		return "future"
	case stale || now.Sub(at) >= CaptureStaleAfter:
		return "stale"
	default:
		return "current"
	}
}

func snapshotReference(g model.Graph) time.Time {
	captured, err := time.Parse(time.RFC3339, g.CollectedAt)
	if err != nil {
		return time.Time{}
	}
	reference := captured
	for _, row := range g.Coverage {
		if row.Stale || row.Source == "unraid-api" || (row.Status != "complete" && row.Status != "partial") {
			continue
		}
		// Source collection can finish after the generation's start time.
		if observed, err := time.Parse(time.RFC3339, row.ObservedAt); err == nil &&
			observed.After(reference) && observed.Sub(captured) < CaptureStaleAfter {
			reference = observed
		}
	}
	return reference
}

func assessmentReference(g model.Graph, now time.Time) time.Time {
	if now.IsZero() || g.Origin == "synthetic-demo" {
		return snapshotReference(g)
	}
	return now
}

type coverageScope struct {
	sources               map[string]bool // true for sources expected in a native host capture
	all                   bool
	directPathsAllChecked bool
}

func (s *coverageScope) includeNode(node model.Node) {
	includeDocker := func() {
		s.sources["docker"] = true
		s.sources["docker-dependencies"] = false // Emitted only when dependency discovery is limited.
		s.sources["docker-engine"] = false
		s.sources["operator-dependencies"] = false
	}
	includeVMs := func() {
		s.sources["libvirt"] = true
		s.sources["libvirt-dependencies"] = false // Emitted only when dependency discovery is limited.
	}
	switch node.Kind {
	case "container":
		includeDocker()
	case "docker_template":
		s.sources["docker-templates"] = true
	case "vm":
		includeVMs()
	case "network":
		namespace, manager := node.Attributes["namespace"], node.Attributes["manager"]
		if namespace == "" {
			namespace = manager
		}
		if manager != "" && namespace != manager {
			namespace = ""
		}
		if namespace != "libvirt" {
			includeDocker()
		}
		if namespace != "docker" {
			includeVMs()
		}
	case "pool", "disk", "share", "storage_path":
		// Either workload collector may have configured references to storage.
		// A disabled VM manager does not establish what its stored definitions contain.
		includeDocker()
		includeVMs()
		s.sources["unraid-storage"] = true
		s.sources["unraid-shares"] = false
		s.sources["storage-path-resolution"] = true
		s.sources["storage"] = false // Synthetic storage source.
	default:
		// Custom or generic nodes do not establish a collector boundary.
		s.all = true
	}
}

func (s coverageScope) includes(source string) bool {
	_, inScope := s.sources[source]
	switch source {
	case "unraid-api":
		// These observations enrich status; they do not discover dependencies.
		return false
	case "docker-templates":
		// Template-only coverage is relevant to saved configuration.
		return inScope
	}
	// Unknown collector names cannot safely be ruled out.
	return s.all || inScope || !knownCoverageSource(source)
}

func knownCoverageSource(source string) bool {
	switch source {
	case "docker", "docker-dependencies", "docker-engine", "docker-templates", "operator-dependencies",
		"libvirt", "libvirt-dependencies", "unraid-storage", "unraid-shares", "storage-path-resolution", "storage":
		return true
	default:
		return false
	}
}

const (
	coverageCurrent = iota
	coveragePartial
	coverageStale
	coverageUnavailable
)

func coverageQuality(coverage model.Coverage, origin string) int {
	if coverage.Status != "complete" && coverage.Status != "partial" &&
		!(coverage.Status == "demo" && origin == "synthetic-demo") {
		return coverageUnavailable
	}
	if coverage.Stale {
		return coverageStale
	}
	if coverage.Status == "partial" {
		return coveragePartial
	}
	return coverageCurrent
}

func effectiveCoverageRow(source model.Coverage, origin string, reference time.Time, captureExpired bool) model.Coverage {
	if !reference.IsZero() && coverageQuality(source, origin) <= coveragePartial &&
		(captureExpired || source.ObservedAt != "" && !ObservationCurrent(source.ObservedAt, reference)) {
		source.Stale = true
	}
	return source
}

// EffectiveCoverage describes the evidence usable at the time of the query.
// This derived view does not change the snapshot bytes or snapshot ID.
func EffectiveCoverage(g model.Graph, now time.Time) []model.Coverage {
	reference := assessmentReference(g, now)
	captureExpired := !reference.IsZero() && !ObservationCurrent(g.CollectedAt, reference)
	rows := make([]model.Coverage, len(g.Coverage))
	for i, source := range g.Coverage {
		rows[i] = effectiveCoverageRow(source, g.Origin, reference, captureExpired)
	}
	return rows
}

// SnapshotFreshness distinguishes the age of the capture from the usefulness
// of its source observations.
func SnapshotFreshness(g model.Graph, now time.Time) (string, string) {
	if g.Origin == "synthetic-demo" {
		return "demo", "demo"
	}
	captured, _ := time.Parse(time.RFC3339, g.CollectedAt)
	state := ObservationState(captured, now, false)
	if state == "future" || state == "malformed" {
		return "unknown", "unknown"
	}
	available := len(g.Nodes) != 0
	stale, future := state == "stale", false
	for _, source := range g.Coverage {
		available = available || source.Status == "complete" || source.Status == "partial"
		at, _ := time.Parse(time.RFC3339, source.ObservedAt)
		future = future || ObservationState(at, now, source.Stale) == "future"
		stale = stale || effectiveCoverageRow(source, g.Origin, now, false).Stale
	}
	if !available {
		return "unknown", "unknown"
	}
	captureFreshness := "fresh"
	if state == "stale" {
		captureFreshness = "stale"
	}
	if future {
		return "unknown", captureFreshness
	}
	if stale {
		return "stale", captureFreshness
	}
	return "fresh", captureFreshness
}

func coverageBySource(graph model.Graph, now time.Time) map[string]model.Coverage {
	bySource := make(map[string]model.Coverage, len(graph.Coverage))
	reference := assessmentReference(graph, now)
	captureExpired := !reference.IsZero() && !ObservationCurrent(graph.CollectedAt, reference)
	for _, source := range graph.Coverage {
		source = effectiveCoverageRow(source, graph.Origin, reference, captureExpired)
		existing, exists := bySource[source.Source]
		if !exists || compareSourceCoverage(source, existing, graph.Origin) > 0 {
			bySource[source.Source] = source
		}
	}
	return bySource
}

func compareSourceCoverage(a, b model.Coverage, origin string) int {
	// Prefer the more conservative row for duplicate sources regardless of order.
	if order := cmp.Compare(coverageQuality(a, origin), coverageQuality(b, origin)); order != 0 {
		return order
	}
	if order := cmp.Compare(a.ObservedAt, b.ObservedAt); order != 0 {
		return order
	}
	if order := cmp.Compare(a.Reason, b.Reason); order != 0 {
		return order
	}
	if order := cmp.Compare(a.Status, b.Status); order != 0 {
		return order
	}
	if a.Stale != b.Stale {
		if a.Stale {
			return 1
		}
		return -1
	}
	return cmp.Compare(a.Detail, b.Detail)
}

func assessCoverage(origin string, bySource map[string]model.Coverage, scope coverageScope, unresolved bool) (string, []model.Coverage, []model.Coverage) {
	limits := []model.Coverage{}
	relevant := make([]model.Coverage, 0, len(bySource))
	fresh := false
	knownCapture := origin == "unraid-host"
	for name, source := range bySource {
		knownCapture = knownCapture || knownCoverageSource(name)
		if !scope.includes(name) {
			continue
		}
		relevant = append(relevant, source)
		quality := coverageQuality(source, origin)
		if name == "storage-path-resolution" && scope.directPathsAllChecked && quality == coveragePartial {
			switch source.Reason {
			case "storage_backing_unresolved", "storage_path_limit":
				// The overall inventory has unresolved or unchecked paths. This
				// scenario's direct prerequisites each have a current result.
				quality = coverageCurrent
			}
		}
		fresh = fresh || quality <= coveragePartial
		if quality > coverageCurrent {
			limits = append(limits, source)
		}
	}
	// Native and collector-specific snapshots must account for the expected source
	// families. Legacy custom collectors may describe the entire graph in one row.
	if knownCapture && origin != "synthetic-demo" {
		for source, expected := range scope.sources {
			if _, exists := bySource[source]; expected && !exists {
				limits = append(limits, model.Coverage{Source: source, Status: "unavailable", Detail: "This capture contains no coverage record for the source."})
			}
		}
	}
	slices.SortFunc(limits, func(a, b model.Coverage) int { return cmp.Compare(a.Source, b.Source) })
	slices.SortFunc(relevant, func(a, b model.Coverage) int { return cmp.Compare(a.Source, b.Source) })
	switch {
	case !fresh:
		return "unknown", limits, relevant
	case unresolved || len(limits) > 0:
		return "partial", limits, relevant
	default:
		return "complete", limits, relevant
	}
}
