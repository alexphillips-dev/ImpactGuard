package collector

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// The mounted filesystem's kernel device links identify the actual block
// devices even if an alias in /dev has been renamed or repointed since mount.
// The sysfs reads follow kernel links within the pinned sysfs mount only.
func readEncryptedBtrfsPartitions(ctx context.Context, fsid [16]byte, mount storageMount, members []poolMember) ([]string, bool) {
	sys, err := openStorageMetadata("/sys")
	if err != nil {
		return nil, false
	}
	defer sys.Close()
	var stat unix.Statfs_t
	if err := unix.Fstatfs(int(sys.Fd()), &stat); err != nil || stat.Type != unix.SYSFS_MAGIC {
		return nil, false
	}
	dev, err := openStorageMetadata("/dev")
	if err != nil {
		return nil, false
	}
	defer dev.Close()
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", fsid[:4], fsid[4:6], fsid[6:8], fsid[8:10], fsid[10:])
	devices := "fs/btrfs/" + uuid + "/devices"
	entries, ok := btrfsDeviceDirectory(sys, devices, len(members))
	if !ok || len(entries) != len(members) {
		return nil, false
	}
	partitions := make(map[uint64]string, len(members))
	for _, entry := range entries {
		if ctx.Err() != nil || !mapperDevicePath("/dev/"+entry) {
			return nil, false
		}
		entryPath := devices + "/" + entry
		device, ok := parseSysfsDevice(btrfsDeviceText(sys, entryPath+"/dev"))
		if !ok || partitions[device] != "" {
			return nil, false
		}
		partition := btrfsCryptPartition(sys, dev, entryPath, device)
		if partition == "" {
			return nil, false
		}
		partitions[device] = partition
	}
	return verifyBtrfsMapperAliases(mount, members, partitions, func(path string) (uint64, bool) {
		return blockDeviceNumber(dev, path)
	})
}

func verifyBtrfsMapperAliases(mount storageMount, members []poolMember, partitions map[uint64]string,
	alias func(string) (uint64, bool),
) ([]string, bool) {
	device, ok := alias(mount.source)
	if !ok || partitions[device] == "" {
		return nil, false
	}
	// Unlike an anonymous superblock device, a nonzero mount device must
	// agree with the verified mapper device number.
	if recorded, ok := parseSysfsDevice(mount.device); !ok || (unix.Major(recorded) != 0 && recorded != device) {
		return nil, false
	}
	backing := make([]string, 0, len(members))
	seen := make(map[uint64]bool, len(members))
	for _, member := range members {
		device, ok := alias(member.device)
		if !ok || partitions[device] == "" || seen[device] {
			return nil, false
		}
		backing = append(backing, partitions[device])
		seen[device] = true
	}
	return backing, len(seen) == len(partitions)
}

func btrfsCryptPartition(sys, dev *os.File, entry string, mapped uint64) string {
	uuid := btrfsDeviceText(sys, entry+"/dm/uuid")
	if !validCryptUUID(uuid) || btrfsDeviceText(sys, entry+"/dm/suspended") != "0" {
		return ""
	}
	slaves, ok := btrfsDeviceDirectory(sys, entry+"/slaves", 1)
	if !ok || len(slaves) != 1 || !configuredDeviceName(slaves[0]) {
		return ""
	}
	location := entry + "/slaves/" + slaves[0]
	actual, ok := parseSysfsDevice(btrfsDeviceText(sys, location+"/dev"))
	if !ok || actual == mapped || btrfsDeviceText(sys, location+"/partition") != "1" {
		return ""
	}
	path := "/dev/" + slaves[0]
	device, ok := blockDeviceNumber(dev, path)
	if !ok || device != actual || btrfsDeviceText(sys, entry+"/dm/uuid") != uuid ||
		btrfsDeviceText(sys, entry+"/dm/suspended") != "0" {
		return ""
	}
	return path
}

func validCryptUUID(value string) bool {
	for _, prefix := range []string{"CRYPT-LUKS1-", "CRYPT-LUKS2-"} {
		if rest, ok := strings.CutPrefix(value, prefix); ok && len(rest) > 33 && rest[32] == '-' {
			_, err := hex.DecodeString(rest[:32])
			return err == nil
		}
	}
	return false
}

func parseSysfsDevice(value string) (uint64, bool) {
	major, minor, parted := strings.Cut(value, ":")
	a, errA := strconv.ParseUint(major, 10, 32)
	b, errB := strconv.ParseUint(minor, 10, 32)
	if !parted || errA != nil || errB != nil || a == 0 && b == 0 {
		return 0, false
	}
	return unix.Mkdev(uint32(a), uint32(b)), true
}

func blockDeviceNumber(dev *os.File, name string) (uint64, bool) {
	if !topologyDevice(name) && !mapperDevicePath(name) {
		return 0, false
	}
	base := strings.TrimPrefix(name, "/dev/")
	fd, err := unix.Openat2(int(dev.Fd()), base, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return 0, false
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	ok := unix.Fstat(fd, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFBLK && stat.Uid == 0
	return stat.Rdev, ok
}

func openBtrfsDeviceMetadata(sys *os.File, name string, flags uint64) *os.File {
	fd, err := unix.Openat2(int(sys.Fd()), name, &unix.OpenHow{
		Flags:   flags | unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return nil
	}
	return os.NewFile(uintptr(fd), name)
}

func btrfsDeviceDirectory(sys *os.File, name string, limit int) ([]string, bool) {
	file := openBtrfsDeviceMetadata(sys, name, unix.O_DIRECTORY)
	if file == nil {
		return nil, false
	}
	defer file.Close()
	files, err := file.Readdirnames(limit + 1)
	return files, (err == nil || err == io.EOF) && len(files) <= limit
}

func btrfsDeviceText(sys *os.File, name string) string {
	file := openBtrfsDeviceMetadata(sys, name, 0)
	if file == nil {
		return ""
	}
	defer file.Close()
	const maxMetadata = 256
	data, err := io.ReadAll(io.LimitReader(file, maxMetadata+1))
	if err != nil || len(data) > maxMetadata {
		return ""
	}
	return strings.TrimSpace(string(data))
}
