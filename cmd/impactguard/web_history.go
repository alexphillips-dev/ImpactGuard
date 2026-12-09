package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const webHistoryChangeLimit = 250

func historyIDs(route, rawQuery string) ([]string, bool) {
	if route == "history" {
		return nil, rawQuery == ""
	}
	query, err := url.ParseQuery(rawQuery)
	if err != nil || len(query) != 2 || len(query["base"]) != 1 || len(query["target"]) != 1 {
		return nil, false
	}
	base, target := query.Get("base"), query.Get("target")
	if !history.ValidID(base) || !history.ValidID(target) || base == target {
		return nil, false
	}
	return []string{base, target}, true
}

func writeHistoryResponse(output io.Writer, status int, value any) error {
	if _, err := fmt.Fprintf(output, "%d\n\n", status); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(value)
}

func writeHistoryError(output io.Writer, status int) error {
	message := "Snapshot history is temporarily unavailable."
	switch status {
	case http.StatusBadRequest:
		message = "Choose two different saved snapshots."
	case http.StatusNotFound:
		message = "A selected snapshot is no longer available. Reload saved snapshots."
	}
	return writeHistoryResponse(output, status, struct {
		Error string `json:"error"`
	}{message})
}

// The native parent opens bounded, private files. Only this unprivileged
// query worker decodes them or compares graph contents.
func runWebHistoryQuery(route, query string, input io.Reader, output io.Writer) error {
	ids, ok := historyIDs(route, query)
	if !ok {
		return writeHistoryError(output, http.StatusBadRequest)
	}
	reader := bufio.NewReader(input)
	var header [2]uint32
	if err := binary.Read(reader, binary.BigEndian, &header); err != nil || header[0] > history.MaxInputSnapshots || header[1] > 256 {
		return writeHistoryError(output, http.StatusServiceUnavailable)
	}
	if len(ids) != 0 && (header[0] != uint32(len(ids)) || header[1] != 0) {
		return writeHistoryError(output, http.StatusServiceUnavailable)
	}
	listing := history.Listing{Snapshots: []history.Entry{}, Unavailable: int(header[1])}
	var compared []model.Graph
	var total uint32
	seen := map[string]bool{}
	for i := 0; i < int(header[0]); i++ {
		var token [64]byte
		var size uint32
		if _, err := io.ReadFull(reader, token[:]); err != nil || binary.Read(reader, binary.BigEndian, &size) != nil ||
			size == 0 || size > graph.MaxBytes || size > history.MaxInputBytes-total {
			return writeHistoryError(output, http.StatusServiceUnavailable)
		}
		total += size
		id := string(token[:])
		if !history.ValidID(id) || seen[id] || (len(ids) != 0 && id != ids[i]) {
			return writeHistoryError(output, http.StatusServiceUnavailable)
		}
		seen[id] = true
		frame := &io.LimitedReader{R: reader, N: int64(size)}
		capture, err := history.DecodeRecord(id, frame)
		if frame.N != 0 {
			return writeHistoryError(output, http.StatusServiceUnavailable)
		}
		if err != nil {
			listing.Unavailable++
		} else if len(ids) == 0 {
			listing.Snapshots = append(listing.Snapshots, history.Describe(id, capture))
		} else {
			compared = append(compared, capture)
		}
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		return writeHistoryError(output, http.StatusServiceUnavailable)
	}
	if len(ids) == 0 {
		sort.Slice(listing.Snapshots, func(i, j int) bool {
			a, b := listing.Snapshots[i], listing.Snapshots[j]
			at, _ := time.Parse(time.RFC3339, a.CollectedAt)
			bt, _ := time.Parse(time.RFC3339, b.CollectedAt)
			if !at.Equal(bt) {
				return at.After(bt)
			}
			return a.ID < b.ID
		})
		return writeHistoryResponse(output, http.StatusOK, listing)
	}
	if len(compared) != 2 {
		return writeHistoryError(output, http.StatusServiceUnavailable)
	}
	result, err := history.Diff(compared[0], compared[1])
	if err != nil {
		return writeHistoryError(output, http.StatusServiceUnavailable)
	}
	return writeHistoryResponse(output, http.StatusOK, projectHistoryChanges(result, compared))
}

