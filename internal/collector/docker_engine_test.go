package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	engineTestRoot = "1 0 0:1 / / rw - rootfs rootfs rw\n"
	engineTestPool = "2 1 8:1 / /mnt/cache rw - xfs /dev/sda1 rw\n"
	engineTestLoop = "3 1 0:7 / /var/lib/docker rw - btrfs /dev/loop1 rw\n"
	engineTestBind = "3 1 8:1 /system/docker /var/lib/docker rw - xfs /dev/sda1 rw\n"
	engineTestConf = "DOCKER_ENABLED=\"yes\"\nDOCKER_IMAGE_FILE=\"/mnt/user/system/docker.img\"\nDOCKER_IMAGE_TYPE=\"\"\nIGNORED_OPTION=\"synthetic-private-marker\"\n"
)

func TestDockerEngineSettings(t *testing.T) {
	tests := []struct {
		name, config, path, kind string
		disabled, valid          bool
	}{
		{"btrfs image", engineTestConf, "/mnt/user/system/docker.img", "image", false, true},
		{"older image config", `DOCKER_IMAGE_FILE="/mnt/cache/system/docker.img"`, "/mnt/cache/system/docker.img", "image", false, true},
		{"xfs image", "DOCKER_IMAGE_TYPE=\"xfs\"\nDOCKER_IMAGE_FILE=\"/mnt/cache/system/docker-xfs.img\"", "/mnt/cache/system/docker-xfs.img", "image", false, true},
		{"directory with trailing slash", "DOCKER_IMAGE_TYPE=\"folder\"\nDOCKER_IMAGE_FILE=\"/mnt/fast pool/docker/\"", "/mnt/fast pool/docker", "directory", false, true},
		{"disabled with no path", `DOCKER_ENABLED="no"`, "", "", true, true},
		{"duplicate keys", engineTestConf + `DOCKER_IMAGE_FILE="/mnt/cache/system/docker.img"`, "", "", false, false},
		{"unsupported storage type", "DOCKER_IMAGE_TYPE=\"network\"\nDOCKER_IMAGE_FILE=\"/mnt/cache/system/docker.img\"", "", "", false, false},
		{"unsupported expansion", "DOCKER_IMAGE_FILE=\"/mnt/cache/${UNSET}/docker.img\"", "", "", false, false},
		{"unsafe relative traversal", `DOCKER_IMAGE_FILE="/mnt/cache/../docker.img"`, "", "", false, false},
		{"oversize settings", strings.Repeat("x", dockerEngineConfigLimit+1), "", "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseDockerEngineSettings([]byte(tt.config))
			if ok != tt.valid || got != (dockerEngineSettings{path: tt.path, kind: tt.kind, disabled: tt.disabled}) {
				t.Fatalf("settings = %+v, accepted %t", got, ok)
			}
		})
	}
}

