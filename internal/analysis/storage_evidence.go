package analysis

import (
	"path"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type StorageObservation struct {
	at    time.Time
	state string
}

// StorageSourceObservation requires an unambiguous observation for the source
// inside the same current window as the enclosing capture.
func StorageSourceObservation(g model.Graph, source string, now time.Time) StorageObservation {
	var record *model.Coverage
	for i := range g.Coverage {
		if g.Coverage[i].Source != source {
			continue
		}
		if record != nil {
			return StorageObservation{state: "coverage_unknown"}
		}
		record = &g.Coverage[i]
	}
	if record == nil || (record.Status != "complete" && record.Status != "partial") {
		return StorageObservation{state: "coverage_unknown"}
	}
	at, err := time.Parse(time.RFC3339, record.ObservedAt)
	if err != nil || at.IsZero() {
		return StorageObservation{state: "coverage_unknown"}
	}
	reference := assessmentReference(g, now)
	captured, _ := time.Parse(time.RFC3339, g.CollectedAt)
	state := ObservationState(captured, reference, false)
	if state == "current" {
		state = ObservationState(at, reference, record.Stale)
	}
	return StorageObservation{at, state}
}

func currentStoragePaths(g model.Graph, coverage map[string]model.Coverage, now time.Time) bool {
	if g.Origin == "unraid-host" {
		return StorageSourceObservation(g, "storage-path-resolution", now).state == "current"
	}
	source, exists := coverage["storage-path-resolution"]
	return exists && coverageQuality(source, g.Origin) <= coveragePartial
}

func (source StorageObservation) RequireSameTime(other StorageObservation) StorageObservation {
	if source.state != "current" {
		return source
	}
	if other.state != "current" {
		return StorageObservation{source.at, other.state}
	}
	if !other.at.Equal(source.at) {
		return StorageObservation{source.at, "different_observation"}
	}
	return source
}

// Recorded compares an attribute's timestamp with the accepted source time.
func (source StorageObservation) Recorded(raw string) string {
	if raw == "" {
		return "not_captured"
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil || at.IsZero() {
		return "malformed"
	}
	if source.state == "coverage_unknown" {
		return source.state
	}
	if !at.Equal(source.at) {
		return "different_observation"
	}
	return source.state
}

// FilePlacementCandidates indexes the inferred hosting relationships that
// a virtual path's verified file counts may reference.
func FilePlacementCandidates(g model.Graph) map[string]map[string]bool {
	kinds := make(map[string]string, len(g.Nodes))
	for _, node := range g.Nodes {
		kinds[node.ID] = node.Kind
	}
	paths := make(map[string]map[string]bool)
	for _, edge := range g.Edges {
		if edge.Relation != "hosted_on" || edge.Confidence != "inferred" ||
			kinds[edge.From] != "storage_path" || kinds[edge.To] != "pool" {
			continue
		}
		if paths[edge.From] == nil {
			paths[edge.From] = make(map[string]bool)
		}
		paths[edge.From][edge.To] = true
	}
	return paths
}

// ShareFilePlacement accepts counts only when every referenced pool has a
// recorded candidate relationship and the proof matches current path coverage.
// An empty state identifies a node outside the ordinary share checks.
func ShareFilePlacement(node model.Node, candidates map[string]bool, source StorageObservation) (model.StorageFileVerification, int, string) {
	var empty model.StorageFileVerification
	if node.Kind != "storage_path" || node.Attributes["storage_resolution"] != "virtual_share" {
		return empty, 0, ""
	}
	encoded := node.Attributes[model.StorageFileVerificationAttribute]
	if encoded == "" {
		if len(candidates) == 0 {
			return empty, 0, "no_pool_candidate"
		}
		return empty, 0, "not_captured"
	}
	value, ok := model.DecodeStorageFileVerification(encoded)
	if !ok || len(candidates) == 0 || !strings.HasPrefix(node.Name, "/mnt/user/") || path.Clean(node.Name) != node.Name {
		return empty, 0, "malformed"
	}
	if state := source.Recorded(value.ObservedAt); state != "current" {
		return empty, 0, state
	}
	var poolFiles int
	for _, sample := range value.Pools {
		if !candidates[sample.PoolID] {
			return empty, 0, "malformed"
		}
		poolFiles += sample.Files
	}
	if value.Complete {
		return value, poolFiles, "complete"
	}
	return value, poolFiles, "incomplete"
}
