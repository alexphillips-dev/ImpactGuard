package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func fixtureStoragePaths(stat func(string) (fs.FileInfo, error), link, locations func(string) (string, error)) storagePathReaders {
	var readers storagePathReaders
	if stat != nil {
		readers.stat = func(name, _ string) (fs.FileInfo, error) { return stat(name) }
	}
	if link != nil {
		readers.link = func(name, _ string) (string, error) { return link(name) }
	}
	if locations != nil {
		readers.locations = func(name, _ string) (string, error) { return locations(name) }
	}
	return readers
}

func collectStorage(ctx context.Context, paths []model.Node, read storageRead, stat func(string) (fs.FileInfo, error), link, locations func(string) (string, error)) (model.Graph, error) {
	return collectStorageWithReaders(ctx, paths, read, fixtureStoragePaths(stat, link, locations), storageFileReaders{}, storageHealthReaders{})
}

func TestMalformedStorageStateRetainsInventoryAndHistory(t *testing.T) {
	const bootDisk = `["flash"]
name="flash"
type="Boot"
`
	const emptyDisks = bootDisk + `["disk1"]
name="disk1"
type="Data"
status="DISK_NP"
`
	for _, tc := range []struct{ name, disks, shares, partialSource string }{
		{"readable empty disks", "", storageTestShares, "unraid-storage"},
		{"comment-only disks", "# No records in this observation\n", storageTestShares, "unraid-storage"},
		{"mounted array slot omitted from nonempty census", bootDisk, storageTestShares, "unraid-storage"},
		{"mounted array slot listed as unassigned", emptyDisks, storageTestShares, "unraid-storage"},
		{"orphan disk assignments", "name=\"cache_apps\"\ntype=\"Cache\"\n", storageTestShares, "unraid-storage"},
		{"disk missing type", "[\"cache_apps\"]\nname=\"cache_apps\"\n", storageTestShares, "unraid-storage"},
		{"disk invalid type", "[\"cache_apps\"]\nname=\"cache_apps\"\ntype=\"invalid\"\n", storageTestShares, "unraid-storage"},
		{"disk conflicting name", "[\"cache_apps\"]\nname=\"different\"\ntype=\"Cache\"\n", storageTestShares, "unraid-storage"},
		{"orphan share assignments", storageTestDisks, "name=\"appdata\"\ncachePool=\"cache_apps\"\n", "unraid-shares"},
		{"share conflicting name", storageTestDisks, "[\"appdata\"]\nname=\"different\"\n", "unraid-shares"},
		{"valid empty inventory", emptyDisks, "# No configured shares\n", ""},
		{"valid empty shares file", emptyDisks, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, dir := context.Background(), t.TempDir()
			now := time.Now().UTC()
			read := fixtureStorageReader(storageTestDisks, storageTestShares, storageTestMounts)
			open := func(name string, _ int64) (*os.File, error) { return os.Open(filepath.Join(dir, name)) }
			workloads := func(source string) func(context.Context) (model.Graph, error) {
				return func(context.Context) (model.Graph, error) {
					return model.Graph{SchemaVersion: "1.0", CollectedAt: now.Format(time.RFC3339Nano), Origin: source,
						Coverage: []model.Coverage{{Source: source, Status: "complete"}}}, nil
				}
			}
			providers := inventory.Providers{
				Docker: workloads("docker"), Libvirt: workloads("libvirt"),
				Storage: func(ctx context.Context, paths []model.Node) (model.Graph, error) {
					return collectStorage(ctx, paths, read, nil, nil, nil)
				},
			}
			before, err := inventory.Capture(ctx, dir, providers, now, open)
			if err != nil || len(before.Nodes) == 0 {
				t.Fatalf("initial inventory: %d nodes, %v", len(before.Nodes), err)
			}
			mounts := storageTestMounts
			if tc.partialSource == "" {
				mounts = "20 1 0:1 / / rw - rootfs rootfs rw\n"
			}
			nextRead := fixtureStorageReader(tc.disks, tc.shares, mounts)
			read = func(ctx context.Context, name string) ([]byte, error) {
				if name == unraidDisksFile && tc.disks == "" || name == unraidSharesFile && tc.shares == "" {
					return nil, nil
				}
				return nextRead(ctx, name)
			}
			now = now.Add(time.Minute)
			after, err := inventory.Capture(ctx, dir, providers, now, open)
			if err != nil {
				t.Fatal(err)
			}
			diff, err := history.Diff(before, after)
			if err != nil {
				t.Fatal(err)
			}
			if tc.partialSource == "" {
				if len(after.Nodes) != 0 || len(diff.Resources) != len(before.Nodes) {
					t.Fatalf("valid disappearance: %d nodes, %d changes", len(after.Nodes), len(diff.Resources))
				}
				return
			}
			if !slices.ContainsFunc(after.Coverage, func(row model.Coverage) bool {
				return row.Source == tc.partialSource && row.Status == "partial" && row.Stale
			}) || len(after.Nodes) != len(before.Nodes) || len(diff.Resources) != 0 {
				t.Fatalf("malformed state displaced known inventory: %+v, %d nodes, %d changes", after.Coverage, len(after.Nodes), len(diff.Resources))
			}
			read = fixtureStorageReader("", "", "")
			now = now.Add(time.Minute)
			fallback, err := inventory.Capture(ctx, dir, providers, now, open)
			if err != nil || len(fallback.Nodes) != len(before.Nodes) {
				t.Fatalf("last complete inventory was lost after the next failed capture: %d nodes, %v", len(fallback.Nodes), err)
			}
		})
	}
}

