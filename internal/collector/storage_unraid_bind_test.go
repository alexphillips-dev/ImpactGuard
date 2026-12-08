package collector

import (
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestCollectStorageHandlesStockUnraidMountPropagationBind(t *testing.T) {
	const root = "20 1 0:1 / / rw - rootfs rootfs rw\n"
	const bind = "21 20 0:1 /mnt /mnt rw shared:1 - rootfs rootfs rw\n"
	const pool = "22 21 8:17 / /mnt/cache_apps rw shared:2 - btrfs /dev/sdc1 rw\n"
	const disk = "23 21 9:1 / /mnt/disk1 rw shared:3 - xfs /dev/md1p1 rw\n"
	const shfs = "24 21 0:40 / /mnt/user rw,nosuid,nodev,noatime shared:4 - fuse.shfs shfs rw,user_id=0,group_id=0,default_permissions,allow_other\n"
	const unrelated = "25 20 0:38 /.. /sys/fs/cgroup rw - cgroup2 cgroup2 rw\n"
	const sharePath = "/mnt/user/appdata/fixture"
	const poolPath = "/mnt/cache_apps/appdata/fixture"
	const diskPath = "/mnt/disk1/media"
	base := root + bind + pool + disk + shfs
	paths := []model.Node{
		{ID: "share-path", Kind: "storage_path", Name: sharePath},
		{ID: "pool-path", Kind: "storage_path", Name: poolPath},
		{ID: "disk-path", Kind: "storage_path", Name: diskPath},
	}
	for _, test := range []struct {
		name, mounts                                 string
		readLocation, inferred, poolProof, diskProof bool
	}{
		{name: "stock shared self bind", mounts: base, readLocation: true, inferred: true, poolProof: true, diskProof: true},
		{name: "unrelated namespace relative mount root", mounts: base + unrelated, readLocation: true, inferred: true, poolProof: true, diskProof: true},
		{name: "unrelated filesystem at mnt", mounts: strings.Replace(base, bind, "21 20 0:2 / /mnt rw - tmpfs tmpfs rw\n", 1)},
		{name: "different mnt bind root", mounts: strings.Replace(base, " /mnt /mnt ", " /other /mnt ", 1)},
		{name: "different mnt device", mounts: strings.Replace(base, "21 20 0:1", "21 20 0:2", 1)},
		{name: "different mnt filesystem", mounts: strings.Replace(base, " - rootfs rootfs rw\n"+pool, " - tmpfs rootfs rw\n"+pool, 1)},
		{name: "different mnt source", mounts: strings.Replace(base, " - rootfs rootfs rw\n"+pool, " - rootfs other rw\n"+pool, 1)},
		{name: "different mnt parent", mounts: strings.Replace(base, "21 20 0:1", "21 19 0:1", 1)},
		{name: "two mnt mounts", mounts: base + "26 21 0:1 /mnt /mnt rw - rootfs rootfs rw\n"},
		{name: "namespace root is a subdirectory", mounts: strings.Replace(base, "0:1 / /", "0:1 /chroot /", 1)},
		{name: "user mount hidden under mnt bind", mounts: strings.Replace(base, "24 21 0:40", "24 20 0:40", 1), poolProof: true, diskProof: true},
		{name: "pool mount hidden under mnt bind", mounts: strings.Replace(base, "22 21 8:17", "22 20 8:17", 1), readLocation: true, diskProof: true},
		{name: "disk mount hidden under mnt bind", mounts: strings.Replace(base, "23 21 9:1", "23 20 9:1", 1), readLocation: true, inferred: true, poolProof: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			xattrReads := 0
			graph, err := collectStorage(context.Background(), paths,
				fixtureStorageReader(storageTestDisks, storageTestShares, test.mounts),
				func(name string) (fs.FileInfo, error) {
					if name == sharePath && !test.readLocation || name == poolPath && !test.poolProof || name == diskPath && !test.diskProof {
						t.Fatalf("probed a path below an unverified mount: %s", name)
					}
					return simpleStorageInfo{mode: fs.ModeDir}, nil
				}, nil, func(name string) (string, error) {
					if name != sharePath {
						t.Fatalf("read share metadata for %s", name)
					}
					xattrReads++
					return "cache_apps", nil
				})
			if err != nil {
				t.Fatal(err)
			}
			if (xattrReads == 1) != test.readLocation || xattrReads > 1 {
				t.Fatalf("unexpected SHFS xattr reads: %d", xattrReads)
			}
			checkStockUnraidPaths(t, graph, test.inferred, test.poolProof, test.diskProof)
		})
	}
}

func checkStockUnraidPaths(t *testing.T, graph model.Graph, inferred, poolProof, diskProof bool) {
	t.Helper()
	wantEdges := map[[2]string]string{{"share-path", "within_share"}: "observed"}
	wantResolutions := map[string]string{"share-path": "virtual_share", "pool-path": "unresolved", "disk-path": "unresolved"}
	if inferred {
		wantEdges[[2]string{"share-path", "hosted_on"}] = "inferred"
	}
	if poolProof {
		wantEdges[[2]string{"pool-path", "hosted_on"}] = "observed"
		wantResolutions["pool-path"] = "verified"
	}
	if diskProof {
		wantEdges[[2]string{"disk-path", "hosted_on"}] = "observed"
		wantResolutions["disk-path"] = "verified"
	}
	for _, edge := range graph.Edges {
		key := [2]string{edge.From, edge.Relation}
		if expected := wantEdges[key]; expected != edge.Confidence {
			t.Fatalf("unexpected edge confidence for %s %s: got %q, expected %q", edge.From, edge.Relation, edge.Confidence, expected)
		}
		delete(wantEdges, key)
	}
	if len(wantEdges) != 0 {
		t.Fatalf("expected edges missing: %v", wantEdges)
	}
	for _, node := range graph.Nodes {
		if expected, ok := wantResolutions[node.ID]; ok {
			if resolution := node.Attributes["storage_resolution"]; resolution != expected {
				t.Fatalf("unexpected path resolution for %s: got %q, expected %q", node.ID, resolution, expected)
			}
			delete(wantResolutions, node.ID)
		}
	}
	if len(wantResolutions) != 0 {
		t.Fatalf("expected path nodes missing: %v", wantResolutions)
	}
}
