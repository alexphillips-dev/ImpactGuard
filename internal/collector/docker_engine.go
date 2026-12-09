package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	dockerEngineSource       = "docker-engine"
	dockerEngineID           = "service:docker-engine"
	dockerEngineConfigFile   = "/boot/config/docker.cfg"
	dockerEngineMountPoint   = hostevents.DockerDataRootMountPoint
	dockerEngineConfigLimit  = 64 << 10
	dockerEngineBackingLimit = 8192
)

type dockerEngineSettings struct {
	path     string
	kind     string
	disabled bool
}

// CollectDockerEngine reads the Unraid settings and verifies active backing
// separately. The configured storage path is never opened by this collector.
func CollectDockerEngine(ctx context.Context, docker model.Graph) (model.Graph, error) {
	return collectDockerEngine(ctx, docker, readDockerEngineMetadata, readDockerEngineRoot)
}

func readDockerEngineMetadata(ctx context.Context, name string) ([]byte, error) {
	if name == unraidMountInfo {
		return readStorageState(ctx, name)
	}
	limit := int64(dockerEngineBackingLimit)
	if name == dockerEngineConfigFile {
		limit = dockerEngineConfigLimit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := openDockerEngineMetadata(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("unsafe Docker engine metadata file")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("Docker engine metadata unavailable within limits")
	}
	if name == dockerEngineConfigFile {
		after, err := file.Stat()
		if err != nil || int64(len(data)) != info.Size() || after.Size() != info.Size() || after.ModTime() != info.ModTime() {
			return nil, errors.New("Docker engine settings changed during capture")
		}
	}
	return data, nil
}

func readDockerEngineRoot(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	env := []string{"LANG=C", "PATH=/usr/bin:/bin", "DOCKER_CONFIG=/run/impactguard/docker-cli", "HOME=/"}
	data, err := runBounded(ctx, dockerEngineBackingLimit, env, "/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "info", "--format", "{{json .DockerRootDir}}")
	if err != nil {
		return "", err
	}
	var root string
	if err := json.Unmarshal(data, &root); err != nil || !cleanHostPath(root) {
		return "", errors.New("invalid Docker engine root")
	}
	return root, nil
}

func collectDockerEngine(ctx context.Context, docker model.Graph, read storageRead, readRoot func(context.Context) (string, error)) (model.Graph, error) {
	captured := time.Now().UTC().Format(time.RFC3339Nano)
	g := model.Graph{SchemaVersion: "1.0", CollectedAt: captured, Origin: dockerEngineSource}
	raw, err := read(ctx, dockerEngineConfigFile)
	settings, settingsOK := parseDockerEngineSettings(raw)
	if err != nil {
		settings, settingsOK = dockerEngineSettings{}, false
	}
	var backingPath, backingDetail string
	runtimeCoverage := dockerEngineRuntimeCoverage(docker)
	if runtimeCoverage != "" {
		if root, err := readRoot(ctx); err == nil && root == dockerEngineMountPoint {
			backingPath, backingDetail = dockerEngineBacking(ctx, read, settings.path)
		}
	}
	if err := ctx.Err(); err != nil {
		return model.Graph{}, err
	}
	coverage := model.Coverage{Source: dockerEngineSource, Status: "complete", ObservedAt: captured}
	switch {
	case backingPath != "" && settingsOK:
		coverage.Detail = "Docker engine storage verified against the active local data-root mount."
	case backingPath != "":
		coverage.Status = "partial"
		coverage.Detail = "The active Docker backing was verified. Saved storage settings were unavailable or invalid."
	case !settingsOK:
		coverage.Status = "unavailable"
		coverage.Detail = "Docker engine storage settings were unavailable or invalid."
	case settings.disabled:
		coverage.Detail = "Docker is disabled in Unraid settings."
	default:
		coverage.Status = "partial"
		coverage.Detail = "Saved Docker engine storage was read. The active backing could not be verified."
	}
	g.Coverage = []model.Coverage{coverage}
	if backingPath == "" && (!settingsOK || settings.path == "") {
		g.Normalize()
		return g, g.Validate()
	}
	state := "configured"
	if backingPath != "" {
		state = "active"
	} else if settings.disabled {
		state = "disabled"
	}
	attrs := map[string]string{"docker_engine_state": state}
	if settingsOK && settings.kind != "" {
		attrs["docker_engine_storage"] = settings.kind
	}
	g.Nodes = append(g.Nodes, model.Node{ID: dockerEngineID, Kind: "service", Name: "Docker engine", Attributes: attrs})
	addPath := func(name, relation string, evidence []model.Evidence) {
		id := model.StableID("mount", "bind", name)
		g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: "storage_path", Name: name})
		g.Edges = append(g.Edges, model.Edge{From: dockerEngineID, To: id, Relation: relation, Confidence: "observed", Evidence: evidence})
	}
	savedEvidence := model.Evidence{Source: "Unraid Docker configuration", Detail: "Saved Docker engine storage location.", ObservedAt: captured}
	if settingsOK && settings.path != "" && settings.path != backingPath {
		addPath(settings.path, "configured_for", []model.Evidence{savedEvidence})
	}
	if backingPath != "" {
		evidence := []model.Evidence{{Source: "Docker engine mount", Detail: backingDetail, ObservedAt: captured}}
		if settingsOK && settings.path == backingPath {
			evidence = append(evidence, savedEvidence)
		}
		addPath(backingPath, "hosted_on", evidence)
	}
	if backingPath != "" && runtimeCoverage == "complete" {
		for _, n := range docker.Nodes {
			if n.Kind != "container" {
				continue
			}
			g.Nodes = append(g.Nodes, model.Node{ID: n.ID, Kind: n.Kind, Name: n.Name})
			g.Edges = append(g.Edges, model.Edge{From: n.ID, To: dockerEngineID, Relation: "requires", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "docker inspect", Detail: "The inspected container uses the local Docker engine.", ObservedAt: docker.CollectedAt}}})
		}
	}
	g.Normalize()
	return g, g.Validate()
}

