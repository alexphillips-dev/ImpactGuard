// Package diagnostics projects inventory and runtime observations into a
// support-safe contract. Strings in source data are never copied generically.
package diagnostics

import (
	"cmp"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const MaxCaptures = 24
const maxDiagnosticCount = 1_000_000

// Native is an internal handoff from the privileged, fixed-route worker.
// Even these values are projected into allowlists before reaching the API.
type Native struct {
	RuntimeState, SnapshotState, PluginVersion, UnraidVersion string
	CaptureJournalState, HistoryState                         string
	HistorySnapshots, HistoryUnavailable                      int
	Captures                                                  []Capture
	RuntimeDetail                                             *NativeRuntimeDetail
}

type Capture struct {
	At                      time.Time
	DurationMS              int64
	Outcome, HistoryOutcome string
	Sources                 []CaptureSource
	Scope                   *CaptureScope `json:",omitempty"`
}

type CaptureSource struct {
	Source, Outcome string
	DurationMS      int64
	Reason          string `json:",omitempty"`
	Mode            string `json:",omitempty"`
	Retained        bool   `json:",omitempty"`
}

type Bundle struct {
	SchemaVersion   string          `json:"schema_version"`
	Kind            string          `json:"kind"`
	Sanitized       bool            `json:"sanitized"`
	Environment     Environment     `json:"environment"`
	Snapshot        Snapshot        `json:"snapshot"`
	Coverage        []Coverage      `json:"coverage"`
	Inventory       Inventory       `json:"inventory"`
	InventoryDetail InventoryDetail `json:"inventory_detail"`
	Discovery       Discovery       `json:"discovery"`
	History         History         `json:"history"`
	RuntimeDetail   *RuntimeDetail  `json:"runtime_detail,omitempty"`
}

type Environment struct {
	Mode          string `json:"mode"`
	PluginVersion string `json:"plugin_version"`
	UnraidVersion string `json:"unraid_version"`
	GoVersion     string `json:"go_version"`
	OS            string `json:"os"`
	Architecture  string `json:"architecture"`
}

type Snapshot struct {
	State            string         `json:"state"`
	Freshness        string         `json:"freshness"`
	CaptureFreshness string         `json:"capture_freshness"`
	CoverageState    string         `json:"coverage_state"`
	Age              string         `json:"age"`
	Size             string         `json:"size"`
	WarningCount     int            `json:"warning_count"`
	WarningTypes     map[string]int `json:"warning_types"`
}

type Coverage struct {
	Source         string         `json:"source"`
	Status         string         `json:"status"`
	Reason         string         `json:"reason,omitempty"`
	Stale          bool           `json:"stale"`
	Age            string         `json:"age"`
	Count          int            `json:"count"`
	ReasonCounts   map[string]int `json:"reason_counts"`
	SourceFindings map[string]int `json:"source_findings,omitempty"`
}

type Inventory struct {
	NodeCount              int            `json:"node_count"`
	EdgeCount              int            `json:"edge_count"`
	ResourceKinds          map[string]int `json:"resource_kinds"`
	Relations              map[string]int `json:"relations"`
	Confidence             map[string]int `json:"confidence"`
	EvidenceSources        map[string]int `json:"evidence_sources"`
	EvidenceAge            map[string]int `json:"evidence_age"`
	DockerState            map[string]int `json:"docker_state"`
	DockerTemplateStatus   map[string]int `json:"docker_template_status,omitempty"`
	MountType              map[string]int `json:"mount_type"`
	VMState                map[string]int `json:"vm_state"`
	StorageResolution      map[string]int `json:"storage_resolution"`
	StoragePossibleBacking int            `json:"storage_possible_backing,omitempty"`
	StorageMultipleBacking int            `json:"storage_multiple_backing,omitempty"`
	StorageMountKind       map[string]int `json:"storage_mount_kind,omitempty"`
	StorageUnresolved      map[string]int `json:"storage_unresolved_reasons,omitempty"`
	Filesystems            map[string]int `json:"filesystems"`
	NetworkAttachments     map[string]int `json:"network_attachments"`
	Quality                Quality        `json:"quality"`
}

type Quality struct {
	IsolatedNodes            int `json:"isolated_nodes"`
	DuplicateNameGroups      int `json:"duplicate_name_groups"`
	EdgesWithMixedConfidence int `json:"edges_with_mixed_confidence"`
	UnknownRelations         int `json:"unknown_relations"`
	MissingEvidenceTimes     int `json:"missing_evidence_times"`
}

type Discovery struct {
	RuntimeState string    `json:"runtime_state"`
	JournalState string    `json:"journal_state"`
	Attempts     []Attempt `json:"attempts"`
}

type Attempt struct {
	Age            string        `json:"age"`
	Duration       string        `json:"duration"`
	Outcome        string        `json:"outcome"`
	HistoryOutcome string        `json:"history_outcome"`
	Sources        []SourceStep  `json:"sources"`
	Scope          *CaptureScope `json:"scope,omitempty"`
}

type SourceStep struct {
	Source   string `json:"source"`
	Duration string `json:"duration"`
	Outcome  string `json:"outcome"`
	Reason   string `json:"reason,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Retained bool   `json:"retained,omitempty"`
}

type History struct {
	State       string `json:"state"`
	Snapshots   int    `json:"snapshots"`
	Unavailable int    `json:"unavailable"`
}

var (
	pluginVersion = regexp.MustCompile(`^[0-9]{4}\.[0-9]{2}\.[0-9]{2}\.[0-9]{2}$`)
	unraidVersion = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,2}(?:-(?:rc|beta)\.[0-9]{1,2})?$`)
	goVersion     = regexp.MustCompile(`^go[0-9]{1,2}\.[0-9]{1,2}(?:\.[0-9]{1,3})?$`)
)

