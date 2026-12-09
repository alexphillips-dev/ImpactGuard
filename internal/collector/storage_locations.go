package collector

import (
	"context"
	"errors"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

var errShareLocationMissing = errors.New("share location attribute unavailable")

// Unraid's File Manager uses system.LOCATIONS to find the volumes for an
// existing SHFS entry. A matching backing entry supports a dependency
// hypothesis for the configured path, with no claim about its descendants.
func ordinaryShareBacking(ctx context.Context, name string, volumes map[string]storageVolume, mounts []storageMount, readers storagePathReaders, remaining *int) ([]storagePathResult, int, storagePathResult) {
	if reason := userShareMountReason(name, mounts); reason != "" {
		return nil, 0, storagePathResult{reason: reason}
	}
	if readers.locations == nil {
		return nil, 0, storagePathResult{reason: model.StorageLocationUnreadable}
	}
	logical := inspectLocalPath(name, "/mnt/user", mounts, readers)
	switch {
	case logical.resolution == "missing":
		logical.reason = model.StoragePathMissing
		return nil, 0, logical
	case logical.resolution != "verified":
		return nil, 0, logical
	case !logical.entryMode.IsRegular() && !logical.entryMode.IsDir():
		return nil, 0, storagePathResult{reason: model.StorageUnsupportedEntryType}
	}
	location, err := readers.locations(name, storageVerificationMount(name, mounts))
	labels, reason := shareLocations(location, err)
	if len(labels) == 0 {
		return nil, 0, storagePathResult{reason: reason}
	}
	var results []storagePathResult
	for _, label := range labels {
		if *remaining == 0 || ctx.Err() != nil {
			reason = model.StorageLocationCheckLimit
			break
		}
		(*remaining)--
		result := verifyShareLocation(name, label, volumes, mounts, readers)
		if result.resolution == "verified" && result.entryMode.Type() != logical.entryMode.Type() {
			result = storagePathResult{reason: model.StorageBackingPathTypeMismatch}
		}
		if result.resolution == "verified" {
			results = append(results, result)
		} else if reason == "" {
			reason = result.reason
		}
	}
	return results, len(labels), storagePathResult{reason: reason}
}

func verifyShareLocation(name, label string, volumes map[string]storageVolume, mounts []storageMount, readers storagePathReaders) storagePathResult {
	volume, known := volumes[label]
	if !known {
		return storagePathResult{reason: model.StorageLocationUnknown}
	}
	direct := volume.mountPoint + "/" + strings.TrimPrefix(name, "/mnt/user/")
	result := shareBackingPath(direct, volume, mounts, readers)
	if result.resolution != "verified" {
		return result
	}
	result.confidence = "inferred"
	result.evidence = model.Evidence{
		Source: "Unraid share entry location and kernel mount table",
		Detail: "Unraid lists this volume for the configured share entry, and the direct path was verified at capture time. Its descendants and currently attached mounts require separate verification.",
	}
	return result
}

func shareLocations(location string, err error) ([]string, string) {
	switch {
	case errors.Is(err, errShareLocationMissing) || (err == nil && location == ""):
		return nil, model.StorageLocationMissing
	case err != nil:
		return nil, model.StorageLocationUnreadable
	case strings.Count(location, ",") >= 64:
		return nil, model.StorageLocationInvalid
	}
	seen := map[string]bool{}
	var labels []string
	for _, label := range strings.Split(location, ",") {
		if !unraidStorageName.MatchString(label) && !validPoolName(label) {
			return nil, model.StorageLocationInvalid
		}
		if !seen[label] {
			labels = append(labels, label)
			seen[label] = true
		}
	}
	if len(labels) > 1 {
		return labels, model.StorageMultipleLocations
	}
	return labels, ""
}

func shareBackingPath(name string, volume storageVolume, mounts []storageMount, readers storagePathReaders) storagePathResult {
	if !cleanHostPath(name) {
		return storagePathResult{reason: model.StorageInvalidPath}
	}
	result := directStoragePath(name, volume, mounts, readers)
	if result.resolution == "missing" {
		result.reason = model.StorageBackingPathMissing
	}
	return result
}
