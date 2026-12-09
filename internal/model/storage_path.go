package model

// IsObservedMissingStoragePath recognizes direct and user-share path probe results.
// The caller must separately check whether the observation is current.
func IsObservedMissingStoragePath(node Node) bool {
	if node.Kind != "storage_path" {
		return false
	}
	resolution := node.Attributes["storage_resolution"]
	return resolution == "missing" ||
		resolution == "virtual_share" && node.Attributes[StorageShareBackingReasonAttribute] == StoragePathMissing
}