func verifiedVersion(pattern *regexp.Regexp, value string) string {
	if len(value) > 24 || !pattern.MatchString(value) {
		return "unknown"
	}
	return value
}

func category(value, fallback string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return fallback
}

func group(value string, allowed ...string) string {
	if value == "" {
		return "unknown"
	}
	return category(value, "other", allowed...)
}

// Build creates a new diagnostic projection without serialized pointers,
// identifiers, arbitrary strings, or wall-clock timestamps from its inputs.
func Build(g model.Graph, native *Native, snapshotSize int, now time.Time) Bundle {
	env := Environment{
		Mode: "standalone", PluginVersion: "unknown", UnraidVersion: "unknown",
		GoVersion:    verifiedVersion(goVersion, runtime.Version()),
		OS:           category(runtime.GOOS, "other", "linux", "windows", "darwin", "freebsd"),
		Architecture: category(runtime.GOARCH, "other", "amd64", "arm64", "386", "arm"),
	}
	snapshotState := "available"
	switch g.Origin {
	case "synthetic-demo":
		env.Mode = "demo"
	case "unavailable":
		snapshotState = "absent"
	case "":
		snapshotState = "invalid"
	}
	discovery := Discovery{RuntimeState: "unknown", JournalState: "unknown", Attempts: []Attempt{}}
	history := History{State: "unknown"}
	if native != nil {
		env.Mode = "unraid"
		env.PluginVersion = verifiedVersion(pluginVersion, native.PluginVersion)
		env.UnraidVersion = verifiedVersion(unraidVersion, native.UnraidVersion)
		snapshotState = category(native.SnapshotState, "unknown", "available", "absent", "rejected", "invalid")
		discovery.RuntimeState = category(native.RuntimeState, "unknown", "ready", "absent", "rejected")
		discovery.JournalState = category(native.CaptureJournalState, "unknown", "available", "absent", "rejected", "invalid")
		if discovery.JournalState == "available" {
			discovery.Attempts = recentAttempts(native.Captures, now)
		}
		history.State = category(native.HistoryState, "unknown", "available", "absent", "busy", "rejected", "unavailable")
		if history.State == "available" {
			history.Snapshots = min(max(native.HistorySnapshots, 0), 256)
			history.Unavailable = min(max(native.HistoryUnavailable, 0), 256)
		}
	}
	snapshot := Snapshot{State: snapshotState, Age: "unknown", Size: "unknown", Freshness: "unknown", CaptureFreshness: "unknown", CoverageState: "unknown", WarningTypes: map[string]int{}}
	summary := emptyInventory()
	detail := emptyInventoryDetail()
	if snapshotState == "available" {
		snapshot = describeSnapshot(g, env.Mode, snapshotSize, now)
		summary = describeInventory(g, now)
		detail = describeInventoryDetail(g, now)
	} else if snapshotState != "absent" {
		// A rejected or malformed native snapshot has no trustworthy coverage.
		g.Coverage = nil
	}
	return Bundle{
		SchemaVersion: "2.0", Kind: "impactguard-diagnostics", Sanitized: true, Environment: env,
		Snapshot: snapshot, Coverage: describeCoverage(g.Coverage, now), Inventory: summary, InventoryDetail: detail,
		Discovery: discovery, History: history, RuntimeDetail: describeRuntime(native, now),
	}
}