func dockerEngineRuntimeCoverage(docker model.Graph) string {
	for _, c := range docker.Coverage {
		if c.Source == "docker" && !c.Stale && (c.Status == "complete" || c.Status == "partial") {
			return c.Status
		}
	}
	return ""
}

func parseDockerEngineSettings(data []byte) (dockerEngineSettings, bool) {
	if len(data) == 0 || len(data) > dockerEngineConfigLimit || !utf8.Valid(data) {
		return dockerEngineSettings{}, false
	}
	var file, kind, enabled string
	seen := make(map[string]bool, 3)
	for _, line := range strings.Split(string(data), "\n") {
		key, raw, ok := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.TrimSpace(key)
		switch key {
		case "DOCKER_IMAGE_FILE", "DOCKER_IMAGE_TYPE", "DOCKER_ENABLED":
		default:
			continue
		}
		raw = strings.TrimSpace(raw)
		if !ok || seen[key] || len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
			return dockerEngineSettings{}, false
		}
		seen[key] = true
		value := raw[1 : len(raw)-1]
		if strings.ContainsAny(value, "\"\\$`") {
			return dockerEngineSettings{}, false
		}
		switch key {
		case "DOCKER_IMAGE_FILE":
			file = value
		case "DOCKER_IMAGE_TYPE":
			kind = value
		case "DOCKER_ENABLED":
			enabled = value
			if enabled != "yes" && enabled != "no" {
				return dockerEngineSettings{}, false
			}
		}
	}
	settings := dockerEngineSettings{disabled: enabled == "no"}
	if file == "" {
		return settings, settings.disabled
	}
	switch kind {
	case "folder":
		file = strings.TrimSuffix(file, "/")
		settings.kind = "directory"
	case "", "xfs":
		if !strings.HasSuffix(file, ".img") {
			return dockerEngineSettings{}, false
		}
		settings.kind = "image"
	default:
		return dockerEngineSettings{}, false
	}
	if !cleanHostPath(file) || file == "/" || file == dockerEngineMountPoint {
		return dockerEngineSettings{}, false
	}
	settings.path = file
	return settings, true
}

type dockerEngineMounts map[string][]storageMount

