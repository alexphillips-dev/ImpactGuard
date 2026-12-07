package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const storageTestDisks = `["cache_apps"]
name="cache_apps"
type="Cache"
device="sdb"
fsType="btrfs"
fsStatus="Mounted"
uuid="private-filesystem-id"
["cache_apps2"]
name="cache_apps2"
type="Cache"
device="sdc"
["cache_data"]
name="cache_data"
type="Cache"
device="nvme0n1"
fsType="zfs"
fsStatus="Mounted"
fsMountpoint="/mnt/cache_data"
["disk1"]
name="disk1"
type="Data"
status="DISK_OK"
device="sda"
fsType="xfs"
fsStatus="Mounted"
["disk2"]
name="disk2"
type="Data"
status="DISK_NP"
["offline"]
name="offline"
type="Cache"
device="sde"
fsType="xfs"
fsStatus="-"
`

const storageTestShares = `["appdata"]
name="appdata"
cachePool="cache_apps"
cachePool2="cache_data"
useCache="prefer"
comment="private secret"
`

const storageTestMounts = `20 1 0:1 / / rw - rootfs rootfs rw
21 20 8:17 / /mnt/cache_apps rw - btrfs /dev/sdc1 rw
22 20 0:30 / /mnt/cache_data rw - zfs cache_data rw
23 22 0:31 / /mnt/cache_data/movie\040library rw - zfs cache_data/media rw
24 21 0:32 / /mnt/cache_apps/remote rw - cifs //example.invalid/private rw
25 20 9:1 / /mnt/disk1 rw - xfs /dev/md1p1 rw
26 22 0:33 / /mnt/cache_data/alien rw - zfs otherpool/alien rw
`

func TestCollectStorageProvesOwnershipAndRetainsAmbiguity(t *testing.T) {
	read := fixtureStorageReader(storageTestDisks, storageTestShares, storageTestMounts)
	probe := func(name string) (fs.FileInfo, error) {
		switch name {
		case "/mnt/cache_apps/appdata/missing":
			return nil, fs.ErrNotExist
		case "/mnt/cache_apps/appdata/symlink":
			return simpleStorageInfo{mode: fs.ModeSymlink}, nil
		case "/mnt/cache_apps/appdata/unreadable":
			return nil, fs.ErrPermission
		}
		for _, prefix := range []string{"/mnt/user", "/mnt/user0", "/mnt/cache_apps/remote", "/mnt/offline", "/mnt/cache_data/alien", "/mnt/cache_appsuffix"} {
			if strings.HasPrefix(name, prefix) {
				t.Errorf("probed an untrusted mount: %s", name)
			}
		}
		return simpleStorageInfo{mode: fs.ModeDir}, nil
	}
	cases := []struct {
		path, resolution, relation, target, reason string
	}{
		{"/mnt/cache_apps/appdata/plex", "verified", "hosted_on", "cache_apps", ""},
		{"/mnt/cache_data/movie library/movie", "verified", "hosted_on", "cache_data", ""},
		{"/mnt/disk1/media", "verified", "hosted_on", "disk1", ""},
		{"/mnt/user/appdata/plex", "virtual_share", "within_share", "appdata", ""},
		{"/mnt/user0/appdata/plex", "virtual_share", "within_share", "appdata", ""},
		{"/mnt/user/domains/vm", "virtual_share", "within_share", "domains", ""},
		{"/mnt/cache_apps/appdata/missing", "missing", "", "", ""},
		{"/mnt/cache_apps/appdata/symlink/child", "unresolved", "", "", model.StorageSymlink},
		{"/mnt/cache_apps/appdata/unreadable", "unresolved", "", "", model.StoragePathMetadataUnavailable},
		{"/mnt/cache_apps/remote/appdata", "unresolved", "", "", model.StorageMountBackingMismatch},
		{"/mnt/cache_data/alien/appdata", "unresolved", "", "", model.StorageMountBackingMismatch},
		{"/mnt/cache_appsuffix/apps", "unresolved", "", "", model.StorageOutsideManaged},
		{"/var/lib/docker/volumes/example/_data", "unresolved", "", "", model.StorageOutsideManaged},
		{"/mnt/offline/appdata", "unresolved", "", "", model.StorageVolumeUnverified},
		{"/mnt/cache_apps/../cache_data/moved", "unresolved", "", "", model.StorageInvalidPath},
	}
	paths := make([]model.Node, 0, len(cases))
	for _, tc := range cases {
		paths = append(paths, model.Node{
			ID: model.StableID("mount", "bind", tc.path), Kind: "storage_path", Name: tc.path,
			Attributes: map[string]string{"mount_type": "bind"},
		})
	}
	g, err := collectStorage(context.Background(), paths, read, probe)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]model.Node{}
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	edges := map[string]model.Edge{}
	for _, e := range g.Edges {
		if _, double := edges[e.From]; double {
			t.Fatalf("path has conflicting edges: %+v", e)
		}
		edges[e.From] = e
	}
	for i, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			input := paths[i]
			n := nodes[input.ID]
			if n.Attributes["storage_resolution"] != tc.resolution || n.Attributes[model.StorageUnresolvedReasonAttribute] != tc.reason ||
				n.Attributes["mount_type"] != "bind" || input.Attributes["storage_resolution"] != "" {
				t.Fatalf("unexpected path metadata: %+v", n)
			}
			e := edges[n.ID]
			if e.Relation != tc.relation || nodes[e.To].Name != tc.target {
				t.Fatalf("unexpected path resolution: %+v", e)
			}
			if tc.relation != "" && (e.Confidence != "observed" || e.Evidence[0].ObservedAt == "") {
				t.Fatalf("missing capture evidence: %+v", e)
			}
		})
	}
	if _, ok := nodes[model.StableID("pool", "cache_apps2")]; ok {
		t.Fatal("Btrfs member was treated as a separate pool")
	}
	if nodes[model.StableID("share", "appdata")].Attributes["cachePool2"] != "cache_data" {
		t.Fatal("missing expected share policy metadata")
	}
	data, err := json.Marshal(g)
	if err != nil || strings.Contains(string(data), "private") {
		t.Fatal("unexpected private source metadata captured")
	}
}

