package diagnostics

import (
	"strconv"
	"strings"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

// Some older collectors reported a fixed message without a reason code.
// Match the whole message and its source. Free-form details never leave the
// projection, and newly unknown messages do not invent a classification.
var sourceFindings = map[string]map[string]string{
	"docker-dependencies": {
		"Some explicit Docker network namespace references could not be resolved from the captured inventory.": "docker_namespace_unresolved",
	},
	"docker-engine": {
		"The active Docker backing was verified. Saved storage settings were unavailable or invalid.": "docker_active_backing_saved_settings_unavailable",
		"Docker engine storage settings were unavailable or invalid.":                                 "docker_storage_settings_unavailable",
		"Docker is disabled in Unraid settings.":                                                      "docker_disabled",
		"Saved Docker engine storage was read. The active backing could not be verified.":             "docker_active_backing_unverified",
	},
	"docker-templates": {
		"Saved Docker templates could not be read.":                      "docker_templates_unreadable",
		"Some saved Docker templates or settings could not be verified.": "docker_templates_incomplete",
	},
	"libvirt": {
		"Some VM definitions or status fields were unavailable or could not be validated.": "vm_definitions_incomplete",
	},
	"libvirt-dependencies": {
		"Some VM disk backing or network types cannot be resolved from the supported metadata.": "vm_backing_or_network_unresolved",
		"Some VM definitions or status fields were unavailable or could not be validated.":      "vm_definitions_incomplete",
	},
	"operator-dependencies": {
		"The operator dependency catalog could not be read.":                                                 "operator_catalog_unreadable",
		"The operator dependency catalog is invalid.":                                                        "operator_catalog_invalid",
		"No operator dependencies could be matched because current Docker inventory was unavailable.":        "operator_workloads_unavailable",
		"The Caddy route configuration could not be read.":                                                   "proxy_catalog_unreadable",
		"Some Caddy upstreams could not be matched to uniquely named containers on a shared Docker network.": "proxy_routes_unmatched",
		"Some operator dependencies could not be matched to uniquely named installed containers.":            "operator_workloads_unmatched",
	},
	"unraid-api": {
		"The local Unraid API key could not be read safely.":                           "api_key_unavailable",
		"Native Unraid API integration has not been verified for this Unraid version.": "api_version_unsupported",
		"The native Unraid API status query was incomplete.":                           "api_status_partial",
		"The native Unraid API did not return usable status observations.":             "api_status_unavailable",
		"Unraid API status could not be read.":                                         "api_status_unavailable",
	},
}

func sourceFinding(source, detail string) string {
	switch detail {
	case "Latest collection was incomplete. Showing the last complete observation.":
		if sourceGroup(source) == source && source != "other" && source != "unknown" {
			return "retained_last_complete"
		}
	case "Collector unavailable. Check component state and permissions.":
		if sourceGroup(source) == source && source != "other" && source != "unknown" {
			return "collector_unavailable"
		}
	}
	return sourceFindings[source][detail]
}

func warningTypes(warnings []string) map[string]int {
	result := map[string]int{}
	for _, warning := range warnings {
		kind := "other"
		if warning == model.VirtualShareBackingWarning {
			kind = "virtual_share_backing"
		} else if prefix, ok := strings.CutSuffix(warning, " Docker inventory entries could not be inspected within the capture limits."); ok {
			if total, err := strconv.Atoi(prefix); err == nil && total > 0 && strconv.Itoa(total) == prefix {
				kind = "docker_inspection_omissions"
			}
		}
		result[kind] = min(result[kind]+1, maxDiagnosticCount)
	}
	return result
}