func describeSnapshot(g model.Graph, mode string, size int, now time.Time) Snapshot {
	snapshot := Snapshot{
		State: "available", Freshness: "unknown", CaptureFreshness: "unknown", Age: timestampAge(g.CollectedAt, now),
		Size: sizeBand(size), WarningCount: min(len(g.Warnings), maxDiagnosticCount), WarningTypes: warningTypes(g.Warnings),
		CoverageState: snapshotCoverageState(g.Coverage, mode),
	}
	if mode == "demo" {
		snapshot.Freshness = "demo"
		snapshot.CaptureFreshness = "demo"
		return snapshot
	}
	available := len(g.Nodes) != 0
	stale := false
	for _, coverage := range g.Coverage {
		available = available || coverage.Status == "complete" || coverage.Status == "partial"
		stale = stale || coverage.Stale
	}
	if !available || snapshot.Age == "future" || snapshot.Age == "unknown" {
		return snapshot
	}
	snapshot.CaptureFreshness = "stale"
	if snapshot.Age == "under_1m" || snapshot.Age == "1m_to_15m" {
		snapshot.CaptureFreshness = "fresh"
	}
	for _, coverage := range g.Coverage {
		if timestampAge(coverage.ObservedAt, now) == "future" {
			return snapshot
		}
	}
	snapshot.Freshness = snapshot.CaptureFreshness
	if stale {
		snapshot.Freshness = "stale"
	}
	return snapshot
}

func snapshotCoverageState(rows []model.Coverage, mode string) string {
	if len(rows) == 0 {
		return "unknown"
	}
	for _, row := range rows {
		if row.Stale || (row.Status != "complete" && (row.Status != "demo" || mode != "demo")) {
			return "partial"
		}
	}
	return "complete"
}

func coverageReason(value string) string {
	if !model.KnownCoverageReason(value) {
		return ""
	}
	return value
}

func sourceGroup(value string) string {
	return group(value, "docker", "docker-dependencies", "docker-engine", "docker-templates", "operator-dependencies",
		"libvirt", "libvirt-dependencies", "unraid", "unraid-storage", "unraid-shares", "storage-path-resolution", "unraid-api")
}

func describeCoverage(records []model.Coverage, now time.Time) []Coverage {
	type groupKey struct {
		source, status, age string
		stale               bool
	}
	groups := map[groupKey]Coverage{}
	for _, record := range records {
		key := groupKey{
			sourceGroup(record.Source),
			category(record.Status, "unknown", "complete", "partial", "unavailable", "demo"),
			timestampAge(record.ObservedAt, now),
			record.Stale,
		}
		row, exists := groups[key]
		reason := coverageReason(record.Reason)
		if !exists {
			row = Coverage{Source: key.source, Status: key.status, Age: key.age, Stale: key.stale, Reason: reason,
				ReasonCounts: map[string]int{}, SourceFindings: map[string]int{}}
		} else if reason != "" && row.Reason == "" {
			row.Reason = reason
		} else if reason != "" && row.Reason != reason {
			row.Reason = "multiple"
		}
		if reason != "" {
			row.ReasonCounts[reason]++
		} else {
			row.ReasonCounts["not_reported"]++
		}
		if finding := sourceFinding(record.Source, record.Detail); finding != "" {
			row.SourceFindings[finding]++
		}
		row.Count++
		groups[key] = row
	}
	items := make([]Coverage, 0, len(groups))
	for _, row := range groups {
		items = append(items, row)
	}
	slices.SortFunc(items, func(a, b Coverage) int {
		if n := cmp.Compare(a.Source, b.Source); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Status, b.Status); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Age, b.Age); n != 0 {
			return n
		}
		if a.Stale == b.Stale {
			return 0
		}
		if a.Stale {
			return 1
		}
		return -1
	})
	return items
}

