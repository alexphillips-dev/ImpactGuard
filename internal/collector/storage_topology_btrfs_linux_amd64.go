package collector

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

// These ioctl layouts are Linux's x86-64 Btrfs UAPI. Fetch every result from
// the one validated mount descriptor. In particular, filesystem show may
// query other Btrfs mounts or fall back to probing block devices.
const (
	btrfsFSInfoRequest    = 0x8400941f
	btrfsDevInfoRequest   = 0xd000941e
	btrfsSpaceInfoRequest = 0xc0109414
	btrfsDevStatsRequest  = 0xc4089434

	btrfsMaxDeviceID = 4096
	btrfsMaxSpaces   = 64
	// Linux defines 0 as a special device ID for the target during replace.
	// Its presence blocks positive survival estimates during replacement.
	btrfsReplaceTarget = 0
)

type btrfsFSInfo struct {
	MaxID, Devices uint64
	FSID           [16]byte
	_              [992]byte
}

type btrfsDevInfo struct {
	ID   uint64
	_    [16]byte
	_    uint64
	Size uint64
	FSID [16]byte
	_    [3016]byte
	Path [1024]byte
}

type btrfsSpaceInfo struct {
	Flags uint64
	_     [2]uint64
}

type btrfsSpaceArgs struct {
	Slots, Total uint64
	Spaces       [btrfsMaxSpaces]btrfsSpaceInfo
}

type btrfsDevStats struct {
	ID, Count, Flags uint64
	Values           [5]uint64
	_                [968]byte
}

func readBtrfsTopology(ctx context.Context, path, mountID string) (poolTopology, bool) {
	if ctx.Err() != nil || mountID == "" {
		return poolTopology{}, false
	}
	file, err := openMountedStorageDirectory(path, mountID)
	if err != nil {
		return poolTopology{}, false
	}
	defer file.Close()
	return inspectBtrfsTopology(ctx, func(request uintptr, value unsafe.Pointer) error {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), request, uintptr(value))
		runtime.KeepAlive(file)
		if errno != 0 {
			return errno
		}
		return nil
	})
}

