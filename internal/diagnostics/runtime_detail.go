package diagnostics

import (
	"slices"
	"time"
)

const MaxCaptureTargets = 24

var nativeEvents = [...]string{"mover", "storage", "hardware", "docker", "libvirt", "network", "configuration", "array-log", "storage-log"}

const MaxNativeEvents = len(nativeEvents)

// NativeRuntimeDetail is private handoff metadata. Absolute times are
// projected into age bands before the result reaches the WebGUI.
type NativeRuntimeDetail struct {
	ActivityFile, WatcherState, MoverState, MoverPhase      string
	CaptureLock, WatcherLock, GenerationFile, RateLimitFile string
	HeartbeatAt, LastChangeAt                               string
	LastAttemptAt                                           time.Time
	Events                                                  []string
	StoragePending, Refreshing, RateLimited                 bool
}

type RuntimeDetail struct {
	Watcher WatcherDetail `json:"watcher"`
	Files   RuntimeFiles  `json:"files"`
}

type WatcherDetail struct {
	State          string   `json:"state"`
	RecordState    string   `json:"record_state"`
	HeartbeatAge   string   `json:"heartbeat_age"`
	LastChangeAge  string   `json:"last_change_age"`
	MoverState     string   `json:"mover_state"`
	MoverPhase     string   `json:"mover_phase"`
	StoragePending bool     `json:"storage_pending"`
	Refreshing     bool     `json:"refreshing"`
	EventKinds     []string `json:"event_kinds"`
}

type RuntimeFiles struct {
	CaptureLock            string `json:"capture_lock_file"`
	WatcherLock            string `json:"watcher_lock_file"`
	Generation             string `json:"source_generation_file"`
	RateLimit              string `json:"rate_limit_file"`
	LastAcceptedCaptureAge string `json:"last_accepted_capture_age"`
	RateLimited            bool   `json:"rate_limited"`
}

// CaptureScope stores only how a capture was requested. It excludes every
// individual work item and remains independent of the actual source result.
type CaptureScope struct {
	Trigger        string   `json:"trigger"`
	Docker         string   `json:"docker"`
	Libvirt        string   `json:"libvirt"`
	Storage        string   `json:"storage"`
	DockerTargets  int      `json:"docker_targets"`
	LibvirtTargets int      `json:"libvirt_targets"`
	EventKinds     []string `json:"event_kinds"`
}

func NativeEventKnown(value string) bool {
	return slices.Contains(nativeEvents[:], value)
}

func eventKinds(values []string) []string {
	out := make([]string, 0, len(nativeEvents))
	for _, known := range nativeEvents {
		if slices.Contains(values, known) {
			out = append(out, known)
		}
	}
	slices.Sort(out)
	return out
}

func runtimeFileStatus(value string) string {
	return category(value, "unknown", "available", "absent", "rejected", "invalid")
}

func sourceMode(value string) string {
	return category(value, "", "observed", "targeted", "fallback_full", "reused", "deferred")
}

func projectCaptureScope(value *CaptureScope) *CaptureScope {
	if value == nil {
		return nil
	}
	scope := CaptureScope{
		Trigger:    category(value.Trigger, "unknown", "webgui", "watcher"),
		Docker:     category(value.Docker, "unknown", "full", "targeted", "reuse_if_current"),
		Libvirt:    category(value.Libvirt, "unknown", "full", "targeted", "reuse_if_current"),
		Storage:    category(value.Storage, "unknown", "full", "reuse_if_current", "deferred"),
		EventKinds: []string{},
	}
	if scope.Trigger == "watcher" {
		scope.EventKinds = eventKinds(value.EventKinds)
	}
	if scope.Docker == "targeted" {
		scope.DockerTargets = min(max(value.DockerTargets, 0), MaxCaptureTargets)
	}
	if scope.Libvirt == "targeted" {
		scope.LibvirtTargets = min(max(value.LibvirtTargets, 0), MaxCaptureTargets)
	}
	return &scope
}

func describeRuntime(native *Native, now time.Time) *RuntimeDetail {
	if native == nil || native.RuntimeDetail == nil {
		return nil
	}
	raw := native.RuntimeDetail
	state := runtimeFileStatus(raw.ActivityFile)
	watcher := WatcherDetail{
		RecordState: state, State: "unavailable", HeartbeatAge: "unknown",
		LastChangeAge: "unknown", EventKinds: []string{},
		MoverState: category(raw.MoverState, "unknown", "idle", "active"),
		MoverPhase: category(raw.MoverPhase, "unknown", "idle", "running", "tracking"),
	}
	if state == "available" {
		watcher.State = category(raw.WatcherState, "unknown", "active", "stale", "unavailable")
		watcher.HeartbeatAge = timestampAge(raw.HeartbeatAt, now)
		watcher.LastChangeAge = timestampAge(raw.LastChangeAt, now)
		watcher.EventKinds = eventKinds(raw.Events)
		watcher.StoragePending = raw.StoragePending
		watcher.Refreshing = raw.Refreshing && watcher.State == "active"
	}
	files := RuntimeFiles{
		CaptureLock: runtimeFileStatus(raw.CaptureLock),
		WatcherLock: runtimeFileStatus(raw.WatcherLock),
		Generation:  runtimeFileStatus(raw.GenerationFile),
		RateLimit:   runtimeFileStatus(raw.RateLimitFile), LastAcceptedCaptureAge: "unknown",
	}
	if files.RateLimit == "available" {
		files.LastAcceptedCaptureAge = ageBand(raw.LastAttemptAt, now)
		files.RateLimited = raw.RateLimited && files.LastAcceptedCaptureAge == "under_1m"
	}
	return &RuntimeDetail{Watcher: watcher, Files: files}
}