func recentAttempts(captures []Capture, now time.Time) []Attempt {
	count := min(len(captures), MaxCaptures)
	attempts := make([]Attempt, 0, count)
	for i := len(captures) - 1; i >= len(captures)-count; i-- {
		capture := captures[i]
		outcome := category(capture.Outcome, "unknown", "succeeded", "partial", "unavailable", "failed", "timed_out", "in_progress")
		duration := durationBand(capture.DurationMS)
		if outcome == "in_progress" || outcome == "unknown" {
			duration = "unknown"
		}
		attempt := Attempt{
			Age: ageBand(capture.At, now), Outcome: outcome, Duration: duration,
			HistoryOutcome: category(capture.HistoryOutcome, "unknown", "saved", "failed", "skipped"),
			Sources:        []SourceStep{},
			Scope:          projectCaptureScope(capture.Scope),
		}
		seen := map[string]bool{}
		for _, step := range capture.Sources[:min(8, len(capture.Sources))] {
			name := category(step.Source, "", "docker", "libvirt", "unraid-storage", "docker-engine", "docker-templates", "operator-dependencies", "unraid-api")
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			mode := sourceMode(step.Mode)
			duration := durationBand(step.DurationMS)
			if mode == "reused" || mode == "deferred" || (mode == "" && step.Outcome == "unknown") {
				duration = "unknown"
			}
			attempt.Sources = append(attempt.Sources, SourceStep{
				Source: name, Duration: duration,
				Outcome: category(step.Outcome, "unknown", "complete", "partial", "unavailable", "failed", "timed_out"),
				Reason:  coverageReason(step.Reason), Mode: mode, Retained: step.Retained,
			})
		}
		attempts = append(attempts, attempt)
	}
	return attempts
}

func timestampAge(value string, now time.Time) string {
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return "unknown"
	}
	return ageBand(at, now)
}

func ageBand(at, now time.Time) string {
	age := now.Sub(at)
	switch {
	case at.IsZero():
		return "unknown"
	case age < 0:
		return "future"
	case age < time.Minute:
		return "under_1m"
	case age < 15*time.Minute:
		return "1m_to_15m"
	case age < time.Hour:
		return "15m_to_1h"
	case age < 24*time.Hour:
		return "1h_to_1d"
	case age < 7*24*time.Hour:
		return "1d_to_7d"
	default:
		return "over_7d"
	}
}

func durationBand(ms int64) string {
	switch {
	case ms < 0:
		return "unknown"
	case ms < 100:
		return "under_100ms"
	case ms < 1_000:
		return "100ms_to_1s"
	case ms < 5_000:
		return "1s_to_5s"
	case ms < 15_000:
		return "5s_to_15s"
	case ms < 30_000:
		return "15s_to_30s"
	default:
		return "over_30s"
	}
}

func sizeBand(n int) string {
	switch {
	case n < 0:
		return "unknown"
	case n == 0:
		return "empty"
	case n < 64<<10:
		return "under_64kib"
	case n < 1<<20:
		return "64kib_to_1mib"
	case n < 5<<20:
		return "1mib_to_5mib"
	default:
		return "5mib_and_over"
	}
}

func emptyInventory() Inventory {
	return Inventory{
		ResourceKinds: map[string]int{}, Relations: map[string]int{}, Confidence: map[string]int{},
		EvidenceSources: map[string]int{}, EvidenceAge: map[string]int{}, DockerState: map[string]int{},
		DockerTemplateStatus: map[string]int{}, MountType: map[string]int{}, VMState: map[string]int{},
		StorageResolution: map[string]int{}, StorageMountKind: map[string]int{}, StorageUnresolved: map[string]int{},
		Filesystems: map[string]int{}, NetworkAttachments: map[string]int{},
	}
}

