package analysis

import (
	"cmp"
	"slices"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const CaptureStaleAfter = 15 * time.Minute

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
	if source == "docker-templates" {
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

func coverageBySource(graph model.Graph) map[string]model.Coverage {
	bySource := make(map[string]model.Coverage, len(graph.Coverage))
	for _, source := range graph.Coverage {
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
