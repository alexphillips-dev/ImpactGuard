package collector

import (
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// Unraid 7.4.1 exposes the exclusive status in shares.ini. Its stock File
// Manager follows the link at the share root. Use only that one link and
// require its exact target to lie on a known pool before checking the path.
func exclusiveShareBacking(name string, share model.Node, volumes map[string]storageVolume, mounts []storageMount, probe storageProbe, readLink storageReadPathMetadata) storagePathResult {
	const userShares = "/mnt/user"
	if readLink == nil || share.Attributes["exclusive"] != "yes" || !strings.HasPrefix(name, userShares+"/") {
		return storagePathResult{}
	}
	alias := userShares + "/" + share.Name
	suffix, matches := strings.CutPrefix(name, alias)
	if !matches || (suffix != "" && suffix[0] != '/') {
		return storagePathResult{}
	}
	if !userShareMountVisible(name, mounts) {
		return storagePathResult{}
	}
	if _, resolution, _ := inspectLocalPath(userShares, probe); resolution != "verified" {
		return storagePathResult{}
	}
	target, err := readLink(alias)
	if err != nil || !strings.HasPrefix(target, "/mnt/") {
		return storagePathResult{}
	}
	pool, _, _ := strings.Cut(strings.TrimPrefix(target, "/mnt/"), "/")
	volume, known := volumes[pool]
	if !known || volume.node.Kind != "pool" || target != volume.mountPoint+"/"+share.Name {
		return storagePathResult{}
	}
	direct := target + suffix
	if !cleanHostPath(direct) {
		return storagePathResult{}
	}
	result := directStoragePath(direct, volume, mounts, probe)
	if result.resolution != "verified" {
		return storagePathResult{}
	}
	result.evidence = model.Evidence{
		Source: "Unraid exclusive share and kernel mount table",
		Detail: "Unraid reports exclusive access. The live share symlink and kernel mount records verify the backing pool for this configured path.",
	}
	return result
}

func userShareMountVisible(name string, mounts []storageMount) bool {
	parentID, parentVerified := storageMountParent(mounts)
	if !parentVerified {
		return false
	}
	rootSeen, userSharesSeen := false, false
	for _, mount := range mounts {
		if mount.point == "/" {
			if rootSeen || mount.uncertain {
				return false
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
			return false
		}
		userSharesSeen = true
	}
	return rootSeen && userSharesSeen
}
