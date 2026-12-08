package collector

// See ShareEdit.page in Unraid WebGUI 7.4.1. With a pool as
// primary, useCache encodes whether secondary storage is configured
// and the direction in which Mover operates.
func attachSharePolicy(attrs map[string]string, disks map[string]map[string]string) {
	primary, secondary := attrs["cachePool"], attrs["cachePool2"]
	if primary == "" && secondary != "" {
		primary, secondary = secondary, ""
	}
	arrayKnown := false
	for name, disk := range disks {
		if unraidDataDisk.MatchString(name) && disk["type"] == "Data" && disk["device"] != "" {
			arrayKnown = true
			break
		}
	}
	switch attrs["useCache"] {
	case "no":
		if arrayKnown {
			attrs["storage_primary_kind"] = "array"
		}
		attrs["storage_secondary_kind"] = "none"
		attrs["storage_mover"] = "none"
	case "only", "yes", "prefer":
		if primary == "" {
			return
		}
		attrs["storage_primary"], attrs["storage_primary_kind"] = primary, "pool"
		switch {
		case attrs["useCache"] == "only":
			attrs["storage_secondary_kind"], attrs["storage_mover"] = "none", "none"
			return
		case secondary != "" && primary != secondary:
			attrs["storage_secondary"], attrs["storage_secondary_kind"] = secondary, "pool"
		case secondary == "" && arrayKnown:
			attrs["storage_secondary_kind"] = "array"
		default:
			// A missing or contradictory secondary cannot identify a
			// Mover target. Leave this part of the policy unresolved.
			return
		}
		if attrs["useCache"] == "prefer" {
			attrs["storage_mover"] = "secondary_to_primary"
		} else {
			attrs["storage_mover"] = "primary_to_secondary"
		}
	}
}