func readDockerEngineMounts(ctx context.Context, read storageRead) dockerEngineMounts {
	raw, err := read(ctx, unraidMountInfo)
	if err != nil || len(raw) == 0 || len(raw) > maxStorageState {
		return nil
	}
	mounts := dockerEngineMounts{}
	for len(raw) > 0 {
		var row []byte
		row, raw, _ = bytes.Cut(raw, []byte{'\n'})
		tooLong := len(row) > maxMountInfoRecord
		if tooLong {
			row = row[:maxMountInfoRecord]
		}
		mount := parseMountRecord(string(row), tooLong)
		if mount.point == "" {
			return nil
		}
		mounts[mount.point] = append(mounts[mount.point], mount)
	}
	return mounts
}

func (mounts dockerEngineMounts) visible(name string) (storageMount, bool) {
	var nearest, child storageMount
	for point := name; ; point = path.Dir(point) {
		records := mounts[point]
		if len(records) > 1 {
			return storageMount{}, false
		}
		if len(records) == 1 {
			parent := records[0]
			if parent.uncertain || (child.id != "" && child.parentID != parent.id) {
				return storageMount{}, false
			}
			if nearest.id == "" {
				nearest = parent
			}
			child = parent
		}
		if point == "/" {
			return nearest, len(records) == 1
		}
	}
}

func dockerEngineBacking(ctx context.Context, read storageRead, configuredPath string) (string, string) {
	mounts := readDockerEngineMounts(ctx, read)
	mount, visible := mounts.visible(dockerEngineMountPoint)
	if !visible || mount.point != dockerEngineMountPoint {
		return "", ""
	}
	if loop, ok := strings.CutPrefix(mount.source, "/dev/loop"); ok && mountNumber(loop) {
		if mount.root != "/" || (mount.filesystem != "btrfs" && mount.filesystem != "xfs") {
			return "", ""
		}
		data, err := read(ctx, "/sys/block/loop"+loop+"/loop/backing_file")
		backing := strings.TrimSuffix(string(data), "\n")
		if err != nil || len(data) > dockerEngineBackingLimit || !cleanHostPath(backing) || !strings.HasSuffix(backing, ".img") {
			return "", ""
		}
		// The mount may have changed while reading the loop device.
		if current, ok := readDockerEngineMounts(ctx, read).visible(dockerEngineMountPoint); !ok || current != mount {
			return "", ""
		}
		return backing, "The local Docker data root is backed by this loop image."
	}
	backing := mounts.dockerDirectoryBacking(mount, configuredPath)
	if backing == "" {
		return "", ""
	}
	return backing, "The local Docker data root is backed by this directory bind mount."
}

func (mounts dockerEngineMounts) dockerDirectoryBacking(bind storageMount, configuredPath string) string {
	matches := func(candidate string) bool {
		if candidate == "" || candidate == "/" || candidate == bind.point || strings.HasPrefix(candidate, bind.point+"/") {
			return false
		}
		m, ok := mounts.visible(candidate)
		if !ok || m.device != bind.device || m.filesystem != bind.filesystem || m.source != bind.source {
			return false
		}
		relative := strings.TrimPrefix(candidate, m.point)
		return path.Join(m.root, relative) == bind.root
	}
	if matches(configuredPath) {
		return configuredPath
	}
	// mount_image can replace /mnt/user with a direct storage path before
	// bind-mounting a directory. Recover the source from kernel identity and
	// root, and require one unambiguous visible path under /mnt.
	var backing string
	for point, records := range mounts {
		if !strings.HasPrefix(point, "/mnt/") || len(records) != 1 {
			continue
		}
		m := records[0]
		if m.uncertain || m.device != bind.device || m.filesystem != bind.filesystem || m.source != bind.source {
			continue
		}
		if m.root != "/" && bind.root != m.root && !strings.HasPrefix(bind.root, m.root+"/") {
			continue
		}
		candidate := path.Join(m.point, strings.TrimPrefix(bind.root, m.root))
		if cleanHostPath(candidate) && matches(candidate) {
			if backing != "" && backing != candidate {
				return ""
			}
			backing = candidate
		}
	}
	return backing
}
