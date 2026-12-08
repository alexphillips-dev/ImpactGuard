package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func zfsHealthFixture(state, body string) string {
	return "  pool: cache_test\n state: " + state + "\n  scan: scrub repaired 0B\nconfig:\n\n" +
		"        NAME STATE READ WRITE CKSUM\n        cache_test " + state + " 0 0 0\n" + body +
		"\nerrors: No known data errors\n"
}

const zfsMirrorBody = "          mirror-0 ONLINE 0 0 0\n            /dev/sdb1 ONLINE 0 0 0\n            /dev/sdc1 ONLINE 0 0 0"

func TestZFSStorageTopologyUsesOnlyVerifiedDataVdevs(t *testing.T) {
	tests := []struct {
		name, raw, health, profile string
		outcomes                   []string
		valid                      bool
	}{
		{"mirror", zfsHealthFixture("ONLINE", zfsMirrorBody), "healthy", "mirror", []string{"available", "available"}, true},
		{"single", zfsHealthFixture("ONLINE", "          /dev/sdb1 ONLINE 0 0 0"), "healthy", "single", []string{"unavailable"}, true},
		{"raidz1", zfsHealthFixture("ONLINE", strings.Replace(zfsMirrorBody, "mirror-0", "raidz1-0", 1)), "healthy", "raidz1", []string{"available", "available"}, true},
		{"pool has mixed vdevs", zfsHealthFixture("ONLINE", zfsMirrorBody+"\n          /dev/sdd1 ONLINE 0 0 0"), "healthy", "mixed", []string{"available", "available", "unavailable"}, true},
		{"special makes forecast conditional", zfsHealthFixture("ONLINE", zfsMirrorBody+"\n        special\n          /dev/sdd1 ONLINE 0 0 0"), "healthy", "mirror", []string{"", ""}, true},
		{"logs make forecast conditional", zfsHealthFixture("ONLINE", zfsMirrorBody+"\n        logs\n          /dev/sdd1 ONLINE 0 0 0"), "healthy", "mirror", []string{"", ""}, true},
		{"degraded", zfsHealthFixture("DEGRADED", "          mirror-0 DEGRADED 0 0 0\n            /dev/sdb1 ONLINE 0 0 0\n            135123 UNAVAIL 0 0 0  was /dev/sdc1"), "degraded", "mirror", []string{"", ""}, true},
		{"read errors", zfsHealthFixture("ONLINE", strings.Replace(zfsMirrorBody, "/dev/sdc1 ONLINE 0 0 0", "/dev/sdc1 ONLINE 1 0 0", 1)), "warning", "mirror", []string{"", ""}, true},
		{"truncated mirror", zfsHealthFixture("ONLINE", "          mirror-0 ONLINE 0 0 0\n            /dev/sdb1 ONLINE 0 0 0"), "", "", nil, false},
		{"possible historical by-id alias", zfsHealthFixture("ONLINE", strings.Replace(zfsMirrorBody, "/dev/sdb1", "/dev/disk/by-id/fixture-private", 1)), "", "", nil, false},
		{"bad counters", zfsHealthFixture("ONLINE", strings.Replace(zfsMirrorBody, "/dev/sdb1 ONLINE 0", "/dev/sdb1 ONLINE bad", 1)), "", "", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, ok := parseZFSStatus([]byte(tc.raw), "cache_test")
			var outcomes []string
			for _, member := range result.members {
				outcomes = append(outcomes, member.outcome)
			}
			if ok != tc.valid || result.health != tc.health || result.profile != tc.profile || !slices.Equal(outcomes, tc.outcomes) {
				t.Fatalf("unexpected topology: %+v, %v", result, ok)
			}
		})
	}
}

const btrfsHealthyShow = `Label: none  uuid: fixture-private-filesystem-id
	Total devices 2 FS bytes used 45056
	devid    1 size 1073741824 used 67108864 path /dev/sdb1
	devid    2 size 1073741824 used 67108864 path /dev/sdc1
`

const btrfsHealthyProfiles = `Data, RAID1: total=67108864, used=4096
System, RAID1: total=8388608, used=4096
Metadata, RAID1: total=33554432, used=4096
GlobalReserve, single: total=4194304, used=0
`

func btrfsTestCounters() string {
	var result strings.Builder
	for _, dev := range []string{"/dev/sdb1", "/dev/sdc1"} {
		for _, counter := range []string{"write_io_errs", "read_io_errs", "flush_io_errs", "corruption_errs", "generation_errs"} {
			result.WriteString("[" + dev + "]." + counter + " 0\n")
		}
	}
	return result.String()
}