func describeInventory(g model.Graph, now time.Time) Inventory {
	summary := emptyInventory()
	summary.NodeCount, summary.EdgeCount = len(g.Nodes), len(g.Edges)
	type relationKey struct{ from, to, relation string }
	type networkPair struct{ from, to string }
	type backingCandidates struct {
		first    string
		multiple bool
	}
	groupNames := map[struct{ kind, name string }]int{}
	confidence := map[relationKey]uint8{}
	connected := map[string]bool{}
	networks := map[networkPair]bool{}
	networkCount := map[string]int{}
	possibleBacking := map[string]backingCandidates{}
	kinds := make(map[string]string, len(g.Nodes))
	for _, node := range g.Nodes {
		kinds[node.ID] = node.Kind
	}
	for _, edge := range g.Edges {
		relation := group(edge.Relation, "mounts", "disk_on", "hosted_on", "within_share", "attached_to", "configured_for",
			"shares_network_namespace", "requires", "routes_to", "protected_by", "reads_from", "pool_member")
		summary.Relations[relation]++
		if relation == "unknown" || relation == "other" {
			summary.Quality.UnknownRelations++
		}
		level := category(edge.Confidence, "unknown", "observed", "inferred")
		summary.Confidence[level]++
		key := relationKey{edge.From, edge.To, edge.Relation}
		switch level {
		case "observed":
			confidence[key] |= 1
		case "inferred":
			confidence[key] |= 2
			if relation == "hosted_on" && (kinds[edge.To] == "pool" || kinds[edge.To] == "disk") {
				candidates := possibleBacking[edge.From]
				if candidates.first == "" {
					candidates.first = edge.To
				} else if candidates.first != edge.To {
					candidates.multiple = true
				}
				possibleBacking[edge.From] = candidates
			}
		}
		connected[edge.From], connected[edge.To] = true, true
		if (relation == "attached_to" || relation == "configured_for") && kinds[edge.To] == "network" {
			link := networkPair{edge.From, edge.To}
			if !networks[link] {
				networks[link] = true
				networkCount[edge.From]++
			}
		}
		for _, ev := range edge.Evidence {
			summary.EvidenceSources[evidenceGroup(ev.Source)]++
			age := timestampAge(ev.ObservedAt, now)
			summary.EvidenceAge[age]++
			if age == "unknown" {
				summary.Quality.MissingEvidenceTimes++
			}
		}
	}
	for _, bits := range confidence {
		if bits == 3 {
			summary.Quality.EdgesWithMixedConfidence++
		}
	}
	for _, node := range g.Nodes {
		kind := group(node.Kind, "pool", "disk", "share", "storage_path", "container", "docker_template", "vm", "network", "service", "backup", "device")
		summary.ResourceKinds[kind]++
		groupNames[struct{ kind, name string }{node.Kind, node.Name}]++
		if !connected[node.ID] {
			summary.Quality.IsolatedNodes++
		}
		switch kind {
		case "container":
			summary.DockerState[group(node.Attributes["state"], "created", "running", "paused", "restarting", "removing", "exited", "dead")]++
			switch networkCount[node.ID] {
			case 0:
				summary.NetworkAttachments["none"]++
			case 1:
				summary.NetworkAttachments["one"]++
			default:
				summary.NetworkAttachments["multiple"]++
			}
		case "docker_template":
			summary.DockerTemplateStatus[group(node.Attributes["template_status"], "matches", "different", "installed", "saved_only", "unverified", "ambiguous")]++
		case "vm":
			state := strings.ReplaceAll(node.Attributes["state"], " ", "_")
			summary.VMState[group(state, "running", "paused", "shut_off", "blocked", "in_shutdown", "crashed", "pmsuspended", "idle")]++
		case "storage_path":
			summary.MountType[group(node.Attributes["mount_type"], "bind", "volume", "block", "file")]++
			resolution := group(node.Attributes["storage_resolution"], "verified", "missing", "virtual_share", "unresolved")
			summary.StorageResolution[resolution]++
			if candidates := possibleBacking[node.ID]; resolution == "virtual_share" && candidates.first != "" {
				summary.StoragePossibleBacking++
				if candidates.multiple {
					summary.StorageMultipleBacking++
				}
			}
			if mountKind := node.Attributes["storage_mount_kind"]; mountKind != "" {
				summary.StorageMountKind[group(mountKind, "smb", "nfs", "local")]++
			}
			if resolution == "unresolved" {
				reason := category(node.Attributes[model.StorageUnresolvedReasonAttribute], "unknown",
					model.StorageInvalidPath, model.StorageOutsideManaged, model.StorageExternalMount, model.StorageVolumeUnverified, model.StorageMountTableUnavailable,
					model.StorageMountNotFound, model.StorageMountScopeUncertain, model.StorageMountBackingMismatch, model.StorageSymlink,
					model.StoragePathMetadataUnavailable)
				summary.StorageUnresolved[reason]++
			}
		case "pool", "disk":
			summary.Filesystems[group(node.Attributes["filesystem"], "xfs", "btrfs", "zfs", "ext4", "reiserfs")]++
		}
	}
	for _, count := range groupNames {
		if count > 1 {
			summary.Quality.DuplicateNameGroups++
		}
	}
	return summary
}

func evidenceGroup(value string) string {
	switch value {
	case "docker inspect":
		return "docker"
	case "Unraid Docker configuration", "Docker engine mount":
		return "docker_engine"
	case "Unraid Docker template":
		return "docker_templates"
	case "Operator declaration", "Caddy route configuration":
		return "operator_dependencies"
	case "libvirt domain XML":
		return "libvirt"
	case "Unraid disks.ini and kernel mount table", "Unraid exclusive share and kernel mount table", "Native filesystem topology":
		return "storage_inventory"
	case "Unraid user share path", "Unraid share entry location and kernel mount table":
		return "storage_virtual_share"
	case "synthetic fixture", "synthetic-demo":
		return "synthetic"
	case "":
		return "unknown"
	default:
		return "other"
	}
}
