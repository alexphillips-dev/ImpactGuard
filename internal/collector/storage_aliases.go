package collector

import (
	"path"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func resolveStorageAlias(name string, original storagePathResult, volumes map[string]storageVolume, mounts []storageMount, readers storagePathReaders) storagePathResult {
	if readers.link == nil {
		return original
	}
	result := original
	seen := map[string]bool{name: true}
	for range 8 {
		if result.symlinkMount == "" {
			return original
		}
		link, err := readers.link(result.symlink, result.symlinkMount)
		if err != nil || link == "" {
			return original
		}
		if !path.IsAbs(link) {
			base := path.Dir(result.symlink)
			for strings.HasPrefix(link, "../") {
				base = path.Dir(base)
				link = strings.TrimPrefix(link, "../")
			}
			if link == "" {
				return original
			}
			link = strings.TrimSuffix(base, "/") + "/" + link
		}
		target := link + strings.TrimPrefix(name, result.symlink)
		if !cleanHostPath(link) || !cleanHostPath(target) || seen[target] || !strings.HasPrefix(target, "/mnt/") {
			return original
		}
		seen[target], name = true, target
		root, _, _ := strings.Cut(strings.TrimPrefix(target, "/mnt/"), "/")
		volume, known := volumes[root]
		if !known {
			return original
		}
		result = directStoragePath(target, volume, mounts, readers)
		switch result.resolution {
		case "verified":
			result.resolved = target
			result.evidence.Detail = "The configured symlink resolves to a path on verified Unraid storage."
			return result
		case "missing":
			result.resolved = target
			return result
		}
		if result.reason != model.StorageSymlink {
			return original
		}
	}
	return original
}

// Identify a mounted filesystem covering the path without touching it.
// Remote metadata queries can block, and mount source strings can carry
// endpoint identifiers or credentials. Only the type and mount point leave
// this check.
func externalStorageMount(name string, mounts []storageMount) storagePathResult {
	chain := map[string]storageMount{}
	var closest storageMount
	for _, mount := range mounts {
		if mount.point != "/" && mount.point != name && !strings.HasPrefix(name, mount.point+"/") {
			continue
		}
		if _, exists := chain[mount.point]; exists || mount.uncertain {
			return storagePathResult{}
		}
		chain[mount.point] = mount
		if len(closest.point) < len(mount.point) {
			closest = mount
		}
	}
	if closest.point == "" || closest.point == "/" {
		return storagePathResult{}
	}
	for mount := closest; mount.point != "/"; {
		parent := path.Dir(mount.point)
		for parent != "/" && chain[parent].id == "" {
			parent = path.Dir(parent)
		}
		next := chain[parent]
		if next.id == "" || next.id != mount.parentID {
			return storagePathResult{}
		}
		mount = next
	}
	var kind string
	switch closest.filesystem {
	case "cifs", "smb3", "smbfs":
		kind = "smb"
	case "nfs", "nfs4":
		kind = "nfs"
	case "zfs":
		kind = "local"
	case "xfs", "btrfs", "ext4", "ext3", "ext2", "ntfs3", "fuseblk", "exfat", "vfat":
		if strings.HasPrefix(closest.source, "/dev/") {
			kind = "local"
		}
	}
	if kind == "" {
		return storagePathResult{}
	}
	return storagePathResult{
		resolution: "unresolved", reason: model.StorageExternalMount,
		mountKind: kind, mountPoint: closest.point,
	}
}