func TestBtrfsStorageTopologyRequiresAllProfilesAndCurrentCounters(t *testing.T) {
	singleDevice := "Total devices 1 FS bytes used 1\n devid 1 size 1073741824 used 67108864 path /dev/sdb1\n"
	tests := []struct {
		name, show, profiles, stats, health, profile, outcome string
	}{
		{"all mirrored", btrfsHealthyShow, btrfsHealthyProfiles, btrfsTestCounters(), "healthy", "raid1", "available"},
		{"insufficient members for reported profile", btrfsHealthyShow, strings.Replace(btrfsHealthyProfiles, "Data, RAID1:", "Data, RAID10:", 1), btrfsTestCounters(), "healthy", "mixed", ""},
		{"single metadata", btrfsHealthyShow, strings.Replace(btrfsHealthyProfiles, "Metadata, RAID1", "Metadata, single", 1), btrfsTestCounters(), "healthy", "mixed", ""},
		{"missing system", btrfsHealthyShow, strings.Replace(btrfsHealthyProfiles, "System, RAID1: total=8388608, used=4096\n", "", 1), btrfsTestCounters(), "healthy", "unknown", ""},
		{"read errors", btrfsHealthyShow, btrfsHealthyProfiles, strings.Replace(btrfsTestCounters(), "read_io_errs 0", "read_io_errs 1", 1), "warning", "raid1", ""},
		{"missing array member", strings.Replace(btrfsHealthyShow, "devid    2 size 1073741824 used 67108864 path /dev/sdc1", "*** Some devices missing", 1), btrfsHealthyProfiles, "", "degraded", "raid1", ""},
		{"one device with incomplete health", singleDevice, "", "", "unknown", "unknown", "unavailable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			volume := storageVolume{filesystem: "btrfs", mountPoint: "/mnt/cache_test"}
			run := func(_ context.Context, exe string, args ...string) ([]byte, error) {
				if exe != "/sbin/btrfs" || args[len(args)-1] != volume.mountPoint {
					t.Fatalf("unexpected command: %s %v", exe, args)
				}
				switch strings.Join(args[:2], " ") {
				case "filesystem show":
					return []byte(tc.show), nil
				case "filesystem df":
					if tc.profiles == "" {
						return nil, errors.New("profiles unavailable in fixture")
					}
					return []byte(tc.profiles), nil
				case "device stats":
					return []byte(tc.stats), nil
				default:
					t.Fatal("unexpected topology command")
					return nil, errors.New("unexpected native command")
				}
			}
			result, ok := readPoolTopology(context.Background(), volume, nil, run)
			if !ok || result.health != tc.health || result.profile != tc.profile || result.members[0].outcome != tc.outcome {
				t.Fatalf("unexpected Btrfs topology: %+v", result)
			}
		})
	}
}

