package server

import (
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/recovery"
	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
)

//go:embed static/*
var assets embed.FS

type Server struct {
	Graph             model.Graph
	NativeDiagnostics *diagnostics.Native
	StorageChanging   bool
}

const (
	snapshotHeader       = "X-ImpactGuard-Snapshot-ID"
	requestHeader        = "X-Request-ID"
	maxQueryBytes        = 2048
	maxPlannerQueryBytes = 4096
	maxPlannerStepsBytes = 3900
	defaultLimit         = 50
	maxLimit             = 200
	maxOffset            = 1<<31 - 1
	// The native worker wraps the body in a status line and a 64-character snapshot ID line.
	maxPlannerResponseBytes = 16<<20 - len("200\n") - 64 - len("\n")
)

type snapshot struct {
	graph    model.Graph
	encoded  []byte
	id       string
	captured time.Time
}

func prepareSnapshot(g model.Graph) *snapshot {
	g, encoded, err := history.Canonical(g)
	if err != nil {
		return nil
	}
	captured, _ := time.Parse(time.RFC3339, g.CollectedAt) // Validated above.
	return &snapshot{
		graph: g, encoded: append(encoded, '\n'), id: history.ID(encoded),
		captured: captured,
	}
}

// assessment retains the pinned graph bytes while withholding current storage
// coverage when the native worker cannot confirm the mount generation.
func (s *snapshot) assessment(storageChanging bool) *snapshot {
	if s == nil || !storageChanging {
		return s
	}
	view := *s
	view.graph.Coverage = slices.Clone(s.graph.Coverage)
	for i := range view.graph.Coverage {
		source := &view.graph.Coverage[i]
		if (source.Source == "unraid-storage" || source.Source == "storage-path-resolution") &&
			(source.Status == "complete" || source.Status == "partial") {
			source.Stale = true
		}
	}
	return &view
}

type snapshotMetadata struct {
	SnapshotID       string `json:"snapshot_id"`
	CollectedAt      string `json:"collected_at"`
	AgeSeconds       *int64 `json:"age_seconds"`
	Freshness        string `json:"freshness"`
	CaptureFreshness string `json:"capture_freshness"`
}

func (s *snapshot) metadata(now time.Time) snapshotMetadata {
	freshness, capture := analysis.SnapshotFreshness(s.graph, now)
	meta := snapshotMetadata{SnapshotID: s.id, CollectedAt: s.graph.CollectedAt, Freshness: freshness, CaptureFreshness: capture}
	if capture != "unknown" && !s.captured.IsZero() && !now.Before(s.captured) {
		seconds := int64(now.Sub(s.captured) / time.Second)
		meta.AgeSeconds = &seconds
	}
	return meta
}

type apiRoute struct {
	params map[string]int
	serve  func(http.ResponseWriter, url.Values, string)
}

