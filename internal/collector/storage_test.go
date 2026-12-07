package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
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
		path, resolution, relation, target string
	}{
		{"/mnt/cache_apps/appdata/plex", "verified", "hosted_on", "cache_apps"},
		{"/mnt/cache_data/movie library/movie", "verified", "hosted_on", "cache_data"},
		{"/mnt/disk1/media", "verified", "hosted_on", "disk1"},
		{"/mnt/user/appdata/plex", "virtual_share", "within_share", "appdata"},
		{"/mnt/user0/appdata/plex", "virtual_share", "within_share", "appdata"},
		{"/mnt/user/domains/vm", "virtual_share", "within_share", "domains"},
		{"/mnt/cache_apps/appdata/missing", "missing", "", ""},
		{"/mnt/cache_apps/appdata/symlink/child", "unresolved", "", ""},
		{"/mnt/cache_apps/appdata/unreadable", "unresolved", "", ""},
		{"/mnt/cache_apps/remote/appdata", "unresolved", "", ""},
		{"/mnt/cache_data/alien/appdata", "unresolved", "", ""},
		{"/mnt/cache_appsuffix/apps", "unresolved", "", ""},
		{"/mnt/offline/appdata", "unresolved", "", ""},
		{"/mnt/cache_apps/../cache_data/moved", "unresolved", "", ""},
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
			if n.Attributes["storage_resolution"] != tc.resolution || n.Attributes["mount_type"] != "bind" || input.Attributes["storage_resolution"] != "" {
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

func TestCollectStorageFailsClosedOnMissingOrConflictingEvidence(t *testing.T) {
	const ref = "/mnt/cache_apps/appdata/plex"
	paths := []model.Node{{ID: "fixture-path", Kind: "storage_path", Name: ref}}
	for _, tc := range []struct{ name, disks, mounts, inventory, resolution string }{
		{"no state", "", storageTestMounts, "unavailable", "unavailable"},
		{"no mount", storageTestDisks, "", "complete", "unavailable"},
		{"conflicting pool record", storageTestDisks + "\n[\"cache_apps\"]\ntype=\"Cache\"\n", storageTestMounts, "partial", "partial"},
		{"stacked root", storageTestDisks, storageTestMounts + "27 21 8:17 / /mnt/cache_apps rw - btrfs /dev/sdc1 rw\n", "complete", "partial"},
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
		})
	}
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
