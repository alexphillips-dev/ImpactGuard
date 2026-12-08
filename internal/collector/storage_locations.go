package collector

import (
	"errors"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

var errShareLocationMissing = errors.New("share location attribute unavailable")

// Unraid's File Manager uses system.LOCATIONS to find the volumes for an
// existing SHFS entry. A matching backing entry supports a dependency
// hypothesis for the configured path, with no claim about its descendants.
func ordinaryShareBacking(name string, volumes map[string]storageVolume, mounts []storageMount, probe storageProbe, readLocations storageReadPathMetadata) storagePathResult {
	if reason := userShareMountReason(name, mounts); reason != "" {
		return storagePathResult{reason: reason}
	}
	if readLocations == nil {
		return storagePathResult{reason: model.StorageLocationUnreadable}
	}
	mode, resolution, reason := inspectLocalPath(name, probe)
	switch {
	case resolution == "missing":
		return storagePathResult{reason: model.StoragePathMissing}
	case resolution != "verified":
		return storagePathResult{reason: reason}
	case !mode.IsRegular() && !mode.IsDir():
		return storagePathResult{reason: model.StorageUnsupportedEntryType}
	}
	location, err := readLocations(name)
	if reason := shareLocationReason(location, err); reason != "" {
		return storagePathResult{reason: reason}
	}
	volume, known := volumes[location]
	if !known {
		return storagePathResult{reason: model.StorageLocationUnknown}
	}
	direct := volume.mountPoint + "/" + strings.TrimPrefix(name, "/mnt/user/")
	result := shareBackingPath(direct, volume, mounts, probe)
	if result.resolution != "verified" {
		return result
	}
	if result.entryMode.Type() != mode.Type() {
		return storagePathResult{reason: model.StorageBackingPathTypeMismatch}
	}
	result.confidence = "inferred"
	result.evidence = model.Evidence{
		Source: "Unraid share entry location and kernel mount table",
		Detail: "Unraid lists this volume for the configured share entry, and the direct path was verified at capture time. Its descendants and currently attached mounts require separate verification.",
	}
	return result
}

func shareLocationReason(location string, err error) string {
	switch {
	case errors.Is(err, errShareLocationMissing) || (err == nil && location == ""):
		return model.StorageLocationMissing
	case err != nil:
		return model.StorageLocationUnreadable
	case unraidStorageName.MatchString(location):
		return ""
	case !strings.Contains(location, ","):
		return model.StorageLocationInvalid
	}
	for _, label := range strings.Split(location, ",") {
		if !unraidStorageName.MatchString(label) {
			return model.StorageLocationInvalid
		}
	}
	return model.StorageMultipleLocations
}

func shareBackingPath(name string, volume storageVolume, mounts []storageMount, probe storageProbe) storagePathResult {
	if !cleanHostPath(name) {
		return storagePathResult{reason: model.StorageInvalidPath}
	}
	result := directStoragePath(name, volume, mounts, probe)
	if result.resolution == "missing" {
		result.reason = model.StorageBackingPathMissing
	}
	return result
}
