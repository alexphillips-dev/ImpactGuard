package collector

import (
	"context"
	"syscall"
	"testing"
	"unsafe"
)

func TestNativeBtrfsUAPILayout(t *testing.T) {
	for _, abi := range []struct{ request, size uintptr }{
		{btrfsFSInfoRequest, unsafe.Sizeof(btrfsFSInfo{})},
		{btrfsDevInfoRequest, unsafe.Sizeof(btrfsDevInfo{})},
		{btrfsSpaceInfoRequest, unsafe.Offsetof(btrfsSpaceArgs{}.Spaces)},
		{btrfsDevStatsRequest, unsafe.Sizeof(btrfsDevStats{})},
	} {
		if abi.request>>16&0x3fff != abi.size {
			t.Fatalf("ioctl %#x encodes the wrong struct size %d", abi.request, abi.size)
		}
	}
	if unsafe.Offsetof(btrfsDevInfo{}.Path) != 3072 || unsafe.Sizeof(btrfsSpaceInfo{}) != 24 {
		t.Fatal("Btrfs kernel output would be read at the wrong offsets")
	}
}

func TestNativeBtrfsTopologyUsesOnlyCurrentMembershipProfilesAndCounters(t *testing.T) {
	const (
		data     = 1 << 0
		system   = 1 << 1
		metadata = 1 << 2
		raid1    = 1 << 4
		raid10   = 1 << 6
		reserve  = 1 << 49
	)
	profiles := []uint64{data | raid1, system | raid1, metadata | raid1, reserve}
	tests := []struct {
		name                     string
		count                    uint64
		profiles                 []uint64
		deviceState, counters    string
		health, profile, outcome string
		unverified               bool
	}{
		{"all mirrored", 2, profiles, "", "", "healthy", "raid1", "available", false},
		{"insufficient members", 2, []uint64{data | raid10, system | raid1, metadata | raid1}, "", "", "healthy", "mixed", "", false},
		{"single metadata", 2, []uint64{data | raid1, system | raid1, metadata}, "", "", "healthy", "mixed", "", false},
		{"missing system", 2, []uint64{data | raid1, metadata | raid1}, "", "", "healthy", "unknown", "", false},
		{"read error", 2, profiles, "", "dirty", "warning", "raid1", "", false},
		{"stats unavailable", 2, profiles, "", "unreadable", "unknown", "raid1", "", false},
		{"missing member", 2, profiles, "missing", "", "degraded", "raid1", "", false},
		{"one device with incomplete health", 1, nil, "missing", "", "unknown", "unknown", "unavailable", false},
		{"replacement in flight", 2, profiles, "replace", "", "unknown", "raid1", "", true},
		{"replacement starts while probing", 2, profiles, "late replace", "", "unknown", "raid1", "", true},
		{"seed device", 2, profiles, "seed", "", "unknown", "raid1", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fsid := [16]byte{1}
			replaceLookups := 0
			result, ok := inspectBtrfsTopology(context.Background(), func(request uintptr, value unsafe.Pointer) error {
				switch request {
				case btrfsFSInfoRequest:
					*(*btrfsFSInfo)(value) = btrfsFSInfo{Devices: tc.count, MaxID: 2, FSID: fsid}
				case btrfsDevInfoRequest:
					device := (*btrfsDevInfo)(value)
					if device.ID == 0 {
						replaceLookups++
						if tc.deviceState != "replace" && !(tc.deviceState == "late replace" && replaceLookups > 1) {
							return syscall.ENODEV
						}
					}
					if device.ID == 2 && tc.deviceState == "missing" {
						return syscall.ENODEV
					}
					device.FSID, device.Size = fsid, 1
					if device.ID == 2 && tc.deviceState == "seed" {
						device.FSID = [16]byte{2}
					}
					copy(device.Path[:], []string{"/dev/sdd1", "/dev/sdb1", "/dev/sdc1"}[device.ID])
				case btrfsSpaceInfoRequest:
					if tc.profiles == nil {
						return syscall.EIO
					}
					spaces := (*btrfsSpaceArgs)(value)
					spaces.Total = uint64(len(tc.profiles))
					for i, flags := range tc.profiles {
						spaces.Spaces[i].Flags = flags
					}
				case btrfsDevStatsRequest:
					stats := (*btrfsDevStats)(value)
					if stats.Flags != 0 || stats.ID == 0 || stats.Count != 5 {
						t.Fatalf("unexpected counter request: %#v", stats)
					}
					if tc.counters == "unreadable" {
						return syscall.EIO
					}
					if tc.counters == "dirty" {
						stats.Values[1] = 1
					}
				default:
					t.Fatalf("unexpected ioctl %#x", request)
				}
				return nil
			})
			if !ok || result.health != tc.health || result.profile != tc.profile || result.members[0].outcome != tc.outcome ||
				result.membershipUnverified != tc.unverified {
				t.Fatalf("unexpected Btrfs topology: %+v", result)
			}
			if tc.name == "all mirrored" {
				if len(result.faultGroups) != 1 || !result.faultGroups[0].exact || result.faultGroups[0].toleratedLosses != 1 {
					t.Fatalf("two-device Btrfs mirror did not retain an exact forecast: %+v", result)
				}
			} else if len(result.faultGroups) != 0 {
				t.Fatalf("unexpected fault model for incomplete or unstable evidence: %+v", result)
			}
		})
	}
}

func TestBtrfsProfileToleranceUsesTheWeakestDataAndMetadataCopyCount(t *testing.T) {
	const (
		data     = 1 << 0
		system   = 1 << 1
		metadata = 1 << 2
		raid1    = 1 << 4
		raid10   = 1 << 6
		raid1c3  = 1 << 9
		raid1c4  = 1 << 10
	)
	for _, test := range []struct {
		name            string
		flags           []uint64
		minimum, losses int
	}{
		{"three copies", []uint64{data | raid1c3, system | raid1c3, metadata | raid1c3}, 3, 2},
		{"two-copy minimum", []uint64{data | raid1c4, system | raid1c4, metadata | raid1}, 4, 1},
		{"four copies", []uint64{data | metadata | raid1c4, system | raid1c4}, 4, 3},
		{"RAID10 only assures one failure", []uint64{data | raid10, system | raid10, metadata | raid10}, 4, 1},
		{"migration still has single-copy data", []uint64{data, data | raid1c3, system | raid1c3, metadata | raid1c3}, 0, 0},
		{"system profile missing", []uint64{data | raid1c3, metadata | raid1c3}, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var spaces []btrfsSpaceInfo
			for _, flags := range test.flags {
				spaces = append(spaces, btrfsSpaceInfo{Flags: flags})
			}
			_, minimum, losses := btrfsProfiles(spaces)
			if minimum != test.minimum || losses != test.losses {
				t.Fatalf("wrong loss tolerance: need %d members, tolerate %d losses", minimum, losses)
			}
		})
	}
}

func TestBtrfsLookupDoesNotFallBackToDeviceScan(t *testing.T) {
	calls := 0
	result, ok := inspectBtrfsTopology(context.Background(), func(_ uintptr, _ unsafe.Pointer) error {
		calls++
		return syscall.ENOTTY
	})
	if ok || result.expected != 0 || calls != 1 {
		t.Fatalf("unavailable mounted Btrfs queried more than its validated FD: %+v with %d calls", result, calls)
	}
}
