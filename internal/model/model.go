package model

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxComponentIDBytes = 256

// ValidComponentID keeps captured and imported identifiers addressable by the API.
func ValidComponentID(id string) bool {
	return len(id) <= MaxComponentIDBytes && utf8.ValidString(id) &&
		strings.TrimSpace(id) != "" && strings.IndexFunc(id, unicode.IsControl) < 0
}

// StableID encodes a source-defined tuple without exposing its members in the ID.
func StableID(kind string, parts ...string) string {
	encoded, _ := json.Marshal(parts)
	return fmt.Sprintf("%s:%x", kind, sha256.Sum256(encoded))
}

// Edge direction: From depends on To. For failure analysis, traverse in reverse.
// Observed means a dependency configuration was observed, NOT that an outage is certain.
// Inferred dependencies are hypotheses and must always be visually distinguished.
type Node struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	Criticality string            `json:"criticality,omitempty"`
	Attributes  map[string]string `json:"attributes,omitempty"`
}

type Evidence struct {
	Source     string `json:"source"`
	Detail     string `json:"detail"`
	ObservedAt string `json:"observed_at,omitempty"`
}

type Edge struct {
	From       string     `json:"from"`
	To         string     `json:"to"`
	Relation   string     `json:"relation"`
	Confidence string     `json:"confidence"` // observed | inferred
	Evidence   []Evidence `json:"evidence"`
}

type edgeKey struct{ from, to, relation, confidence string }

func (e Edge) key() edgeKey {
	return edgeKey{e.From, e.To, e.Relation, e.Confidence}
}

type Coverage struct {
	Source         string                `json:"source"`
	Status         string                `json:"status"` // complete | partial | unavailable | demo
	Detail         string                `json:"detail,omitempty"`
	Reason         string                `json:"reason,omitempty"`
	ObservedAt     string                `json:"observed_at,omitempty"`
	Stale          bool                  `json:"stale,omitempty"`
	TemplateIssues *DockerTemplateIssues `json:"template_issues,omitempty"`
}

// KnownCoverageReason identifies fixed diagnostic categories that are safe to
// carry outside the collector. An empty reason represents older captures.
func KnownCoverageReason(reason string) bool {
	switch reason {
	case "",
		"mountinfo_open_failed", "mountinfo_access_denied", "mountinfo_read_failed",
		"mountinfo_too_large", "mountinfo_empty", "mountinfo_line_too_long",
		"mountinfo_parse_failed", "mountinfo_partial", "storage_inventory_unavailable",
		"storage_path_limit", "storage_backing_unresolved",
		"vm_manager_disabled", "vm_service_unreachable", "vm_discovery_timeout",
		"vm_discovery_failed", "vm_inventory_too_large", "vm_no_domains",
		"vm_client_unavailable", "vm_access_denied":
		return true
	default:
		return false
	}
}

type Graph struct {
	SchemaVersion string     `json:"schema_version"`
	CollectedAt   string     `json:"collected_at"`
	Origin        string     `json:"origin"`
	Nodes         []Node     `json:"nodes"`
	Edges         []Edge     `json:"edges"`
	Coverage      []Coverage `json:"coverage,omitempty"`
	Warnings      []string   `json:"warnings,omitempty"`
}

const VirtualShareBackingWarning = "Virtual user-share views do not identify where a file is physically stored."

const (
	InventoryAliasesAttribute             = "inventory_aliases"
	DockerNetworkInventoryAttribute       = "docker_network_inventory"
	DockerNetworkObservedAtAttribute      = "docker_network_observed_at"
	DockerTemplateNetworkTargetAttribute  = "docker_template_network_target"
	DockerUnresolvedNetworkEvidenceSource = "Docker unresolved network reference"
	VMSavedDefinitionAttribute            = "vm_saved_definition"
)

const (
	StorageUnresolvedReasonAttribute   = "storage_unresolved_reason"
	StorageShareBackingReasonAttribute = "storage_share_backing_reason"
	StorageInvalidPath                 = "invalid_path"
	StorageOutsideManaged              = "outside_managed_storage"
	StorageExternalMount               = "external_mount"
	StorageVolumeUnverified            = "volume_unverified"
	StorageMountTableUnavailable       = "mount_table_unavailable"
	StorageMountNotFound               = "mount_not_found"
	StorageMountScopeUncertain         = "mount_scope_uncertain"
	StorageMountBackingMismatch        = "mount_backing_mismatch"
	StorageSymlink                     = "symlink"
	StoragePathMetadataUnavailable     = "path_metadata_unavailable"
	StorageAggregateShareView          = "aggregate_share_view"
	StorageArrayOnlyShareView          = "array_only_share_view"
	StoragePathMissing                 = "path_missing"
	StorageUnsupportedEntryType        = "unsupported_entry_type"
	StorageLocationMissing             = "location_missing"
	StorageLocationUnreadable          = "location_unreadable"
	StorageMultipleLocations           = "multiple_locations"
	StorageLocationCheckLimit          = "location_check_limit"
	StorageLocationInvalid             = "location_invalid"
	StorageLocationUnknown             = "location_unknown"
	StorageBackingPathMissing          = "backing_path_missing"
	StorageBackingPathTypeMismatch     = "backing_path_type_mismatch"
	StorageExclusiveAliasUnverified    = "exclusive_alias_unverified"
)

