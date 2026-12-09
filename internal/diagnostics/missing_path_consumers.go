package diagnostics

import (
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/analysis"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

type missingPathConsumer uint8

// Each path is counted once, using the highest-ranked observed consumer.
const (
	noWorkloadReference missingPathConsumer = iota
	savedTemplateReference
	stoppedContainerReference
	vmReference
	otherContainerReference
	runningContainerReference
)

func missingStoragePath(attributes map[string]string) bool {
	switch attributes["storage_resolution"] {
	case "missing":
		return true
	case "virtual_share":
		return attributes[model.StorageShareBackingReasonAttribute] == model.StoragePathMissing
	default:
		return false
	}
}

func classifyMissingPathConsumer(node model.Node, relation string) missingPathConsumer {
	switch {
	case node.Kind == "container" && relation == "mounts":
		switch node.Attributes["state"] {
		case "running":
			return runningContainerReference
		case "created", "exited", "dead":
			return stoppedContainerReference
		default:
			return otherContainerReference
		}
	case node.Kind == "vm" && (relation == "disk_on" || relation == "configured_for"):
		return vmReference
	case node.Kind == "docker_template" && relation == "configured_for":
		return savedTemplateReference
	default:
		return noWorkloadReference
	}
}

func currentDockerInventory(coverage []model.Coverage, captureState string, now time.Time) bool {
	if captureState != "current" {
		return false
	}
	complete := false
	for _, row := range coverage {
		if row.Source != "docker" {
			continue
		}
		if complete || row.Status != "complete" || row.Stale ||
			(row.ObservedAt != "" && !analysis.ObservationCurrent(row.ObservedAt, now)) {
			return false
		}
		complete = true
	}
	return complete
}

func (kind missingPathConsumer) bucket(dockerCurrent bool) string {
	switch kind {
	case runningContainerReference:
		return "running_container"
	case otherContainerReference:
		return "container_other_state"
	case vmReference:
		return "vm"
	case stoppedContainerReference:
		return "stopped_container"
	case savedTemplateReference:
		if dockerCurrent {
			return "saved_template_only"
		}
		return "saved_template_unverified"
	default:
		return "no_workload_reference"
	}
}