func TestCollectStorageNativeTopologySMARTAndParkedPools(t *testing.T) {
	disks := `["cache_test"]
name="cache_test"
type="Cache"
device="sdb"
id="fixture-private-identifier"
fsType="zfs"
fsStatus="Mounted"
spundown="0"
["cache_test2"]
name="cache_test2"
type="Cache"
device="sdc"
spundown="0"
["parked"]
name="parked"
type="Cache"
device="sdd"
fsType="btrfs"
fsStatus="Mounted"
spundown="1"
["disk1"]
name="disk1"
type="Data"
status="DISK_DSBL"
device="sda"
fsType="xfs"
fsStatus="Mounted"
["disk2"]
name="disk2"
type="Data"
status="DISK_NP_DSBL"
fsType="xfs"
fsStatus="Mounted"
["disk3"]
name="disk3"
type="Data"
status="DISK_NP_DSBL"
fsType="xfs"
fsStatus="Unmounted"
`
	mounts := `20 1 0:1 / / rw - rootfs rootfs rw
21 20 0:30 / /mnt/cache_test rw - zfs cache_test rw
25 20 9:1 / /mnt/disk1 rw - xfs /dev/md1p1 rw
26 20 9:2 / /mnt/disk2 rw - xfs /dev/md2p1 rw
27 20 8:33 / /mnt/parked rw - btrfs /dev/sdd1 rw
`
	var runCalls int
	smartCache := "Serial Number: fixture-private-serial\n" +
		"197 Current_Pending_Sector 0x0012 100 100 000 Old_age Always - 2\n"
	readers := storageHealthReaders{
		run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			runCalls++
			if name != "/usr/sbin/zpool" || !slices.Equal(args, []string{"status", "-LPpv", "cache_test"}) {
				t.Fatalf("unexpected native probe for sleeping or unverified pool: %s %v", name, args)
			}
			return []byte(zfsHealthFixture("ONLINE", zfsMirrorBody)), nil
		},
		smart: func(_ context.Context, slot string) ([]byte, time.Time, error) {
			age := time.Minute
			if slot == "cache_test2" {
				age = time.Hour
			}
			return []byte(smartCache), time.Now().Add(-age), nil
		},
	}
	read := fixtureStorageReader(disks, storageTestShares, mounts)
	graph, err := collectStorageWithReaders(context.Background(), nil, read, func(string) (fs.FileInfo, error) {
		return simpleStorageInfo{mode: fs.ModeDir}, nil
	}, nil, nil, storageFileReaders{}, readers)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]model.Node{}
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
	}
	poolID := model.StableID("pool", "cache_test")
	chosen := nodes[model.StableID("disk", "pool-member", "cache_test", "cache_test")]
	second := nodes[model.StableID("disk", "pool-member", "cache_test", "cache_test2")]
	arrayDisk := nodes[model.StableID("disk", "disk1")]
	emulatedWithoutDevice := nodes[model.StableID("disk", "disk2")]
	absent := nodes[model.StableID("disk", "disk3")]
	parked := nodes[model.StableID("pool", "parked")]
	if runCalls != 1 || nodes[poolID].Attributes["storage_members"] != "2" ||
		nodes[poolID].Attributes[model.PoolMembershipObservedAtAttribute] != graph.CollectedAt ||
		chosen.Attributes["storage_member_outcome"] != "available" || second.Attributes["storage_member_outcome"] != "available" ||
		chosen.Attributes["storage_smart"] != "warning" || second.Attributes["storage_smart"] != "" ||
		arrayDisk.Attributes["storage_array_access"] != "emulated" || emulatedWithoutDevice.Attributes["storage_array_access"] != "emulated" ||
		absent.Attributes["storage_array_access"] != "" || parked.Attributes["storage_health"] != "standby" ||
		parked.Attributes[model.PoolMembershipObservedAtAttribute] != "" {
		t.Fatalf("storage evidence did not distinguish health, stale SMART, emulation and standby: %+v", graph)
	}
	if len(graph.Edges) != 2 {
		t.Fatalf("unexpected pool membership: %+v", graph.Edges)
	}
	for _, edge := range graph.Edges {
		if edge.From != poolID || edge.Relation != "pool_member" || edge.Confidence != "observed" {
			t.Fatalf("unexpected pool membership: %+v", edge)
		}
	}
	snapshot, err := json.Marshal(graph)
	if err != nil || strings.Contains(string(snapshot), "fixture-private") || strings.Contains(string(snapshot), "/dev/sd") {
		t.Fatal("private SMART or device data escaped collection")
	}

	mountReads := 0
	changedMounts := func(ctx context.Context, path string) ([]byte, error) {
		if path == unraidMountInfo {
			mountReads++
			if mountReads > 1 {
				return []byte(strings.Replace(mounts, "21 20 0:30", "31 20 0:30", 1)), nil
			}
		}
		return read(ctx, path)
	}
	changed, err := collectStorageWithReaders(context.Background(), nil, changedMounts, nil, nil, nil, storageFileReaders{}, readers)
	if err != nil || len(changed.Edges) != 0 || mountReads != 2 {
		t.Fatalf("remounted storage attributed to captured topology: %+v, %v", changed.Edges, err)
	}
	for _, node := range changed.Nodes {
		if node.Attributes["storage_array_access"] != "" || node.Attributes["storage_members"] != "" ||
			node.Attributes[model.PoolMembershipObservedAtAttribute] != "" {
			t.Fatalf("remounted storage kept uncertain topology: %+v", node)
		}
		if node.Name == "disk1" && node.Attributes["storage_smart"] != "warning" {
			t.Fatal("mount race removed separate cache evidence")
		}
	}
}

