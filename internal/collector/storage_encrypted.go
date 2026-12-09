package collector

import (
	"context"
	"strings"
)

type encryptedBtrfsObservation struct {
	mount    storageMount
	topology poolTopology
}

// For Btrfs, mountinfo can identify an anonymous superblock device. Resolve
// its source and each topology member against the device IDs of the mounted
// filesystem before accepting any mapped path as physical storage.
func verifyEncryptedBtrfsPools(ctx context.Context, volumes map[string]storageVolume, disks map[string]map[string]string,
	mounts []storageMount, readers storageHealthReaders,
) {
	if readers.btrfs == nil || readers.btrfsPartitions == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, storageHealthBudget)
	defer cancel()
	checks := 0
	for _, mount := range mounts {
		if ctx.Err() != nil || checks == maxNativePools {
			return
		}
		name, managed := strings.CutPrefix(mount.point, "/mnt/")
		volume, exists := volumes[name]
		if !managed || !exists || !volume.encrypted || volume.filesystem != "btrfs" || !volume.mounted ||
			volume.node.Kind != "pool" || !mapperDevicePath(mount.source) {
			continue
		}
		if checkVolumeMounts(volume, mount.point, mounts, func(candidate storageMount) bool { return candidate == mount }) != "" {
			continue
		}
		slots := configuredPoolSlots(name, disks)
		if poolMayBeParked(slots) {
			continue
		}
		checks++
		topology, ok := readers.btrfs(ctx, mount.point, mount.id)
		if !ok || topology.fsid == [16]byte{} || topology.membershipUnverified ||
			len(topology.members) == 0 || len(topology.members) > topology.expected || topology.expected > maxNativeDisks {
			continue
		}
		partitions, ok := readers.btrfsPartitions(ctx, topology.fsid, mount, topology.members)
		if !ok || len(partitions) != len(topology.members) || ctx.Err() != nil {
			continue
		}
		for i, partition := range partitions {
			topology.members[i].device = partition
		}
		if _, matched := matchPoolTopology(topology, slots); matched != len(partitions) {
			continue
		}
		volume.encryptedBtrfs = &encryptedBtrfsObservation{mount: mount, topology: topology}
		volumes[name] = volume
	}
}
