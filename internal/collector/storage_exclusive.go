package collector

import (
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// Unraid 7.4.1 exposes the exclusive status in shares.ini. Its stock File
// Manager follows the link at the share root. Use only that one link and
// require its exact target to lie on a known pool before checking the path.
func exclusiveShareBacking(name string, share model.Node, volumes map[string]storageVolume, mounts []storageMount, readers storagePathReaders) storagePathResult {
	const userShares = "/mnt/user"
	if reason := userShareMountReason(name, mounts); reason != "" {
		return storagePathResult{reason: reason}
	}
	if readers.link == nil || share.Attributes["exclusive"] != "yes" {
		return storagePathResult{reason: model.StorageExclusiveAliasUnverified}
	}
	alias := userShares + "/" + share.Name
	suffix, matches := strings.CutPrefix(name, alias)
	if !matches || (suffix != "" && suffix[0] != '/') {
		return storagePathResult{reason: model.StorageExclusiveAliasUnverified}
	}
	if logical := inspectLocalPath(userShares, userShares, mounts, readers); logical.resolution != "verified" {
		return storagePathResult{reason: logical.reason}
	}
	target, err := readers.link(alias, storageVerificationMount(alias, mounts))
	if err != nil || !strings.HasPrefix(target, "/mnt/") {
		return storagePathResult{reason: model.StorageExclusiveAliasUnverified}
	}
	pool, _, _ := strings.Cut(strings.TrimPrefix(target, "/mnt/"), "/")
	volume, known := volumes[pool]
	if !known || volume.node.Kind != "pool" || target != volume.mountPoint+"/"+share.Name {
		return storagePathResult{reason: model.StorageExclusiveAliasUnverified}
	}
	result := shareBackingPath(target+suffix, volume, mounts, readers)
	if result.resolution != "verified" {
		return result
	}
	result.evidence = model.Evidence{
		Source: "Unraid exclusive share and kernel mount table",
		Detail: "Unraid reports exclusive access. The live share symlink and kernel mount records verify the backing pool for this configured path.",
	}
	return result
}

func userShareMountReason(name string, mounts []storageMount) string {
	switch {
	case strings.HasPrefix(name, "/mnt/user0/"):
		return model.StorageArrayOnlyShareView
	case !strings.HasPrefix(name, "/mnt/user/"):
		return model.StorageInvalidPath
	case len(mounts) == 0:
		return model.StorageMountTableUnavailable
	}
	parentID, parentVerified := storageMountParent(mounts)
	if !parentVerified {
		return model.StorageMountScopeUncertain
	}
	rootSeen, userSharesSeen := false, false
	for _, mount := range mounts {
		if mount.point == "/" {
			if rootSeen || mount.uncertain {
				return model.StorageMountScopeUncertain
			}
			rootSeen = true
			continue
		}
		if mount.point == "/mnt" {
			continue
		}
		if mount.point != name && !strings.HasPrefix(name, mount.point+"/") {
			continue
		}
		if userSharesSeen || mount.uncertain || mount.point != "/mnt/user" || mount.root != "/" || mount.filesystem != "fuse.shfs" || mount.source != "shfs" ||
			(parentID != "" && mount.parentID != parentID) {
			return model.StorageMountScopeUncertain
		}
		userSharesSeen = true
	}
	if !rootSeen || !userSharesSeen {
		return model.StorageMountNotFound
	}
	return ""
}