func TestPoolMembershipHistoryRequiresComparableDataMemberCensus(t *testing.T) {
	const primary = `["cache_test"]
name="cache_test"
type="Cache"
device="sdb"
fsType="zfs"
fsStatus="Mounted"
spundown="0"
`
	const mirrorMember = `["cache_test2"]
name="cache_test2"
type="Cache"
device="sdc"
spundown="0"
`
	const other = `["other"]
name="other"
type="Cache"
device="sdd"
fsType="zfs"
fsStatus="Mounted"
spundown="0"
`
	const mounts = `20 1 0:1 / / rw - rootfs rootfs rw
21 20 0:30 / /mnt/cache_test rw - zfs cache_test rw
22 20 0:31 / /mnt/other rw - zfs other rw
`
	capture := func(t *testing.T, disks, body string, remount bool) model.Graph {
		t.Helper()
		read := fixtureStorageReader(disks+other, storageTestShares, mounts)
		mountReads := 0
		input := func(ctx context.Context, file string) ([]byte, error) {
			if remount && file == unraidMountInfo {
				mountReads++
				if mountReads > 1 {
					return []byte(strings.Replace(mounts, "21 20 0:30", "31 20 0:30", 1)), nil
				}
			}
			return read(ctx, file)
		}
		native := storageHealthReaders{run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name != "/usr/sbin/zpool" || len(args) != 3 {
				t.Fatalf("unexpected native capture command: %s %v", name, args)
			}
			switch args[2] {
			case "other":
				return []byte(strings.ReplaceAll(zfsHealthFixture("ONLINE", "          /dev/sdd1 ONLINE 0 0 0"), "cache_test", "other")), nil
			case "cache_test":
				if body == "" {
					return nil, errors.New("fixture probe failure")
				}
				return []byte(zfsHealthFixture("ONLINE", body)), nil
			default:
				t.Fatalf("unexpected native capture command: %s %v", name, args)
				return nil, nil
			}
		}}
		g, err := collectStorageWithReaders(context.Background(), nil, input, nil, nil, nil, storageFileReaders{}, native)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	original := capture(t, primary+mirrorMember, zfsMirrorBody, false)
	removedDisk := model.StableID("disk", "pool-member", "cache_test", "cache_test2")
	otherPool := model.StableID("pool", "other")
	for _, tc := range []struct {
		name, disks, body string
		remount           bool
		otherChecked      bool
		suppressed        int
	}{
		{name: "parked", disks: strings.ReplaceAll(primary+mirrorMember, `spundown="0"`, `spundown="1"`), body: zfsMirrorBody, otherChecked: true, suppressed: 2},
		{name: "failed probe", disks: primary + mirrorMember, otherChecked: true, suppressed: 2},
		{name: "unmounted", disks: strings.Replace(primary, "Mounted", "Unmounted", 1) + mirrorMember, body: zfsMirrorBody, otherChecked: true, suppressed: 2},
		{name: "incomplete slot mapping", disks: primary + mirrorMember, body: strings.Replace(zfsMirrorBody, "/dev/sdc1", "/dev/sdx1", 1), otherChecked: true, suppressed: 1},
		{name: "remounted during probe", disks: primary + mirrorMember, body: zfsMirrorBody, remount: true, suppressed: 3},
		{name: "authoritative removal", disks: primary, body: "          /dev/sdb1 ONLINE 0 0 0", otherChecked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := capture(t, tc.disks, tc.body, tc.remount)
			for _, node := range current.Nodes {
				if node.ID == otherPool && (node.Attributes[model.PoolMembershipObservedAtAttribute] != "") != tc.otherChecked {
					t.Fatalf("unexpected independent pool observation: %+v", node)
				}
			}
			report, err := history.Diff(original, current)
			if err != nil {
				t.Fatal(err)
			}
			if tc.suppressed > 0 {
				if len(report.Resources) != 0 || len(report.Dependencies) != 0 ||
					report.SuppressedRemovedDependencies != tc.suppressed || report.SuppressedRemovedResources != tc.suppressed || len(report.Warnings) != 1 {
					t.Fatalf("missing topology became an apparent configuration change: %+v", report)
				}
				reverse, err := history.Diff(current, original)
				if err != nil || len(reverse.Dependencies) != 0 || len(reverse.Resources) != 0 {
					t.Fatalf("returning observations became an apparent addition: %+v, %v", reverse, err)
				}
				return
			}
			if len(report.Dependencies) != 1 || report.Dependencies[0].Change != "removed" ||
				report.Dependencies[0].To != removedDisk || !slices.ContainsFunc(report.Resources, func(change history.ResourceChange) bool {
				return change.ID == removedDisk && change.Change == "removed"
			}) || len(report.Warnings) != 0 {
				t.Fatalf("verified membership change was lost: %+v", report)
			}
		})
	}
}