func TestCollectStorageMatchesEncryptedArraySlotDevice(t *testing.T) {
	path := model.Node{ID: "encrypted-path", Kind: "storage_path", Name: "/mnt/disk1/appdata"}
	for _, tc := range []struct {
		name, filesystem, source string
		verified                 bool
	}{
		{"matching encrypted array slot", "luks:xfs", "/dev/mapper/md1p1", true},
		{"mapper from different slot", "luks:xfs", "/dev/mapper/md2p1", false},
		{"unverified device mapper alias", "luks:xfs", "/dev/dm-0", false},
		{"encrypted inventory with raw source", "luks:xfs", "/dev/md1p1", false},
		{"unencrypted inventory with mapper source", "xfs", "/dev/mapper/md1p1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disks := strings.Replace(storageTestDisks, `fsType="xfs"`, `fsType="`+tc.filesystem+`"`, 1)
			mounts := strings.Replace(storageTestMounts, "/dev/md1p1", tc.source, 1)
			g, err := collectStorage(context.Background(), []model.Node{path}, fixtureStorageReader(disks, storageTestShares, mounts), func(string) (fs.FileInfo, error) {
				if !tc.verified {
					t.Error("probed a path on an unverified device")
				}
				return simpleStorageInfo{mode: fs.ModeDir}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.verified {
				if len(g.Edges) != 1 || g.Edges[0].Relation != "hosted_on" || g.Edges[0].To != model.StableID("disk", "disk1") {
					t.Fatalf("expected proof of matching encrypted array slot: %+v", g.Edges)
				}
				return
			}
			for _, node := range g.Nodes {
				if node.ID == path.ID && node.Attributes[model.StorageUnresolvedReasonAttribute] == model.StorageMountBackingMismatch && len(g.Edges) == 0 {
					return
				}
			}
			t.Fatalf("expected an unresolved path without physical proof: %+v", g)
		})
	}
}

func TestStoragePathReportsUnverifiedMountAndInventoryGates(t *testing.T) {
	volume, ok := unraidVolume("disk1", map[string]string{"type": "Data", "fsType": "xfs", "fsStatus": "Mounted"})
	if !ok || !volume.mounted {
		t.Fatal("expected usable array disk fixture")
	}
	for _, tc := range []struct {
		name, reason      string
		inventoryComplete bool
		volumes           map[string]storageVolume
		mounts            []storageMount
	}{
		{name: "incomplete inventory", reason: model.StorageVolumeUnverified},
		{name: "kernel table unavailable", reason: model.StorageMountTableUnavailable, inventoryComplete: true, volumes: map[string]storageVolume{"disk1": volume}},
		{name: "array mount missing", reason: model.StorageMountNotFound, inventoryComplete: true, volumes: map[string]storageVolume{"disk1": volume}, mounts: []storageMount{{point: "/", root: "/"}}},
		{name: "ambiguous parent mount", reason: model.StorageMountScopeUncertain, inventoryComplete: true, volumes: map[string]storageVolume{"disk1": volume}, mounts: []storageMount{{point: "/mnt", uncertain: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := storagePath("/mnt/disk1/appdata", tc.volumes, tc.inventoryComplete, nil, tc.mounts, func(string) (fs.FileInfo, error) {
				t.Fatal("probed a path without physical mount evidence")
				return nil, fs.ErrPermission
			})
			if result.resolution != "unresolved" || result.reason != tc.reason || result.relation != "" {
				t.Fatalf("wrong failed-check reason: %+v", result)
			}
		})
	}
}

func TestCollectStorageFailsClosedOnMissingOrConflictingEvidence(t *testing.T) {
	const ref = "/mnt/cache_apps/appdata/plex"
	paths := []model.Node{{ID: "fixture-path", Kind: "storage_path", Name: ref}}
	for _, tc := range []struct{ name, disks, mounts, inventory, resolution string }{
		{"no state", "", storageTestMounts, "unavailable", "unavailable"},
		{"no mount", storageTestDisks, "", "complete", "unavailable"},
		{"conflicting pool record", storageTestDisks + "\n[\"cache_apps\"]\ntype=\"Cache\"\n", storageTestMounts, "partial", "partial"},
		{"stacked root", storageTestDisks, storageTestMounts + "27 21 8:17 / /mnt/cache_apps rw - btrfs /dev/sdc1 rw\n", "complete", "partial"},
		{"stacked namespace root", storageTestDisks, storageTestMounts + "27 20 0:37 / / rw - tmpfs none rw\n", "complete", "partial"},
		{"intervening mnt mount", storageTestDisks, storageTestMounts + "27 20 0:37 / /mnt rw - tmpfs none rw\n", "complete", "partial"},
		{"stacked mnt mounts", storageTestDisks, storageTestMounts + "27 20 0:37 / /mnt rw - tmpfs none rw\n28 27 0:38 / /mnt rw - tmpfs none rw\n", "complete", "partial"},
		{"incorrect source", storageTestDisks, strings.Replace(storageTestMounts, "/dev/sdc1", "/dev/sdx1", 1), "complete", "partial"},
		{"mount only has bind root", storageTestDisks, strings.Replace(storageTestMounts, "8:17 / /mnt", "8:17 /external /mnt", 1), "complete", "partial"},
		{"malformed table", storageTestDisks, "broken mount table", "complete", "unavailable"},
		{"mismatched Unraid mount point", strings.Replace(storageTestDisks, "fsType=\"btrfs\"", "fsType=\"btrfs\"\nfsMountpoint=\"/mnt/other\"", 1), storageTestMounts, "complete", "partial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, err := collectStorage(context.Background(), paths, fixtureStorageReader(tc.disks, storageTestShares, tc.mounts), func(path string) (fs.FileInfo, error) {
				t.Errorf("probed path before establishing ownership: %s", path)
				return nil, fs.ErrPermission
			})
			if err != nil || len(g.Edges) != 0 {
				t.Fatalf("expected no physical edge: %+v (%v)", g, err)
			}
			status := map[string]string{}
			for _, c := range g.Coverage {
				status[c.Source] = c.Status
			}
			if status["unraid-storage"] != tc.inventory || status["storage-path-resolution"] != tc.resolution {
				t.Fatalf("unexpected coverage: %+v", status)
			}
			if tc.inventory == "unavailable" {
				for _, c := range g.Coverage {
					if (c.Source == "unraid-storage" || c.Source == "storage-path-resolution") && c.Reason != "storage_inventory_unavailable" {
						t.Fatalf("missing storage inventory failure reason: %+v", c)
					}
				}
			}
		})
	}
}