type historyResourceChange struct {
	ID     string                  `json:"id"`
	Change string                  `json:"change"`
	Before *historyResourceVersion `json:"before,omitempty"`
	After  *historyResourceVersion `json:"after,omitempty"`
}

type historyDependencyChange struct {
	From       string                    `json:"from"`
	To         string                    `json:"to"`
	Relation   string                    `json:"relation"`
	Confidence string                    `json:"confidence"`
	Change     string                    `json:"change"`
	Before     *historyDependencyVersion `json:"before,omitempty"`
	After      *historyDependencyVersion `json:"after,omitempty"`
}

type historyResourceName struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type historyResourceVersion struct {
	historyResourceName
	Settings map[string]string `json:"settings,omitempty"`
}

type historyObservation struct {
	Source      string `json:"source"`
	ObservedAt  string `json:"observed_at,omitempty"`
	MountAccess string `json:"mount_access,omitempty"`
}

type historyDependencyVersion struct {
	FromName     string               `json:"from_name,omitempty"`
	ToName       string               `json:"to_name,omitempty"`
	Observations []historyObservation `json:"observations,omitempty"`
}

type webHistoryReport struct {
	BaseSnapshotID                string                         `json:"base_snapshot_id"`
	SnapshotID                    string                         `json:"snapshot_id"`
	Resources                     []historyResourceChange        `json:"resources"`
	Dependencies                  []historyDependencyChange      `json:"dependencies"`
	ResourceNames                 map[string]historyResourceName `json:"resource_names"`
	SuppressedRemovedResources    int                            `json:"suppressed_removed_resources"`
	SuppressedRemovedDependencies int                            `json:"suppressed_removed_dependencies"`
	Warnings                      []string                       `json:"warnings"`
	ResourceChangeCount           int                            `json:"resource_change_count"`
	DependencyChangeCount         int                            `json:"dependency_change_count"`
	DetailsLimited                bool                           `json:"details_limited"`
}

func projectHistoryChanges(source history.Report, captures []model.Graph) webHistoryReport {
	result := webHistoryReport{
		BaseSnapshotID: source.BaseSnapshotID, SnapshotID: source.SnapshotID,
		Resources: []historyResourceChange{}, Dependencies: []historyDependencyChange{}, ResourceNames: map[string]historyResourceName{},
		SuppressedRemovedResources: source.SuppressedRemovedResources, SuppressedRemovedDependencies: source.SuppressedRemovedDependencies,
		Warnings: source.Warnings, ResourceChangeCount: len(source.Resources), DependencyChangeCount: len(source.Dependencies),
		DetailsLimited: len(source.Resources) > webHistoryChangeLimit || len(source.Dependencies) > webHistoryChangeLimit,
	}
	resources := source.Resources[:min(len(source.Resources), webHistoryChangeLimit)]
	dependencies := source.Dependencies[:min(len(source.Dependencies), webHistoryChangeLimit)]
	for _, change := range resources {
		result.Resources = append(result.Resources, historyResourceChange{
			ID: change.ID, Change: change.Change,
			Before: projectResourceVersion(change.Before, change.After),
			After:  projectResourceVersion(change.After, change.Before),
		})
		result.ResourceNames[change.ID] = historyResourceName{}
	}
	// Normalized comparison keys can differ from the IDs in an older
	// attachment. Include those original IDs when collecting display names.
	referenceIDs := map[string]bool{}
	for _, change := range dependencies {
		result.ResourceNames[change.From], result.ResourceNames[change.To] = historyResourceName{}, historyResourceName{}
		for _, edge := range []*model.Edge{change.Before, change.After} {
			if edge != nil {
				referenceIDs[edge.From], referenceIDs[edge.To] = true, true
			}
		}
	}
	labels := [2]map[string]string{{}, {}}
	for index, capture := range captures[:min(len(captures), len(labels))] {
		for _, node := range capture.Nodes {
			if _, needed := result.ResourceNames[node.ID]; needed {
				result.ResourceNames[node.ID] = historyResourceName{Name: limitHistoryLabel(node.Name, 512), Kind: limitHistoryLabel(node.Kind, 64)}
			}
			if referenceIDs[node.ID] {
				labels[index][node.ID] = limitHistoryLabel(node.Name, 512)
			}
		}
	}
	for _, change := range dependencies {
		result.Dependencies = append(result.Dependencies, historyDependencyChange{
			From: change.From, To: change.To, Relation: limitHistoryLabel(change.Relation, 96), Confidence: change.Confidence, Change: change.Change,
			Before: projectDependencyVersion(change.Before, labels[0]),
			After:  projectDependencyVersion(change.After, labels[1]),
		})
	}
	return result
}

