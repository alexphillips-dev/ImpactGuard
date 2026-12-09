package collector

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestEncryptedBtrfsPoolJoinsMountedDeviceEvidenceToConfiguredSlots(t *testing.T) {
	const disks = `["cache.fast"]
name="cache.fast"
type="Cache"
device="nvme0n1"
fsType="luks:btrfs"
fsStatus="Mounted"
spundown="0"
["cache.fast2"]
name="cache.fast2"
type="Cache"
device="nvme1n1"
spundown="0"`
	const mounts = "20 1 0:1 / / rw - rootfs rootfs rw\n21 20 0:24 / /mnt/cache.fast rw - btrfs /dev/mapper/pool-member rw\n"
	path := model.Node{ID: "bound", Kind: "storage_path", Name: "/mnt/cache.fast/appdata/fixture"}
	pool := model.StableID("pool", "cache.fast")
	for _, tc := range []struct {
		name, diskInfo, mountInfo string
		partitions                []string
		unverified, degraded      bool
		probed, verified          bool
	}{
		{name: "known mount and mapped members", partitions: []string{"/dev/nvme0n1p1", "/dev/nvme1n1p1"}, probed: true, verified: true},
		{name: "one missing member", partitions: []string{"/dev/nvme0n1p1"}, degraded: true, probed: true, verified: true},
		{name: "unreadable mapper identity", probed: true},
		{name: "wrong configured slot", partitions: []string{"/dev/nvme0n1p1", "/dev/nvme2n1p1"}, probed: true},
		{name: "ambiguous mapper slots", partitions: []string{"/dev/nvme0n1p1", "/dev/nvme0n1p1"}, probed: true},
		{name: "membership replacement in progress", partitions: []string{"/dev/nvme0n1p1", "/dev/nvme1n1p1"}, unverified: true, probed: true},
		{name: "foreign nested mount", mountInfo: strings.Replace(mounts, " / /mnt/cache.fast ", " /subvol /mnt/cache.fast ", 1)},
		{name: "parked disk", diskInfo: strings.Replace(disks, `spundown="0"`, `spundown="1"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diskInfo, mountInfo := tc.diskInfo, tc.mountInfo
			if diskInfo == "" {
				diskInfo = disks
			}
			if mountInfo == "" {
				mountInfo = mounts
			}
			fsid := [16]byte{3}
			probes := 0
			health := storageHealthReaders{
				btrfs: func(_ context.Context, path, id string) (poolTopology, bool) {
					probes++
					if path != "/mnt/cache.fast" || id != "21" {
						t.Fatalf("probe escaped selected mount: %q %q", path, id)
					}
					topology := poolTopology{fsid: fsid, health: "healthy", profile: "raid1", expected: 2, membershipUnverified: tc.unverified,
						members: []poolMember{
							{device: "/dev/mapper/pool-member", health: "healthy", outcome: "available"},
							{device: "/dev/dm-1", health: "healthy", outcome: "available"},
						}, faultGroups: []poolFaultGroup{{toleratedLosses: 1, exact: true}}}
					if tc.degraded {
						topology.health = "degraded"
						topology.members = []poolMember{{device: "/dev/mapper/pool-member", health: "unknown"}}
						topology.faultGroups = nil
					}
					return topology, true
				},
				btrfsPartitions: func(_ context.Context, actual [16]byte, mount storageMount, members []poolMember) ([]string, bool) {
					if actual != fsid || mount.source != "/dev/mapper/pool-member" || mount.device != "0:24" ||
						len(members) != 2 && !(tc.degraded && len(members) == 1) {
						t.Fatalf("incorrect mount and topology identity: %v, %+v, %+v", actual, mount, members)
					}
					return tc.partitions, len(tc.partitions) != 0
				},
			}
			stat := fixtureStoragePaths(func(string) (fs.FileInfo, error) { return simpleStorageInfo{mode: fs.ModeDir}, nil }, nil, nil)
			graph, err := collectStorageWithReaders(context.Background(), []model.Node{path}, fixtureStorageReader(diskInfo, "", mountInfo),
				stat, storageFileReaders{}, health)
			if err != nil || (probes == 1) != tc.probed || probes > 1 {
				t.Fatalf("unexpected probe result: %d, %v", probes, err)
			}
			pathVerified := slices.ContainsFunc(graph.Edges, func(e model.Edge) bool {
				return e.From == path.ID && e.To == pool && e.Relation == "hosted_on" && e.Confidence == "observed"
			})
			if pathVerified != tc.verified {
				t.Fatalf("unexpected physical path evidence: %+v", graph.Edges)
			}
			var matchedMembers int
			for _, edge := range graph.Edges {
				if edge.From == pool && edge.Relation == "pool_member" {
					matchedMembers++
				}
			}
			if tc.verified && matchedMembers != len(tc.partitions) || !tc.verified && matchedMembers != 0 {
				t.Fatalf("unexpected pool topology membership: %+v", graph.Edges)
			}
			for _, node := range graph.Nodes {
				if node.ID != pool {
					continue
				}
				if (node.Attributes["storage_topology_observed_at"] == graph.CollectedAt) != tc.verified {
					t.Fatalf("wrong pool health observation: %+v", node)
				}
				if tc.degraded && (node.Attributes["storage_health"] != "degraded" ||
					node.Attributes[model.PoolMembershipObservedAtAttribute] != "" || node.Attributes[model.StoragePoolFaultModelAttribute] != "") {
					t.Fatalf("degraded pool must report its observed health without a complete membership model: %+v", node)
				}
			}
		})
	}
}