func TestCollectStorageReadsLongMountRowsAndEscapedPaths(t *testing.T) {
	// A container overlay can have a long lowerdir option. Continue through
	// it, and keep ASCII delimiters distinct from Unicode path data.
	mounts := "19 20 0:34 / /run/containers/overlay rw shared:19 future:1 - overlay overlay rw,lowerdir=" +
		strings.Repeat("/var/lib/docker/overlay2/l/synthetic:", 3000) + "/lower\n" + storageTestMounts +
		"28 22 0:35 / /mnt/cache_data/movie\u2003library rw - cifs none rw\n" +
		`29 22 0:36 / /mnt/cache_data/back\134040slash rw - zfs cache_data/nested rw` + "\n"
	paths := []model.Node{
		{ID: "direct", Kind: "storage_path", Name: "/mnt/cache_apps/appdata"},
		{ID: "unicode", Kind: "storage_path", Name: "/mnt/cache_data/movie\u2003library/movie"},
		{ID: "backslash", Kind: "storage_path", Name: `/mnt/cache_data/back\040slash/movie`},
	}
	g, err := collectStorage(context.Background(), paths, fixtureStorageReader(storageTestDisks, storageTestShares, mounts), func(name string) (fs.FileInfo, error) {
		if strings.Contains(name, "\u2003") {
			t.Errorf("probed an unsupported nested mount: %s", name)
		}
		return simpleStorageInfo{mode: fs.ModeDir}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	resolutions := map[string]string{}
	for _, node := range g.Nodes {
		resolutions[node.ID] = node.Attributes["storage_resolution"]
	}
	if resolutions["direct"] != "verified" || resolutions["unicode"] != "unresolved" || resolutions["backslash"] != "verified" {
		t.Fatalf("unexpected resolutions after long overlay row: %+v", resolutions)
	}
	if got := storageTestCoverage(t, g); got.Status != "partial" || got.Reason != "storage_backing_unresolved" {
		t.Fatalf("long mount row caused a table failure: %+v", got)
	}
}

func TestCollectStorageScopesMountFailuresAndRetainsVirtualShares(t *testing.T) {
	const begin = "30 21 0:37 / "
	const openMarker = "synthetic-private-mount-source"
	longOptions := " rw - overlay overlay rw,lowerdir=" + strings.Repeat("x", maxMountInfoRecord)
	tests := []struct {
		name, mounts, status, reason string
		readErr                      error
		physical                     bool
	}{
		{name: "scoped malformed sibling", mounts: storageTestMounts + begin + "/mnt/cache_apps/appdata-other rw - cifs " + openMarker, status: "partial", reason: "mountinfo_partial", physical: true},
		{name: "scoped malformed parent", mounts: storageTestMounts + begin + "/mnt/cache_apps rw - cifs " + openMarker, status: "partial", reason: "mountinfo_partial"},
		{name: "scoped malformed root", mounts: storageTestMounts + begin + "/ rw - cifs " + openMarker, status: "partial", reason: "mountinfo_partial"},
		{name: "deleted bind root outside storage", mounts: storageTestMounts + "30 21 0:37 /retired//deleted /run/fixture rw - tmpfs none rw\n", status: "partial", reason: "mountinfo_partial", physical: true},
		{name: "namespace-relative cgroup root outside storage", mounts: "30 21 0:37 /.. /sys/fs/cgroup rw - cgroup2 cgroup2 rw\n" + storageTestMounts, status: "partial", reason: "mountinfo_partial", physical: true},
		{name: "deleted bind root at storage ancestor", mounts: storageTestMounts + "30 21 0:37 /retired//deleted /mnt rw - tmpfs none rw\n", status: "partial", reason: "mountinfo_partial"},
		{name: "namespace-relative root at expected volume", mounts: strings.Replace(storageTestMounts, " / /mnt/cache_apps ", " /.. /mnt/cache_apps ", 1), status: "partial", reason: "mountinfo_partial"},
		{name: "only deleted bind roots", mounts: "30 21 0:37 /retired//deleted /run/fixture rw - tmpfs none rw\n", status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "undecodable prefix", mounts: storageTestMounts + "bad ID 0:37 / /mnt/elsewhere rw - cifs none rw", status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "undecodable mount point", mounts: storageTestMounts + begin + `/mnt/cache_apps\999 rw - cifs none rw`, status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "noncanonical mount point", mounts: storageTestMounts + begin + "/mnt/cache_apps/../other rw - cifs none rw", status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "all malformed", mounts: begin + "/mnt/other rw - cifs " + openMarker, status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "long unaffected row", mounts: begin + "/run/other" + longOptions + "\n" + storageTestMounts, status: "partial", reason: "mountinfo_line_too_long", physical: true},
		{name: "long overlapping row", mounts: storageTestMounts + begin + "/mnt/cache_apps/appdata" + longOptions, status: "partial", reason: "mountinfo_line_too_long"},
		{name: "long undecodable prefix", mounts: storageTestMounts + strings.Repeat("x", maxMountInfoRecord+1), status: "unavailable", reason: "mountinfo_line_too_long"},
		{name: "table limit", mounts: storageTestMounts + strings.Repeat("x", maxStorageState), status: "unavailable", reason: "mountinfo_too_large"},
		{name: "read limit", readErr: errStorageTooLarge, status: "unavailable", reason: "mountinfo_too_large"},
		{name: "empty", status: "unavailable", reason: "mountinfo_empty"},
		{name: "open failure", readErr: errors.Join(errStorageOpen, errors.New(openMarker)), status: "unavailable", reason: "mountinfo_open_failed"},
		{name: "access denied", readErr: errors.Join(errStorageOpen, fs.ErrPermission), status: "unavailable", reason: "mountinfo_access_denied"},
		{name: "read failure with incomplete data", mounts: storageTestMounts, readErr: io.ErrUnexpectedEOF, status: "unavailable", reason: "mountinfo_read_failed"},
	}
	paths := []model.Node{
		{ID: "direct", Kind: "storage_path", Name: "/mnt/cache_apps/appdata/plex"},
		{ID: "share", Kind: "storage_path", Name: "/mnt/user/appdata/plex"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			read := fixtureStorageReader(storageTestDisks, storageTestShares, "")
			g, err := collectStorage(context.Background(), paths, func(ctx context.Context, file string) ([]byte, error) {
				if file == unraidMountInfo {
					return []byte(tc.mounts), tc.readErr
				}
				return read(ctx, file)
			}, func(name string) (fs.FileInfo, error) {
				if !tc.physical || strings.HasPrefix(name, "/mnt/user") {
					t.Errorf("probed a path without physical mount evidence: %s", name)
				}
				return simpleStorageInfo{mode: fs.ModeDir}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			relations := map[string]string{}
			for _, edge := range g.Edges {
				relations[edge.From] = edge.Relation
			}
			physical := relations["direct"] == "hosted_on"
			if physical != tc.physical || relations["share"] != "within_share" {
				t.Fatalf("unexpected dependency evidence: %+v", relations)
			}
			if got := storageTestCoverage(t, g); got.Status != tc.status || got.Reason != tc.reason || strings.Contains(got.Detail, openMarker) {
				t.Fatalf("unexpected redacted mount coverage: %+v", got)
			}
		})
	}
}

func TestStorageReadReportsOpenFailure(t *testing.T) {
	_, err := readStorageState(context.Background(), filepath.Join(t.TempDir(), "missing"))
	if !errors.Is(err, errStorageOpen) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected a distinguishable open failure, got %v", err)
	}
}

func TestCollectStoragePathLimitKeepsSourceFailures(t *testing.T) {
	paths := make([]model.Node, maxStoragePaths+1)
	paths[maxStoragePaths] = model.Node{ID: "over-limit", Kind: "storage_path", Name: "/mnt/cache_apps/appdata"}
	for _, tc := range []struct{ mounts, status, reason string }{
		{storageTestMounts, "partial", "storage_path_limit"},
		{"", "unavailable", "mountinfo_read_failed"},
	} {
		g, err := collectStorage(context.Background(), paths, fixtureStorageReader(storageTestDisks, storageTestShares, tc.mounts), func(name string) (fs.FileInfo, error) {
			t.Fatalf("unexpected probe for a path outside the inspection limit: %s", name)
			return nil, fs.ErrPermission
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := storageTestCoverage(t, g); got.Status != tc.status || got.Reason != tc.reason {
			t.Fatalf("unexpected path limit coverage: %+v", got)
		}
	}
}

func storageTestCoverage(t *testing.T, g model.Graph) model.Coverage {
	t.Helper()
	for _, coverage := range g.Coverage {
		if coverage.Source == "storage-path-resolution" {
			return coverage
		}
	}
	t.Fatal("missing storage-path-resolution coverage")
	return model.Coverage{}
}

func fixtureStorageReader(disks, shares, mounts string) storageRead {
	data := map[string]string{unraidDisksFile: disks, unraidSharesFile: shares, unraidMountInfo: mounts}
	return func(_ context.Context, name string) ([]byte, error) {
		if data[name] == "" {
			return nil, errors.New("test source unavailable")
		}
		return []byte(data[name]), nil
	}
}

type simpleStorageInfo struct{ mode fs.FileMode }

func (s simpleStorageInfo) Name() string       { return "fixture" }
func (s simpleStorageInfo) Size() int64        { return 0 }
func (s simpleStorageInfo) Mode() fs.FileMode  { return s.mode }
func (s simpleStorageInfo) ModTime() time.Time { return time.Time{} }
func (s simpleStorageInfo) IsDir() bool        { return s.mode.IsDir() }
func (s simpleStorageInfo) Sys() any           { return nil }