var historySettingValue = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

var historySettings = map[string][]string{
	"container":       {"network_mode"},
	"docker_template": {"network_mode"},
	"vm":              {"autostart"},
	"disk":            {"filesystem"},
	"pool":            {"filesystem", "storage_redundancy"},
	"share":           {"storage_primary_kind", "storage_primary", "storage_secondary_kind", "storage_secondary", "storage_mover"},
}

func projectResourceVersion(node, other *model.Node) *historyResourceVersion {
	if node == nil {
		return nil
	}
	result := &historyResourceVersion{historyResourceName: historyResourceName{
		Name: limitHistoryLabel(node.Name, 512), Kind: limitHistoryLabel(node.Kind, 64),
	}}
	for _, key := range historySettings[node.Kind] {
		value := node.Attributes[key]
		if !historySettingValue.MatchString(value) {
			continue
		}
		// A changed node can also contain unseen settings from an incomplete
		// capture. Show a field delta only when both sides recorded a value.
		if other != nil && (node.Kind != other.Kind || value == other.Attributes[key] ||
			!historySettingValue.MatchString(other.Attributes[key])) {
			continue
		}
		if result.Settings == nil {
			result.Settings = make(map[string]string)
		}
		result.Settings[key] = value
	}
	return result
}

func projectDependencyVersion(edge *model.Edge, labels map[string]string) *historyDependencyVersion {
	if edge == nil {
		return nil
	}
	version := &historyDependencyVersion{FromName: labels[edge.From], ToName: labels[edge.To]}
	seen := map[historyObservation]bool{}
	for _, evidence := range edge.Evidence {
		switch evidence.Source {
		case "docker inspect", model.LibvirtDefinitionSource, model.DockerUnresolvedNetworkEvidenceSource,
			"Unraid Docker template", "Unraid Docker configuration", "Docker engine mount",
			"Unraid disks.ini and kernel mount table", "Unraid user share path",
			"Unraid exclusive share and kernel mount table", "Unraid share entry location and kernel mount table",
			model.NativePoolTopologyEvidenceSource, "Operator declaration", "Caddy route configuration":
		default:
			continue
		}
		observation := historyObservation{Source: evidence.Source}
		if observed, err := time.Parse(time.RFC3339, evidence.ObservedAt); err == nil {
			observation.ObservedAt = observed.UTC().Format(time.RFC3339Nano)
		}
		if edge.Relation == "mounts" && evidence.Source == "docker inspect" {
			observation.MountAccess = historyMountAccess(evidence.Detail)
		}
		if !seen[observation] {
			seen[observation] = true
			version.Observations = append(version.Observations, observation)
			if len(version.Observations) == 4 {
				break
			}
		}
	}
	return version
}

func historyMountAccess(detail string) string {
	kind, description, _ := strings.Cut(detail, " mount ")
	if kind != "bind" && kind != "volume" {
		return ""
	}
	// Docker inspect records both the path and mode in a descriptive string.
	// Project only the fixed mode without returning either embedded path.
	if !strings.HasPrefix(description, "/") || !strings.Contains(description, " from /") {
		return ""
	}
	if strings.HasSuffix(description, " (writable: false)") {
		return "read_only"
	}
	if strings.HasSuffix(description, " (writable: true)") {
		return "read_write"
	}
	return ""
}

func limitHistoryLabel(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	value = value[:limit]
	for !utf8.ValidString(value) && len(value) != 0 {
		value = value[:len(value)-1]
	}
	return strings.TrimSpace(value) + "…"
}