func (g Graph) Validate() error {
	if g.SchemaVersion != "1.0" {
		return fmt.Errorf("unsupported schema_version %q", g.SchemaVersion)
	}
	if _, err := time.Parse(time.RFC3339, g.CollectedAt); err != nil {
		return errors.New("collected_at must be an RFC3339 timestamp")
	}
	if strings.TrimSpace(g.Origin) == "" {
		return errors.New("origin is required")
	}
	for i, c := range g.Coverage {
		if strings.TrimSpace(c.Source) == "" {
			return fmt.Errorf("coverage[%d] requires a source", i)
		}
		switch c.Status {
		case "complete", "partial", "unavailable", "demo":
		default:
			return fmt.Errorf("coverage[%d] has an invalid status", i)
		}
		if !KnownCoverageReason(c.Reason) {
			return fmt.Errorf("coverage[%d] has an invalid reason", i)
		}
		if c.TemplateIssues != nil && (c.Source != "docker-templates" || c.Status != "partial" || !c.TemplateIssues.valid()) {
			return fmt.Errorf("coverage[%d] has invalid Docker template findings", i)
		}
		if c.ObservedAt != "" {
			if _, err := time.Parse(time.RFC3339, c.ObservedAt); err != nil {
				return fmt.Errorf("coverage[%d] observed_at must be an RFC3339 timestamp", i)
			}
		}
	}
	seen := make(map[string]bool, len(g.Nodes))
	for i, n := range g.Nodes {
		if !ValidComponentID(n.ID) {
			return fmt.Errorf("nodes[%d] id must be nonblank valid UTF-8 without control characters and at most %d bytes", i, MaxComponentIDBytes)
		}
		if strings.TrimSpace(n.Name) == "" || strings.TrimSpace(n.Kind) == "" {
			return fmt.Errorf("nodes[%d] requires kind and name", i)
		}
		switch n.Criticality {
		case "", "high", "normal", "low":
		default:
			return fmt.Errorf("nodes[%d] has invalid criticality", i)
		}
		if seen[n.ID] {
			return fmt.Errorf("duplicate node %q", n.ID)
		}
		seen[n.ID] = true
	}
	for _, e := range g.Edges {
		if !seen[e.From] || !seen[e.To] {
			return fmt.Errorf("edge %s -> %s references unknown node", e.From, e.To)
		}
		if e.From == e.To {
			return fmt.Errorf("self edge %s is not allowed", e.From)
		}
		if strings.TrimSpace(e.Relation) == "" {
			return fmt.Errorf("edge %s -> %s missing relation", e.From, e.To)
		}
		if e.Confidence != "observed" && e.Confidence != "inferred" {
			return fmt.Errorf("invalid confidence %q", e.Confidence)
		}
		if len(e.Evidence) == 0 {
			return fmt.Errorf("edge %s -> %s requires evidence", e.From, e.To)
		}
		for _, ev := range e.Evidence {
			if strings.TrimSpace(ev.Source) == "" || strings.TrimSpace(ev.Detail) == "" {
				return fmt.Errorf("edge %s -> %s has empty evidence", e.From, e.To)
			}
			if ev.ObservedAt != "" {
				if _, err := time.Parse(time.RFC3339, ev.ObservedAt); err != nil {
					return fmt.Errorf("edge %s -> %s evidence observed_at must be an RFC3339 timestamp", e.From, e.To)
				}
			}
		}
	}
	return nil
}

func (g *Graph) Normalize() {
	if g.Nodes == nil {
		g.Nodes = []Node{}
	}
	if captured, err := time.Parse(time.RFC3339, g.CollectedAt); err == nil {
		g.CollectedAt = captured.UTC().Format(time.RFC3339Nano)
	}
	sort.Slice(g.Nodes, func(i, j int) bool { return g.Nodes[i].ID < g.Nodes[j].ID })
	merged := make([]Edge, 0, len(g.Edges))
	indexes := make(map[edgeKey]int, len(g.Edges))
	for _, e := range g.Edges {
		key := e.key()
		if i, ok := indexes[key]; ok {
			merged[i].Evidence = append(merged[i].Evidence, e.Evidence...)
		} else {
			e.Evidence = append([]Evidence{}, e.Evidence...)
			indexes[key] = len(merged)
			merged = append(merged, e)
		}
	}
	for i := range merged {
		evidence := merged[i].Evidence
		deduped := evidence[:0]
		seen := make(map[Evidence]bool, len(evidence))
		for _, ev := range evidence {
			if observed, err := time.Parse(time.RFC3339, ev.ObservedAt); err == nil {
				ev.ObservedAt = observed.UTC().Format(time.RFC3339Nano)
			}
			if !seen[ev] {
				seen[ev] = true
				deduped = append(deduped, ev)
			}
		}
		sort.Slice(deduped, func(i, j int) bool {
			a, b := deduped[i], deduped[j]
			if a.Source != b.Source {
				return a.Source < b.Source
			}
			if a.Detail != b.Detail {
				return a.Detail < b.Detail
			}
			return a.ObservedAt < b.ObservedAt
		})
		merged[i].Evidence = deduped
	}
	g.Edges = merged
	sort.Slice(g.Edges, func(i, j int) bool {
		a, b := g.Edges[i], g.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		if a.Relation != b.Relation {
			return a.Relation < b.Relation
		}
		return a.Confidence < b.Confidence
	})
	for i := range g.Coverage {
		if observed, err := time.Parse(time.RFC3339, g.Coverage[i].ObservedAt); err == nil {
			g.Coverage[i].ObservedAt = observed.UTC().Format(time.RFC3339Nano)
		}
	}
	sort.Slice(g.Coverage, func(i, j int) bool {
		a, b := g.Coverage[i], g.Coverage[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Status != b.Status {
			return a.Status < b.Status
		}
		if a.ObservedAt != b.ObservedAt {
			return a.ObservedAt < b.ObservedAt
		}
		if a.Stale != b.Stale {
			return !a.Stale
		}
		if a.Reason != b.Reason {
			return a.Reason < b.Reason
		}
		return a.Detail < b.Detail
	})
}