type apiError struct {
	Error     string `json:"error"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

var requestSequence atomic.Uint64

func newRequestID() string {
	var random [16]byte
	if _, err := rand.Read(random[:]); err == nil {
		return fmt.Sprintf("%x", random)
	}
	return fmt.Sprintf("%016x%016x", uint64(time.Now().UnixNano()), requestSequence.Add(1))
}

func writeAPIError(w http.ResponseWriter, status int, id, code, message string) {
	writeJSON(w, status, apiError{Error: message, Code: code, Message: message, RequestID: id})
}

func parseQuery(raw string, limits map[string]int, maxBytes int) (url.Values, bool) {
	if len(raw) > maxBytes {
		return nil, false
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, false
	}
	for key, items := range values {
		limit, known := limits[key]
		if !known || len(items) != 1 {
			return nil, false
		}
		value := items[0]
		if len(value) > limit || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return nil, false
		}
	}
	return values, true
}

func (s *snapshot) status(w http.ResponseWriter, storageChanging bool) {
	now := time.Now()
	writeJSON(w, http.StatusOK, struct {
		snapshotMetadata
		Origin          string           `json:"origin"`
		SchemaVersion   string           `json:"schema_version"`
		Coverage        []model.Coverage `json:"coverage"`
		NodeCount       int              `json:"node_count"`
		EdgeCount       int              `json:"edge_count"`
		Warnings        []string         `json:"warnings,omitempty"`
		StorageChanging bool             `json:"storage_changing,omitempty"`
	}{
		snapshotMetadata: s.metadata(now), Origin: s.graph.Origin, SchemaVersion: s.graph.SchemaVersion,
		Coverage: analysis.EffectiveCoverage(s.graph, now), NodeCount: len(s.graph.Nodes), EdgeCount: len(s.graph.Edges), Warnings: s.graph.Warnings,
		StorageChanging: storageChanging,
	})
}

func pageNumber(query url.Values, key string, fallback, minValue, maxValue int) (int, bool) {
	if !query.Has(key) {
		return fallback, true
	}
	n, err := strconv.ParseUint(query.Get(key), 10, 31)
	value := int(n)
	return value, err == nil && value >= minValue && value <= maxValue
}

func (s *snapshot) components(w http.ResponseWriter, query url.Values, id string) {
	offset, validOffset := pageNumber(query, "offset", 0, 0, maxOffset)
	limit, validLimit := pageNumber(query, "limit", defaultLimit, 1, maxLimit)
	if !validOffset || !validLimit {
		writeAPIError(w, http.StatusBadRequest, id, "invalid_pagination", "Offset or page size is outside the allowed range.")
		return
	}
	kind := query.Get("kind")
	items := make([]model.Node, 0, limit)
	total := 0
	for _, node := range s.graph.Nodes {
		if kind != "" && kind != node.Kind {
			continue
		}
		if total >= offset && len(items) < limit {
			items = append(items, node)
		}
		total++
	}
	writeJSON(w, http.StatusOK, struct {
		SnapshotID string       `json:"snapshot_id"`
		Items      []model.Node `json:"items"`
		Offset     int          `json:"offset"`
		Limit      int          `json:"limit"`
		Total      int          `json:"total"`
	}{s.id, items, offset, limit, total})
}

func (s *snapshot) impact(w http.ResponseWriter, query url.Values, id string) {
	node := query.Get("node")
	if strings.TrimSpace(node) == "" {
		writeAPIError(w, http.StatusBadRequest, id, "missing_node", "Choose a component to analyze.")
		return
	}
	scenario := query.Get("scenario")
	if scenario == "" {
		scenario = "failure"
	}
	now := time.Now()
	result, err := analysis.AnalyzeAt(s.graph, node, scenario, now)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, id, "invalid_selection", "Choose a component and supported scenario for this snapshot.")
		return
	}
	result.Coverage = analysis.EffectiveCoverage(s.graph, now)
	writeJSON(w, http.StatusOK, struct {
		analysis.Report
		snapshotMetadata
		Recovery recovery.Plan `json:"recovery"`
	}{result, s.metadata(now), recovery.Build(s.graph, result, recovery.Catalog{}, now)})
}

func (s *snapshot) planner(w http.ResponseWriter, query url.Values, id string, storageChanging bool) {
	capture := query.Get("snapshot")
	if !history.ValidID(capture) {
		writeAPIError(w, http.StatusBadRequest, id, "invalid_query", "Choose a valid snapshot for the simulation.")
		return
	}
	if capture != s.id {
		writeAPIError(w, http.StatusConflict, id, "snapshot_changed", "The inventory snapshot changed. Load the latest snapshot to continue planning.")
		return
	}
	now := time.Now()
	metadata := s.metadata(now)
	var result analysis.Simulation
	var timeline []analysis.PlannerStepSummary
	var selectedStep *int
	var err error
	if query.Has("steps") || query.Has("step") {
		steps, index, valid := parsePlannerSteps(query)
		if !valid {
			writeAPIError(w, http.StatusBadRequest, id, "invalid_query", "Choose a valid timeline and step for this simulation.")
			return
		}
		result, timeline, err = analysis.SimulateTimeline(s.graph, steps, index, now, !storageChanging)
		selectedStep = &index
	} else {
		result, err = analysis.SimulateAt(s.graph, query.Get("node"), query.Get("action"), now, !storageChanging)
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, id, "invalid_selection", "Choose a component and supported action for this snapshot.")
		return
	}
	result.Report.Coverage = analysis.EffectiveCoverage(s.graph, now)
	response := struct {
		analysis.Simulation
		snapshotMetadata
		StorageChanging bool                          `json:"storage_changing,omitempty"`
		Step            *int                          `json:"step,omitempty"`
		Timeline        []analysis.PlannerStepSummary `json:"timeline,omitempty"`
	}{result, metadata, storageChanging, selectedStep, timeline}
	payload, err := json.Marshal(response)
	if err != nil || len(payload) > maxPlannerResponseBytes {
		writeAPIError(w, http.StatusServiceUnavailable, id, "preview_unavailable", "The simulation result could not be displayed.")
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func parsePlannerSteps(query url.Values) ([]analysis.PlannerStep, int, bool) {
	if query.Has("node") || query.Has("action") {
		return nil, 0, false
	}
	indexText := query.Get("step")
	index, err := strconv.Atoi(indexText)
	if err != nil || index < 0 || strconv.Itoa(index) != indexText {
		return nil, 0, false
	}
	raw := query.Get("steps")
	if err := strictjson.Check([]byte(raw), ""); err != nil {
		return nil, 0, false
	}
	decode := json.NewDecoder(strings.NewReader(raw))
	decode.DisallowUnknownFields()
	var steps []analysis.PlannerStep
	if err := decode.Decode(&steps); err != nil || len(steps) == 0 || len(steps) > analysis.MaxPlannerSteps || index >= len(steps) {
		return nil, 0, false
	}
	for _, step := range steps {
		if !model.ValidComponentID(step.Node) ||
			step.Action == "" || len(step.Action) > 64 || strings.IndexFunc(step.Action, unicode.IsControl) >= 0 {
			return nil, 0, false
		}
	}
	return steps, index, true
}

func (s Server) Handler() http.Handler {
	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.FS(staticFS)))
	snap := prepareSnapshot(s.Graph)
	assessment := snap.assessment(s.StorageChanging)
	routes := map[string]apiRoute{
		"/api/v1/health": {serve: func(w http.ResponseWriter, _ url.Values, _ string) {
			writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "mode": "demo-or-local", "read_only": true, "origin": snap.graph.Origin})
		}},
		"/api/v1/graph": {serve: func(w http.ResponseWriter, _ url.Values, _ string) {
			_, _ = w.Write(snap.encoded)
		}},
		"/api/v1/status": {serve: func(w http.ResponseWriter, _ url.Values, _ string) {
			assessment.status(w, s.StorageChanging)
		}},
		"/api/v1/components": {params: map[string]int{"kind": 64, "offset": 10, "limit": 3}, serve: snap.components},
		"/api/v1/impact":     {params: map[string]int{"node": model.MaxComponentIDBytes, "scenario": 64}, serve: assessment.impact},
		"/api/v1/planner": {params: map[string]int{"node": model.MaxComponentIDBytes, "action": 64, "snapshot": 64, "steps": maxPlannerStepsBytes, "step": 1},
			serve: func(w http.ResponseWriter, query url.Values, id string) {
				assessment.planner(w, query, id, s.StorageChanging)
			}},
		"/api/v1/diagnostics": {params: map[string]int{"workspace": 1}, serve: func(w http.ResponseWriter, query url.Values, id string) {
			workspace := query.Has("workspace")
			if workspace && query.Get("workspace") != "1" {
				writeAPIError(w, http.StatusBadRequest, id, "invalid_query", "The diagnostics workspace selector is invalid.")
				return
			}
			var g model.Graph
			size := -1
			if assessment != nil {
				g = assessment.graph
				size = len(snap.encoded) - 1
			}
			now := time.Now()
			support := diagnostics.Build(g, s.NativeDiagnostics, size, now)
			if !workspace {
				writeJSON(w, http.StatusOK, support)
				return
			}
			response := struct {
				Support     diagnostics.Bundle `json:"support"`
				Coverage    []model.Coverage   `json:"coverage,omitempty"`
				CollectedAt string             `json:"collected_at,omitempty"`
				AgeSeconds  *int64             `json:"age_seconds,omitempty"`
			}{Support: support}
			if assessment != nil && support.Snapshot.State == "available" {
				response.Coverage = model.ReportCoverage(analysis.EffectiveCoverage(g, now))
				response.CollectedAt = g.CollectedAt
				response.AgeSeconds = assessment.metadata(now).AgeSeconds
			}
			writeJSON(w, http.StatusOK, response)
		}},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		if r.URL.Path != "/api" && !strings.HasPrefix(r.URL.Path, "/api/") {
			mux.ServeHTTP(w, r)
			return
		}
		id := newRequestID()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set(requestHeader, id)
		w.Header().Set("X-ImpactGuard-API-Version", "v1")
		route, ok := routes[r.URL.Path]
		if !ok {
			writeAPIError(w, http.StatusNotFound, id, "route_not_found", "This API route is unavailable.")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeAPIError(w, http.StatusMethodNotAllowed, id, "method_not_allowed", "This API route accepts GET and HEAD requests.")
			return
		}
		queryLimit := maxQueryBytes
		if r.URL.Path == "/api/v1/planner" {
			queryLimit = maxPlannerQueryBytes
		}
		query, valid := parseQuery(r.URL.RawQuery, route.params, queryLimit)
		if !valid {
			writeAPIError(w, http.StatusBadRequest, id, "invalid_query", "Check the request parameters and their lengths.")
			return
		}
		if snap == nil && r.URL.Path != "/api/v1/diagnostics" {
			writeAPIError(w, http.StatusServiceUnavailable, id, "snapshot_unavailable", "No valid snapshot is available.")
			return
		}
		if r.URL.Path != "/api/v1/health" && r.URL.Path != "/api/v1/diagnostics" {
			w.Header().Set(snapshotHeader, snap.id)
		}
		route.serve(w, query, id)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// Listen strictly on loopback. This prototype is NOT an authenticated Unraid UI.
func Listen(addr string, g model.Graph) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("prototype refuses non-loopback binding; implement authenticated Unraid adapter before production")
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	h := Server{Graph: g}.Handler()
	log.Printf("ImpactGuard development UI on http://%s (loopback only; read-only)", listener.Addr())
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 1 << 16}
	return srv.Serve(listener)
}