func TestOmittedArraySlotRequiresVisibleNativeMountEvidence(t *testing.T) {
	const root = "20 1 0:1 / / rw - rootfs rootfs rw\n"
	const native = "21 20 9:1 / /mnt/disk1 rw - xfs /dev/md1p1 rw\n"
	for _, tc := range []struct {
		name, mount string
		conflict    bool
	}{
		{"visible array slot", native, true},
		{"visible mapped slot", "21 20 253:0 / /mnt/disk1 rw - ext4 /dev/mapper/md1p1 rw\n", true},
		{"unrelated device", strings.Replace(native, "/dev/md1p1", "/dev/sda1", 1), false},
		{"different slot device", strings.Replace(native, "/dev/md1p1", "/dev/md2p1", 1), false},
		{"hidden array mount", native + "22 20 8:1 / /mnt/disk1 rw - xfs /dev/sda1 rw\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mounts, reason := parseMountTable([]byte(root + tc.mount))
			if reason != "" || omittedMountedArraySlot(nil, mounts) != tc.conflict {
				t.Fatalf("unexpected array census validation: %+v, %s", mounts, reason)
			}
		})
	}
}

func TestStorageInventoryAndShareLocationsSupportUnraidPoolPunctuation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		recognized bool
	}{
		{"cache.fast", true},
		{"cache~fast", true},
		{"fast..cache", true},
		{"cache.", false},
		{"cache+fast", false},
		{"../cache", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := tc.name
			disks := "[\"" + name + "\"]\nname=\"" + name + "\"\ntype=\"Cache\"\ndevice=\"sda\"\nfsType=\"xfs\"\nfsStatus=\"Mounted\"\n"
			shares := "[\"appdata\"]\nname=\"appdata\"\ncachePool=\"" + name + "\"\nuseCache=\"only\"\n"
			mounts := "20 1 0:1 / / rw - rootfs rootfs rw\n21 20 8:17 / /mnt/" + name +
				" rw - xfs /dev/sda1 rw\n22 20 0:30 / /mnt/user rw - fuse.shfs shfs rw\n"
			paths := []model.Node{{ID: "direct", Kind: "storage_path", Name: "/mnt/" + name + "/appdata/fixture"},
				{ID: "share-path", Kind: "storage_path", Name: "/mnt/user/appdata/fixture"}}
			g, err := collectStorage(context.Background(), paths, fixtureStorageReader(disks, shares, mounts),
				func(string) (fs.FileInfo, error) { return simpleStorageInfo{mode: fs.ModeDir}, nil },
				nil, func(string) (string, error) { return name, nil })
			if err != nil {
				t.Fatal(err)
			}
			poolID := model.StableID("pool", name)
			verified := slices.ContainsFunc(g.Edges, func(e model.Edge) bool { return e.From == "direct" && e.To == poolID && e.Confidence == "observed" })
			shareBacked := slices.ContainsFunc(g.Edges, func(e model.Edge) bool {
				return e.From == "share-path" && e.To == poolID && e.Confidence == "inferred"
			})
			policy := slices.ContainsFunc(g.Nodes, func(n model.Node) bool {
				return n.Kind == "share" && n.Attributes["storage_primary"] == name
			})
			complete := slices.ContainsFunc(g.Coverage, func(row model.Coverage) bool {
				return row.Source == "unraid-storage" && row.Status == "complete"
			})
			if verified != tc.recognized || shareBacked != tc.recognized || policy != tc.recognized || complete != tc.recognized {
				t.Fatalf("pool path, share location, policy, or inventory status diverged: %+v", g)
			}
		})
	}
}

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