func TestCollectDockerEngineBackingEvidence(t *testing.T) {
	tests := []struct {
		name, settings, mounts, loopPath, observedPath, savedPath string
		status                                                    string
		stale, alteredMount, alteredRoot, partial                 bool
	}{
		{
			name: "live loop image beside saved share alias", settings: engineTestConf,
			mounts: engineTestRoot + engineTestPool + engineTestLoop, loopPath: "/mnt/cache/system/docker.img\n",
			observedPath: "/mnt/cache/system/docker.img", savedPath: "/mnt/user/system/docker.img", status: "complete",
		},
		{
			name: "live image directly matches saved location", settings: engineTestConf,
			mounts: engineTestRoot + engineTestLoop, loopPath: "/mnt/user/system/docker.img\n",
			observedPath: "/mnt/user/system/docker.img", status: "complete",
		},
		{
			name: "live folder is a bind source on a pool", settings: strings.ReplaceAll(strings.ReplaceAll(engineTestConf, "docker.img", "docker/"), `DOCKER_IMAGE_TYPE=""`, `DOCKER_IMAGE_TYPE="folder"`),
			mounts:       engineTestRoot + engineTestPool + engineTestBind,
			observedPath: "/mnt/cache/system/docker", savedPath: "/mnt/user/system/docker", status: "complete",
		},
		{
			name: "saved paths may change while a previous folder is active", settings: engineTestConf,
			mounts:       engineTestRoot + engineTestPool + engineTestBind,
			observedPath: "/mnt/cache/system/docker", savedPath: "/mnt/user/system/docker.img", status: "complete",
		},
		{
			name:     "remounted data root uses the active pool despite saved folder settings",
			settings: "DOCKER_ENABLED=\"yes\"\nDOCKER_IMAGE_TYPE=\"folder\"\nDOCKER_IMAGE_FILE=\"/mnt/cache/system/docker/\"\n",
			mounts: engineTestRoot + engineTestPool +
				"4 1 8:2 / /mnt/other rw - xfs /dev/sdb2 rw\n" +
				"5 1 8:2 /system/docker /var/lib/docker rw - xfs /dev/sdb2 rw\n",
			observedPath: "/mnt/other/system/docker", savedPath: "/mnt/cache/system/docker", status: "complete",
		},
		{
			name: "image present but Docker root differs", settings: engineTestConf,
			mounts: engineTestRoot + engineTestLoop, loopPath: "/mnt/user/system/docker.img\n", alteredRoot: true,
			savedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{
			name: "mount is replaced during loop read", settings: engineTestConf,
			mounts: engineTestRoot + engineTestLoop, loopPath: "/mnt/user/system/docker.img\n", alteredMount: true,
			savedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{
			name: "deleted loop backing is not active evidence", settings: engineTestConf,
			mounts: engineTestRoot + engineTestLoop, loopPath: "/mnt/user/system/docker.img (deleted)\n",
			savedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{
			name: "stacked mount hides loop", settings: engineTestConf,
			mounts:   engineTestRoot + engineTestLoop + "5 3 8:1 /system/docker /var/lib/docker rw - xfs /dev/sda1 rw\n",
			loopPath: "/mnt/user/system/docker.img\n", savedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{
			name: "ambiguous bind aliases", settings: engineTestConf,
			mounts:    engineTestRoot + engineTestPool + engineTestBind + "5 1 8:1 / /mnt/alias rw - xfs /dev/sda1 rw\n",
			savedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{
			name: "metadata with a hidden mount parent is ambiguous", settings: engineTestConf,
			mounts:   engineTestRoot + engineTestLoop + "5 1 8:1 / /var/lib rw - xfs /dev/sda1 rw\n",
			loopPath: "/mnt/user/system/docker.img\n", savedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{
			name: "outdated runtime inventory never creates container edges", settings: engineTestConf,
			mounts: engineTestRoot + engineTestLoop, loopPath: "/mnt/user/system/docker.img\n", stale: true,
			savedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{
			name: "disabled docker still has a saved path", settings: strings.ReplaceAll(engineTestConf, `DOCKER_ENABLED="yes"`, `DOCKER_ENABLED="no"`), stale: true,
			savedPath: "/mnt/user/system/docker.img", status: "complete",
		},
		{
			name: "partial runtime verifies backing without creating container references", settings: engineTestConf,
			mounts: engineTestRoot + engineTestLoop, loopPath: "/mnt/user/system/docker.img\n", partial: true,
			observedPath: "/mnt/user/system/docker.img", status: "complete",
		},
		{
			name:   "missing config can retain independent image proof",
			mounts: engineTestRoot + engineTestLoop, loopPath: "/mnt/user/system/docker.img\n",
			observedPath: "/mnt/user/system/docker.img", status: "partial",
		},
		{name: "missing settings and unavailable mounts", status: "unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const containerID = "container:fixture"
			runtimeStatus := "complete"
			if tt.partial {
				runtimeStatus = "partial"
			}
			docker := model.Graph{CollectedAt: "2026-01-01T00:00:00Z", Nodes: []model.Node{
				{ID: containerID, Name: "fixture", Kind: "container", Attributes: map[string]string{"synthetic": "runtime-private-marker"}},
			}, Coverage: []model.Coverage{{Source: "docker", Status: runtimeStatus, Stale: tt.stale}}}
			var mountReads int
			read := func(_ context.Context, file string) ([]byte, error) {
				switch file {
				case dockerEngineConfigFile:
					if tt.settings != "" {
						return []byte(tt.settings), nil
					}
				case unraidMountInfo:
					mountReads++
					if tt.alteredMount && mountReads == 2 {
						return []byte(engineTestRoot + engineTestBind), nil
					}
					return []byte(tt.mounts), nil
				case "/sys/block/loop1/loop/backing_file":
					return []byte(tt.loopPath), nil
				default:
					t.Fatalf("opened unexpected path %q", file)
				}
				return nil, fs.ErrNotExist
			}
			readRoot := func(context.Context) (string, error) {
				if tt.stale {
					t.Fatal("requested engine root for stale Docker inventory")
				}
				if tt.alteredRoot {
					return "/another/docker", nil
				}
				return dockerEngineMountPoint, nil
			}
			g, err := collectDockerEngine(context.Background(), docker, read, readRoot)
			if err != nil {
				t.Fatal(err)
			}
			if g.Coverage[0].Source != dockerEngineSource || g.Coverage[0].Status != tt.status {
				t.Fatalf("coverage = %+v", g.Coverage)
			}
			expected := map[string]string{}
			if tt.observedPath != "" {
				expected["hosted_on"] = model.StableID("mount", "bind", tt.observedPath)
				if !tt.partial {
					expected["requires"] = dockerEngineID
				}
			}
			if tt.savedPath != "" {
				expected["configured_for"] = model.StableID("mount", "bind", tt.savedPath)
			}
			if len(g.Edges) != len(expected) {
				t.Fatalf("edges = %+v, want %+v", g.Edges, expected)
			}
			for _, edge := range g.Edges {
				from := dockerEngineID
				if edge.Relation == "requires" {
					from = containerID
				}
				if expected[edge.Relation] != edge.To || edge.Confidence != "observed" || edge.From != from || edge.Evidence[0].ObservedAt == "" {
					t.Errorf("unexpected edge %+v", edge)
				}
			}
			data, _ := json.Marshal(g)
			if strings.Contains(string(data), "private-marker") {
				t.Fatal("unexpected raw config or Docker metadata")
			}
		})
	}
}

func TestCollectDockerEngineRespectsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := collectDockerEngine(ctx, model.Graph{}, readDockerEngineMetadata, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation", err)
	}
}

func TestDockerEngineMetadataRequiresRegularFile(t *testing.T) {
	if _, err := readDockerEngineMetadata(context.Background(), filepath.Join(t.TempDir(), ".")); err == nil {
		t.Fatal("directory was accepted as Docker metadata")
	}
}
