package collector

import (
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// Unraid's File Manager uses system.LOCATIONS to find the volumes for an
// existing SHFS entry. A matching backing entry supports a dependency
// hypothesis for the configured path, with no claim about its descendants.
func ordinaryShareBacking(name string, volumes map[string]storageVolume, mounts []storageMount, probe storageProbe, readLocations storageReadPathMetadata) storagePathResult {
	suffix, inUserShares := strings.CutPrefix(name, "/mnt/user/")
	if !inUserShares || readLocations == nil || !userShareMountVisible(name, mounts) {
		return storagePathResult{}
	}
	mode, resolution, _ := inspectLocalPath(name, probe)
	if resolution != "verified" || (!mode.IsRegular() && !mode.IsDir()) {
		return storagePathResult{}
	}
	location, err := readLocations(name)
	if err != nil || !unraidStorageName.MatchString(location) {
		return storagePathResult{}
	}
	volume, known := volumes[location]
	if !known {
		return storagePathResult{}
	}
	direct := volume.mountPoint + "/" + suffix
	if !cleanHostPath(direct) {
		return storagePathResult{}
	}
	result := directStoragePath(direct, volume, mounts, probe)
	if result.resolution != "verified" || result.entryMode.Type() != mode.Type() {
		return storagePathResult{}
	}
	result.confidence = "inferred"
	result.evidence = model.Evidence{
		Source: "Unraid share entry location and kernel mount table",
		Detail: "Unraid lists this volume for the configured share entry, and the direct path was verified at capture time. Its descendants and currently attached mounts require separate verification.",
	}
	return result
}