const storageTestExclusiveShares = `["appdata"]
name="appdata"
cachePool="cache_apps"
cachePool2=""
useCache="only"
exclusive="yes"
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
		{"/mnt/cache_apps/remote/appdata", "unresolved", "", "", model.StorageExternalMount},
		{"/mnt/cache_data/alien/appdata", "unresolved", "", "", model.StorageExternalMount},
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
	g, err := collectStorage(context.Background(), paths, read, probe, nil, nil)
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

func TestCollectStorageChecksExclusiveShareBacking(t *testing.T) {
	const share = "/mnt/user/appdata"
	const requested = share + "/plex/cache"
	const target = "/mnt/cache_apps/appdata"
	const userMount = "27 20 0:40 / /mnt/user rw,nosuid,nodev - fuse.shfs shfs rw,user_id=0,group_id=0\n"
	for _, tc := range []struct {
		name, path, shares, mount, link, extraSymlink, reason string
		linkErr                                               error
		readsLink, checksTarget, verified                     bool
		withoutKnownRoot                                      bool
	}{
		{name: "exclusive share with proven direct path", readsLink: true, checksTarget: true, verified: true},
		{name: "ordinary share", shares: storageTestShares, reason: model.StorageLocationUnreadable},
		{name: "exclusive status but ordinary directory", readsLink: true, linkErr: fs.ErrInvalid, reason: model.StorageExclusiveAliasUnverified},
		{name: "deprecated user0 view", path: "/mnt/user0/appdata/plex/cache", reason: model.StorageArrayOnlyShareView},
		{name: "link names a different share", link: "/mnt/cache_apps/another", readsLink: true, reason: model.StorageExclusiveAliasUnverified},
		{name: "link points outside managed pools", link: "/mnt/foreign/appdata", readsLink: true, reason: model.StorageExclusiveAliasUnverified},
		{name: "link points to an array disk", link: "/mnt/disk1/appdata", readsLink: true, reason: model.StorageExclusiveAliasUnverified},
		{name: "link uses relative traversal", link: "../../cache_apps/appdata", readsLink: true, reason: model.StorageExclusiveAliasUnverified},
		{name: "suffix contains another symlink", extraSymlink: target + "/plex", readsLink: true, checksTarget: true, reason: model.StorageSymlink},
		{name: "user share mount point is itself a symlink", extraSymlink: "/mnt/user", reason: model.StorageSymlink},
		{name: "untrusted user share mount", mount: "27 20 0:40 / /mnt/user rw - tmpfs none rw\n", reason: model.StorageMountScopeUncertain},
		{name: "untrusted shfs source", mount: "27 20 0:40 / /mnt/user rw - fuse.shfs unknown rw\n", reason: model.StorageMountScopeUncertain},
		{name: "shadowed user share mount", mount: userMount + "28 27 0:41 / /mnt/user rw - tmpfs none rw\n", reason: model.StorageMountScopeUncertain},
		{name: "shadowed path below the user share mount", mount: userMount + "28 27 0:41 / /mnt/user/appdata/plex rw - tmpfs none rw\n", reason: model.StorageMountScopeUncertain},
		{name: "duplicate namespace root", mount: userMount + "28 20 0:41 / / rw - tmpfs none rw\n", reason: model.StorageMountScopeUncertain},
		{name: "missing namespace root", withoutKnownRoot: true, reason: model.StorageMountNotFound},
		{name: "uncertain namespace root", mount: userMount + "28 20 0:41 /retired//deleted / rw - tmpfs none rw\n", withoutKnownRoot: true, reason: model.StorageMountScopeUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, shares, mount, link := tc.path, tc.shares, tc.mount, tc.link
			if path == "" {
				path = requested
			}
			if shares == "" {
				shares = storageTestExclusiveShares
			}
			if mount == "" {
				mount = userMount
			}
			if link == "" {
				link = target
			}
			baseMounts := storageTestMounts
			if tc.withoutKnownRoot {
				_, baseMounts, _ = strings.Cut(baseMounts, "\n")
			}
			const pathID = "exclusive-path"
			checked := map[string]bool{}
			linkRead := false
			probe := func(name string) (fs.FileInfo, error) {
				checked[name] = true
				switch name {
				case "/mnt", "/mnt/user", "/mnt/cache_apps", target, target + "/plex", target + "/plex/cache":
					if strings.HasPrefix(name, "/mnt/cache_apps") && !tc.checksTarget {
						t.Fatalf("probed a direct path without a matching share alias: %s", name)
					}
					if tc.extraSymlink == name {
						return simpleStorageInfo{mode: fs.ModeSymlink}, nil
					}
					return simpleStorageInfo{mode: fs.ModeDir}, nil
				default:
					t.Fatalf("unexpected path metadata probe: %s", name)
					return nil, fs.ErrPermission
				}
			}
			readLink := func(name string) (string, error) {
				if !tc.readsLink || name != share || !checked["/mnt"] || !checked["/mnt/user"] {
					t.Fatalf("read an unverified share alias: %s", name)
				}
				linkRead = true
				return link, tc.linkErr
			}
			input := []model.Node{{ID: pathID, Kind: "storage_path", Name: path, Attributes: map[string]string{
				model.StorageShareBackingReasonAttribute: model.StorageMultipleLocations,
			}}}
			g, err := collectStorage(context.Background(), input, fixtureStorageReader(storageTestDisks, shares, baseMounts+mount), probe, readLink, nil)
			if err != nil {
				t.Fatal(err)
			}
			if linkRead != tc.readsLink || checked[target] != tc.checksTarget ||
				(tc.verified && !checked[target+"/plex/cache"]) {
				t.Fatalf("unexpected probe coverage: link=%t, paths=%v", linkRead, checked)
			}
			if virtualWarning := slices.Contains(g.Warnings, model.VirtualShareBackingWarning); virtualWarning == tc.verified {
				t.Fatalf("unexpected virtual backing warning for resolution: %t", virtualWarning)
			}
			resolution := "virtual_share"
			wantEdges := map[string]string{"within_share": model.StableID("share", "appdata")}
			wantSources := map[string]string{
				"within_share": "Unraid user share path",
				"hosted_on":    "Unraid exclusive share and kernel mount table",
			}
			if tc.verified {
				resolution = "verified"
				wantEdges["hosted_on"] = model.StableID("pool", "cache_apps")
			}
			foundPath := false
			for _, node := range g.Nodes {
				if node.ID == pathID {
					foundPath = true
					if node.Attributes["storage_resolution"] != resolution || node.Attributes[model.StorageUnresolvedReasonAttribute] != "" ||
						node.Attributes[model.StorageShareBackingReasonAttribute] != tc.reason {
						t.Fatalf("unexpected configured path metadata: %+v", node)
					}
					break
				}
			}
			if !foundPath {
				t.Fatal("configured path was omitted from the graph")
			}
			for _, edge := range g.Edges {
				if edge.From != pathID || wantEdges[edge.Relation] != edge.To || edge.Confidence != "observed" ||
					len(edge.Evidence) != 1 || edge.Evidence[0].Source != wantSources[edge.Relation] || edge.Evidence[0].ObservedAt == "" {
					t.Fatalf("unexpected dependency evidence: %+v", edge)
				}
				delete(wantEdges, edge.Relation)
			}
			if len(wantEdges) != 0 {
				t.Fatalf("missing dependency evidence: %+v", wantEdges)
			}
		})
	}
}

func TestCollectStorageInfersSingleShareEntryLocation(t *testing.T) {
	const requested = "/mnt/user/appdata/fixture"
	const stockMount = "27 20 0:40 / /mnt/user rw,nosuid,nodev - fuse.shfs shfs rw,user_id=0,group_id=0\n"
	const rawUnknown = "synthetic-private-location"
	for _, tc := range []struct {
		name, raw, path, volume, mount, symlink, failedProbe string
		reason                                               string
		locateErr, probeErr                                  error
		logicalMode, physicalMode                            fs.FileMode
		exclusive, readsLocation, probesDirect               bool
		inferred                                             bool
	}{
		{name: "one known pool for a directory", raw: "cache_apps", logicalMode: fs.ModeDir, physicalMode: fs.ModeDir, readsLocation: true, probesDirect: true, inferred: true},
		{name: "one known disk for a file", raw: "disk1", volume: "disk1", readsLocation: true, probesDirect: true, inferred: true},
		{name: "one verified volume and one unknown candidate", raw: "cache_apps,unknown", readsLocation: true, probesDirect: true, inferred: true, reason: model.StorageMultipleLocations},
		{name: "empty location", readsLocation: true, reason: model.StorageLocationMissing},
		{name: "location attribute absent", locateErr: errShareLocationMissing, readsLocation: true, reason: model.StorageLocationMissing},
		{name: "read failure", raw: "cache_apps", locateErr: errors.New("synthetic-private-location-error"), readsLocation: true, reason: model.StorageLocationUnreadable},
		{name: "unknown volume", raw: rawUnknown, readsLocation: true, reason: model.StorageLocationUnknown},
		{name: "name with known disk prefix", raw: "disk10", readsLocation: true, reason: model.StorageLocationUnknown},
		{name: "partial name of a known pool", raw: "cache_app", readsLocation: true, reason: model.StorageLocationUnknown},
		{name: "space before the name", raw: " cache_apps", readsLocation: true, reason: model.StorageLocationInvalid},
		{name: "newline after the name", raw: "cache_apps\n", readsLocation: true, reason: model.StorageLocationInvalid},
		{name: "null byte after the name", raw: "cache_apps\x00", readsLocation: true, reason: model.StorageLocationInvalid},
		{name: "trailing delimiter", raw: "cache_apps,", readsLocation: true, reason: model.StorageLocationInvalid},
		{name: "logical entry missing", failedProbe: requested, probeErr: fs.ErrNotExist, reason: model.StoragePathMissing},
		{name: "logical path metadata unavailable", failedProbe: requested, probeErr: fs.ErrPermission, reason: model.StoragePathMetadataUnavailable},
		{name: "logical ancestor is a symlink", raw: "cache_apps", symlink: "/mnt/user/appdata", reason: model.StorageSymlink},
		{name: "logical entry is a symlink", raw: "cache_apps", symlink: requested, reason: model.StorageSymlink},
		{name: "physical entry is a symlink", raw: "cache_apps", symlink: "/mnt/cache_apps/appdata/fixture", readsLocation: true, probesDirect: true, reason: model.StorageSymlink},
		{name: "physical entry missing", raw: "cache_apps", failedProbe: "/mnt/cache_apps/appdata/fixture", probeErr: fs.ErrNotExist, readsLocation: true, probesDirect: true, reason: model.StorageBackingPathMissing},
		{name: "entry types differ", raw: "cache_apps", logicalMode: fs.ModeDir, readsLocation: true, probesDirect: true, reason: model.StorageBackingPathTypeMismatch},
		{name: "logical entry is a special file", raw: "cache_apps", logicalMode: fs.ModeDevice, reason: model.StorageUnsupportedEntryType},
		{name: "user share filesystem is untrusted", raw: "cache_apps", mount: "27 20 0:40 / /mnt/user rw - tmpfs none rw\n", reason: model.StorageMountScopeUncertain},
		{name: "user share child mount is shadowed", raw: "cache_apps", mount: stockMount + "28 27 0:41 / /mnt/user/appdata rw - tmpfs none rw\n", reason: model.StorageMountScopeUncertain},
		{name: "physical mount is shadowed", raw: "cache_apps", mount: stockMount + "28 21 0:41 / /mnt/cache_apps rw - tmpfs none rw\n", readsLocation: true, reason: model.StorageMountScopeUncertain},
		{name: "deprecated user0 view", raw: "cache_apps", path: "/mnt/user0/appdata/fixture", mount: stockMount + "28 20 0:41 / /mnt/user0 rw - fuse.shfs shfs rw\n", reason: model.StorageArrayOnlyShareView},
		{name: "exclusive share has no ordinary fallback", raw: "cache_apps", exclusive: true, reason: model.StorageExclusiveAliasUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, volume, mount := tc.path, tc.volume, tc.mount
			if path == "" {
				path = requested
			}
			if volume == "" {
				volume = "cache_apps"
			}
			if mount == "" {
				mount = stockMount
			}
			shares := storageTestShares
			if tc.exclusive {
				shares = storageTestExclusiveShares
			}
			directRoot := "/mnt/" + volume
			directShare := directRoot + "/appdata"
			direct := directShare + "/fixture"
			checked := map[string]bool{}
			probe := func(name string) (fs.FileInfo, error) {
				checked[name] = true
				var mode fs.FileMode
				switch name {
				case "/mnt", "/mnt/user", "/mnt/user/appdata":
					mode = fs.ModeDir
				case path:
					mode = tc.logicalMode
				case directRoot, directShare, direct:
					if !tc.probesDirect {
						t.Fatalf("probed an unverified backing path: %s", name)
					}
					if name == direct {
						mode = tc.physicalMode
					} else {
						mode = fs.ModeDir
					}
				default:
					t.Fatalf("unexpected metadata probe: %s", name)
					return nil, fs.ErrPermission
				}
				if name == tc.symlink {
					mode = fs.ModeSymlink
				}
				if name == tc.failedProbe {
					return nil, tc.probeErr
				}
				return simpleStorageInfo{mode: mode}, nil
			}
			reads := 0
			readLocations := func(name string) (string, error) {
				if !tc.readsLocation || name != requested || !checked["/mnt"] || !checked["/mnt/user"] ||
					!checked["/mnt/user/appdata"] || !checked[requested] {
					t.Fatalf("read locations for an unverified logical path: %s", name)
				}
				reads++
				return tc.raw, tc.locateErr
			}
			aliasRead := false
			readLink := func(name string) (string, error) {
				if !tc.exclusive || name != "/mnt/user/appdata" {
					t.Fatalf("attempted to follow an ordinary share link: %s", name)
				}
				aliasRead = true
				return "", fs.ErrPermission
			}
			const pathID = "share-entry"
			input := []model.Node{{ID: pathID, Kind: "storage_path", Name: path, Attributes: map[string]string{
				model.StorageShareBackingReasonAttribute: model.StorageLocationUnknown,
				model.StorageUnresolvedReasonAttribute:   model.StorageMountBackingMismatch,
			}}}
			g, err := collectStorage(context.Background(), input, fixtureStorageReader(storageTestDisks, shares, storageTestMounts+mount), probe, readLink, readLocations)
			if err != nil {
				t.Fatal(err)
			}
			if (reads > 0) != tc.readsLocation || checked[direct] != tc.probesDirect {
				t.Fatalf("unexpected location/backing checks: locations=%d, paths=%v", reads, checked)
			}
			if aliasRead != tc.exclusive {
				t.Fatalf("unexpected exclusive alias check: %t", aliasRead)
			}
			if !slices.Contains(g.Warnings, model.VirtualShareBackingWarning) {
				t.Fatal("entry placement removed virtual share uncertainty")
			}
			foundPath := false
			for _, node := range g.Nodes {
				if node.ID == pathID {
					foundPath = true
					if node.Attributes["storage_resolution"] != "virtual_share" || node.Attributes[model.StorageUnresolvedReasonAttribute] != "" ||
						node.Attributes[model.StorageShareBackingReasonAttribute] != tc.reason {
						t.Fatalf("unexpected logical path metadata: %+v", node)
					}
				}
			}
			if !foundPath {
				t.Fatal("configured share path was omitted from the graph")
			}
			wantEdges := map[string]model.Edge{
				"within_share": {To: model.StableID("share", "appdata"), Confidence: "observed", Evidence: []model.Evidence{{Source: "Unraid user share path"}}},
			}
			if tc.inferred {
				kind := "pool"
				if volume == "disk1" {
					kind = "disk"
				}
				wantEdges["hosted_on"] = model.Edge{To: model.StableID(kind, volume), Confidence: "inferred", Evidence: []model.Evidence{{Source: "Unraid share entry location and kernel mount table"}}}
			}
			for _, edge := range g.Edges {
				expected, ok := wantEdges[edge.Relation]
				if !ok || edge.From != pathID || edge.To != expected.To || edge.Confidence != expected.Confidence ||
					len(edge.Evidence) != 1 || edge.Evidence[0].Source != expected.Evidence[0].Source || edge.Evidence[0].ObservedAt == "" {
					t.Fatalf("unexpected share location evidence: %+v", edge)
				}
				delete(wantEdges, edge.Relation)
			}
			if len(wantEdges) != 0 {
				t.Fatalf("missing share location evidence: %+v", wantEdges)
			}
			if tc.raw == rawUnknown || tc.reason == model.StorageLocationUnreadable {
				data, err := json.Marshal(g)
				if err != nil || strings.Contains(string(data), rawUnknown) {
					t.Fatalf("unexpected private location data in graph (marshal error: %v)", err)
				}
			}
		})
	}
}

func TestCollectStorageDisplaysMultipleCandidateBackings(t *testing.T) {
	const name = "/mnt/user/appdata/workload"
	read := fixtureStorageReader(storageTestDisks, storageTestShares,
		storageTestMounts+"27 20 0:40 / /mnt/user rw - fuse.shfs shfs rw\n")
	probe := func(name string) (fs.FileInfo, error) {
		if strings.HasPrefix(name, "/mnt/offline") {
			t.Fatalf("unexpected probe of unmounted pool: %s", name)
		}
		return simpleStorageInfo{mode: fs.ModeDir}, nil
	}
	locations := func(string) (string, error) { return "cache_apps,cache_data,offline,cache_apps", nil }
	graph, err := collectStorage(context.Background(), []model.Node{{ID: "path", Kind: "storage_path", Name: name}}, read, probe, nil, locations)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, edge := range graph.Edges {
		if edge.Relation == "hosted_on" {
			if edge.Confidence != "inferred" {
				t.Fatalf("share backing provision overstated: %+v", edge)
			}
			found[edge.To] = true
		}
	}
	if len(found) != 2 || !found[model.StableID("pool", "cache_apps")] || !found[model.StableID("pool", "cache_data")] {
		t.Fatalf("incorrect share backing: %v", found)
	}
	for _, node := range graph.Nodes {
		if node.ID == "path" && (node.Attributes["storage_resolution"] != "virtual_share" ||
			node.Attributes["storage_backing_reported"] != "3" || node.Attributes["storage_backing_candidates"] != "2") {
			t.Fatalf("lost reported or verified candidate counts: %+v", node)
		}
		if node.Kind == "share" && (node.Attributes["storage_primary"] != "cache_apps" ||
			node.Attributes["storage_secondary"] != "cache_data" || node.Attributes["storage_mover"] != "secondary_to_primary") {
			t.Fatalf("lost share policy: %+v", node)
		}
	}
}

func TestCollectStorageResolvesBoundedAliasesAndDistinguishesExternalMounts(t *testing.T) {
	read := fixtureStorageReader(storageTestDisks, storageTestShares, storageTestMounts+
		"27 20 0:40 / /mnt/remotes/example rw - nfs4 private-host:/private rw\n"+
		"28 20 8:81 / /mnt/disks/example rw - ext4 /dev/sdf1 rw\n")
	probe := func(name string) (fs.FileInfo, error) {
		switch name {
		case "/mnt/cache_apps/link", "/mnt/cache_apps/bad", "/mnt/cache_apps/cycle":
			return simpleStorageInfo{mode: fs.ModeSymlink}, nil
		case "/mnt/cache_data/example/missing":
			return nil, fs.ErrNotExist
		}
		if strings.HasPrefix(name, "/mnt/remotes") || strings.HasPrefix(name, "/mnt/disks") {
			t.Fatalf("probed an external filesystem: %s", name)
		}
		return simpleStorageInfo{mode: fs.ModeDir}, nil
	}
	readLink := func(name string) (string, error) {
		switch name {
		case "/mnt/cache_apps/link":
			return "../cache_data/example", nil
		case "/mnt/cache_apps/bad":
			return "../remotes/example", nil
		case "/mnt/cache_apps/cycle":
			return "/mnt/cache_apps/cycle", nil
		}
		t.Fatalf("unexpected symlink read: %s", name)
		return "", fs.ErrNotExist
	}
	cases := []struct {
		name, path, state, key, value string
	}{
		{"alias", "/mnt/cache_apps/link/data", "verified", "storage_resolved_path", "/mnt/cache_data/example/data"},
		{"missing", "/mnt/cache_apps/link/missing/leaf", "missing", "storage_existing_parent", "/mnt/cache_data/example"},
		{"external-alias", "/mnt/cache_apps/bad/leaf", "unresolved", model.StorageUnresolvedReasonAttribute, model.StorageSymlink},
		{"cycle", "/mnt/cache_apps/cycle/leaf", "unresolved", model.StorageUnresolvedReasonAttribute, model.StorageSymlink},
		{"nfs", "/mnt/remotes/example/data", "unresolved", "storage_mount_kind", "nfs"},
		{"external-local", "/mnt/disks/example/data", "unresolved", "storage_mount_kind", "local"},
	}
	var paths []model.Node
	for _, tc := range cases {
		paths = append(paths, model.Node{ID: tc.name, Name: tc.path, Kind: "storage_path"})
	}
	g, err := collectStorage(context.Background(), paths, read, probe, readLink, nil)
	if err != nil {
		t.Fatal(err)
	}
	nodes := make(map[string]model.Node)
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	for _, tc := range cases {
		n := nodes[tc.name]
		if n.Attributes["storage_resolution"] != tc.state || n.Attributes[tc.key] != tc.value {
			t.Errorf("%s got unexpected storage evidence: %+v", tc.name, n)
		}
	}
	if nodes["missing"].Attributes["storage_missing_suffix"] != "missing/leaf" || len(g.Edges) != 1 ||
		g.Edges[0].From != "alias" || g.Edges[0].To != model.StableID("pool", "cache_data") {
		t.Fatalf("unexpected alias relationships: %+v", g.Edges)
	}
	data, err := json.Marshal(g)
	if err != nil || strings.Contains(string(data), "private-host") {
		t.Fatal("captured a private mount source")
	}
}

func TestCollectStorageKeepsUserShareRootsVirtual(t *testing.T) {
	paths := []model.Node{
		{ID: "user-root", Kind: "storage_path", Name: "/mnt/user"},
		{ID: "user0-root", Kind: "storage_path", Name: "/mnt/user0"},
	}
	g, err := collectStorage(context.Background(), paths, fixtureStorageReader(storageTestDisks, storageTestExclusiveShares, storageTestMounts),
		func(name string) (fs.FileInfo, error) {
			t.Fatalf("probed a virtual share root: %s", name)
			return nil, fs.ErrPermission
		}, func(name string) (string, error) {
			t.Fatalf("read a link for a virtual share root: %s", name)
			return "", fs.ErrPermission
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Edges) != 0 {
		t.Fatalf("virtual share roots created dependencies: %+v", g.Edges)
	}
	roots := 0
	for _, node := range g.Nodes {
		if node.Kind == "storage_path" {
			roots++
			if node.Attributes["storage_resolution"] != "virtual_share" || node.Attributes[model.StorageUnresolvedReasonAttribute] != "" ||
				node.Attributes[model.StorageShareBackingReasonAttribute] != model.StorageAggregateShareView {
				t.Fatalf("expected virtual share root metadata: %+v", node)
			}
		}
		if node.Kind == "share" && node.Name != "appdata" {
			t.Fatalf("fabricated a share from a root: %+v", node)
		}
	}
	if roots != len(paths) {
		t.Fatalf("expected %d virtual share roots, got %d", len(paths), roots)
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
		{"matching encrypted EXT4 array slot", "luks:ext4", "/dev/mapper/md1p1", true},
		{"encrypted EXT4 with raw source", "luks:ext4", "/dev/md1p1", false},
		{"encrypted EXT4 mapper from different slot", "luks:ext4", "/dev/mapper/md2p1", false},
		{"matching unencrypted EXT4 array slot", "ext4", "/dev/md1p1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disks := strings.Replace(storageTestDisks, `fsType="xfs"`, `fsType="`+tc.filesystem+`"`, 1)
			mounts := strings.Replace(storageTestMounts, "xfs /dev/md1p1", strings.TrimPrefix(tc.filesystem, "luks:")+" "+tc.source, 1)
			g, err := collectStorage(context.Background(), []model.Node{path}, fixtureStorageReader(disks, storageTestShares, mounts), func(string) (fs.FileInfo, error) {
				if !tc.verified {
					t.Error("probed a path on an unverified device")
				}
				return simpleStorageInfo{mode: fs.ModeDir}, nil
			}, nil, nil)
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
			result := storagePath("/mnt/disk1/appdata", tc.volumes, tc.inventoryComplete, nil, tc.mounts, storagePathReaders{stat: func(string, string) (fs.FileInfo, error) {
				t.Fatal("probed a path without physical mount evidence")
				return nil, fs.ErrPermission
			}})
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
			}, nil, nil)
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
	}, nil, nil)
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
		{name: "deleted bind root outside storage", mounts: storageTestMounts + "30 21 0:37 /retired//deleted /run/fixture rw - tmpfs none rw\n", status: "partial", reason: "storage_backing_unresolved", physical: true},
		{name: "namespace-relative cgroup root outside storage", mounts: "30 21 0:37 /.. /sys/fs/cgroup rw - cgroup2 cgroup2 rw\n" + storageTestMounts, status: "partial", reason: "storage_backing_unresolved", physical: true},
		{name: "deleted bind root at storage ancestor", mounts: storageTestMounts + "30 21 0:37 /retired//deleted /mnt rw - tmpfs none rw\n", status: "partial", reason: "mountinfo_partial"},
		{name: "namespace-relative root at expected volume", mounts: strings.Replace(storageTestMounts, " / /mnt/cache_apps ", " /.. /mnt/cache_apps ", 1), status: "partial", reason: "mountinfo_partial"},
		{name: "only deleted bind roots", mounts: "30 21 0:37 /retired//deleted /run/fixture rw - tmpfs none rw\n", status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "undecodable prefix", mounts: storageTestMounts + "bad ID 0:37 / /mnt/elsewhere rw - cifs none rw", status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "undecodable mount point", mounts: storageTestMounts + begin + `/mnt/cache_apps\999 rw - cifs none rw`, status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "noncanonical mount point", mounts: storageTestMounts + begin + "/mnt/cache_apps/../other rw - cifs none rw", status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "all malformed", mounts: begin + "/mnt/other rw - cifs " + openMarker, status: "unavailable", reason: "mountinfo_parse_failed"},
		{name: "long row outside storage", mounts: begin + "/run/other" + longOptions + "\n" + storageTestMounts, status: "partial", reason: "storage_backing_unresolved", physical: true},
		{name: "long unaffected storage row", mounts: begin + "/mnt/other" + longOptions + "\n" + storageTestMounts, status: "partial", reason: "mountinfo_line_too_long", physical: true},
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
			}, nil, nil)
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
		}, nil, nil)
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