func inspectBtrfsTopology(ctx context.Context, ioctl func(uintptr, unsafe.Pointer) error) (poolTopology, bool) {
	var info btrfsFSInfo
	if ioctl(btrfsFSInfoRequest, unsafe.Pointer(&info)) != nil || info.Devices == 0 || info.Devices > maxNativeDisks || info.MaxID > btrfsMaxDeviceID {
		return poolTopology{}, false
	}
	result := poolTopology{fsid: info.FSID, health: "unknown", profile: "unknown", expected: int(info.Devices)}
	devices := make([]uint64, 0, info.Devices)
	paths := make(map[string]bool, info.Devices)
	var unstable bool
	for id := uint64(btrfsReplaceTarget); id <= info.MaxID; id++ {
		if ctx.Err() != nil {
			return poolTopology{}, false
		}
		device := btrfsDevInfo{ID: id}
		err := ioctl(btrfsDevInfoRequest, unsafe.Pointer(&device))
		if errors.Is(err, syscall.ENODEV) || errors.Is(err, syscall.ENOENT) {
			continue
		}
		if err != nil || device.ID != id {
			return poolTopology{}, false
		}
		if id == btrfsReplaceTarget || device.FSID != info.FSID {
			unstable = true
			continue
		}
		length := bytes.IndexByte(device.Path[:], 0)
		if length == 0 || device.Size == 0 {
			continue
		}
		if length < 0 {
			return poolTopology{}, false
		}
		path := string(device.Path[:length])
		if (!topologyDevice(path) && !mapperDevicePath(path)) || paths[path] || len(devices) == result.expected {
			return poolTopology{}, false
		}
		paths[path] = true
		devices = append(devices, id)
		result.members = append(result.members, poolMember{device: path, health: "unknown"})
	}
	if len(devices) == 0 {
		return poolTopology{}, false
	}
	result.membershipUnverified = unstable
	if !unstable && len(devices) < result.expected {
		result.health = "degraded"
	}
	if !unstable && len(devices) == 1 && result.expected == 1 {
		result.members[0].outcome = "unavailable"
	}
	spaces := btrfsSpaceArgs{Slots: btrfsMaxSpaces}
	if ctx.Err() != nil || ioctl(btrfsSpaceInfoRequest, unsafe.Pointer(&spaces)) != nil || spaces.Total > btrfsMaxSpaces {
		return result, true
	}
	profile, redundantMinimum, toleratedLosses := btrfsProfiles(spaces.Spaces[:spaces.Total])
	result.profile = profile
	if unstable || result.health == "degraded" {
		return result, true
	}
	for _, id := range devices {
		stats := btrfsDevStats{ID: id, Count: 5}
		if ctx.Err() != nil || ioctl(btrfsDevStatsRequest, unsafe.Pointer(&stats)) != nil || stats.Count != 5 || stats.Flags != 0 {
			return result, true
		}
		if stats.Values != [5]uint64{} {
			result.health = "warning"
			return result, true
		}
	}
	// Replacement can start while reading the profile and counters. Recheck
	// the filesystem identity and the reserved replacement target before
	// claiming that the observed members represent the steady-state layout.
	var after btrfsFSInfo
	target := btrfsDevInfo{ID: btrfsReplaceTarget}
	if ctx.Err() != nil || ioctl(btrfsFSInfoRequest, unsafe.Pointer(&after)) != nil ||
		after.FSID != info.FSID || after.Devices != info.Devices || after.MaxID != info.MaxID {
		result.membershipUnverified = true
		return result, true
	}
	if err := ioctl(btrfsDevInfoRequest, unsafe.Pointer(&target)); !errors.Is(err, syscall.ENODEV) && !errors.Is(err, syscall.ENOENT) {
		result.membershipUnverified = true
		return result, true
	}
	result.health = "healthy"
	replicated := redundantMinimum > 0 && result.expected >= redundantMinimum
	if replicated || result.expected == 1 {
		// These profiles guarantee cross-device copies or one-device survival
		// for RAID10. Beyond that bound, the ioctl exposes no chunk placement.
		result.faultGroups = []poolFaultGroup{{toleratedLosses: toleratedLosses, exact: toleratedLosses == len(devices)-1}}
	}
	for i := range result.members {
		result.members[i].health = "healthy"
		if replicated {
			result.members[i].outcome = "available"
		}
	}
	return result, true
}

func btrfsProfiles(spaces []btrfsSpaceInfo) (string, int, int) {
	const (
		data = 1 << iota
		system
		metadata
		raid0
		raid1
		dup
		raid10
		raid5
		raid6
		raid1c3
		raid1c4
		classes = data | system | metadata
		reserve = 1 << 49
	)
	var seen uint64
	var profiles []string
	minimum, toleratedLosses := 2, 3
	for _, row := range spaces {
		if row.Flags == reserve {
			continue
		}
		switch row.Flags & classes {
		case data, system, metadata, data | metadata:
			seen |= row.Flags & classes
		default:
			return "unknown", 0, 0
		}
		var profile string
		var losses int
		switch row.Flags &^ classes {
		case raid1:
			profile, losses = "raid1", 1
		case raid1c3:
			profile, losses, minimum = "raid1c3", 2, max(minimum, 3)
		case raid1c4:
			profile, losses, minimum = "raid1c4", 3, max(minimum, 4)
		case raid10:
			profile, losses, minimum = "raid10", 1, max(minimum, 4)
		case 0:
			profile = "single"
		case dup:
			profile = "dup"
		case raid0:
			profile = "raid0"
		case raid5:
			profile = "raid5"
		case raid6:
			profile = "raid6"
		default:
			return "unknown", 0, 0
		}
		profiles = append(profiles, profile)
		toleratedLosses = min(toleratedLosses, losses)
	}
	if seen != classes {
		return "unknown", 0, 0
	}
	if toleratedLosses == 0 {
		minimum = 0
	}
	return summarizeProfiles(profiles), minimum, toleratedLosses
}
