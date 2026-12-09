package collector

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	unraidSMARTDirectory = unraidStateDirectory + "/smart/"
	maxNativeHealthData  = 128 << 10
	maxNativePools       = 32
	maxNativeDisks       = 256
	storageHealthBudget  = 2 * time.Second
	smartCacheMaxAge     = 15 * time.Minute
)

type storageHealthReaders struct {
	run             func(context.Context, string, ...string) ([]byte, error)
	btrfs           func(context.Context, string, string) (poolTopology, bool)
	btrfsPartitions func(context.Context, [16]byte, storageMount, []poolMember) ([]string, bool)
	smart           func(context.Context, string) ([]byte, time.Time, error)
}

var nativeStorageHealth = storageHealthReaders{
	run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		// The fixed absolute binaries don't need a search path. libzfs also
		// uses PATH to launch modprobe, so it cannot auto-load a module if
		// the device disappears before its read.
		return runBounded(ctx, maxNativeHealthData, []string{"PATH=/dev/null", "LC_ALL=C", "ZFS_MODULE_TIMEOUT=0"}, name, args...)
	},
	btrfs:           readBtrfsTopology,
	btrfsPartitions: readEncryptedBtrfsPartitions,
	smart:           readNativeSMART,
}

type poolSlot struct {
	name, device string
	state        map[string]string
}

func configuredPoolSlots(name string, disks map[string]map[string]string) []poolSlot {
	var slots []poolSlot
	for slot, fields := range disks {
		if fields["type"] != "Cache" ||
			(fields["name"] != "" && fields["name"] != slot) || strings.TrimRight(slot, "0123456789") != name {
			continue
		}
		slots = append(slots, poolSlot{name: slot, device: fields["device"], state: fields})
	}
	slices.SortFunc(slots, func(a, b poolSlot) int { return strings.Compare(a.name, b.name) })
	return slots
}

func memberSlot(device string, slots []poolSlot) (poolSlot, bool) {
	var result poolSlot
	for _, slot := range slots {
		if !configuredDeviceName(slot.device) {
			continue
		}
		base := "/dev/" + slot.device
		if device != base && device != base+"1" && device != base+"p1" {
			continue
		}
		if result.name != "" {
			return poolSlot{}, false
		}
		result = slot
	}
	return result, result.name != ""
}

func poolMayBeParked(slots []poolSlot) bool {
	for _, slot := range slots {
		if !configuredDeviceName(slot.device) {
			// Missing slots have no physical device to wake.
			continue
		}
		if slot.state["spundown"] == "1" || (slot.state["spundown"] != "0" && slot.state["rotational"] != "0") {
			return true
		}
	}
	return false
}

func applyArrayAccess(node model.Node, volume storageVolume, fields map[string]string, mounts []storageMount, observedAt string) {
	if !volume.mounted || volumeMountUnresolvedReason(volume, volume.mountPoint, mounts) != "" {
		return
	}
	switch fields["status"] {
	case "DISK_DSBL", "DISK_NP_DSBL":
		node.Attributes["storage_array_access"] = "emulated"
	case "DISK_OK":
		node.Attributes["storage_array_access"] = "direct"
	default:
		return
	}
	node.Attributes["storage_topology_observed_at"] = observedAt
}

func enrichStorageHealth(ctx context.Context, graph *model.Graph, nodes map[string]model.Node,
	volumes map[string]storageVolume, disks map[string]map[string]string, mounts []storageMount, mountReason string,
	read storageRead, readers storageHealthReaders,
) {
	if readers.run == nil && readers.btrfs == nil && readers.smart == nil {
		return
	}
	captured, err := time.Parse(time.RFC3339, graph.CollectedAt)
	if err != nil {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, storageHealthBudget)
	defer cancel()
	var volumeNames []string
	for name := range volumes {
		volumeNames = append(volumeNames, name)
	}
	slices.Sort(volumeNames)
	staged := make(map[string]model.Node, len(volumes))
	var topologyEdges []model.Edge
	sawMountEvidence := false
	poolChecks, smartChecks := 0, 0
	for _, name := range volumeNames {
		volume := volumes[name]
		node, ok := nodes[volume.node.ID]
		if !ok {
			continue
		}
		node.Attributes = maps.Clone(node.Attributes)
		staged[node.ID] = node
		if node.Kind == "disk" {
			applyArrayAccess(node, volume, disks[name], mounts, graph.CollectedAt)
			sawMountEvidence = sawMountEvidence || node.Attributes["storage_array_access"] != ""
			if configuredDeviceName(disks[name]["device"]) && smartChecks < maxNativeDisks && attachNativeSMART(probeCtx, node, name, captured, readers.smart) {
				smartChecks++
			}
			continue
		}
		if probeCtx.Err() != nil || !volume.mounted || poolChecks >= maxNativePools ||
			volumeMountUnresolvedReason(volume, volume.mountPoint, mounts) != "" {
			continue
		}
		slots := configuredPoolSlots(name, disks)
		if poolMayBeParked(slots) {
			node.Attributes["storage_health"] = "standby"
			continue
		}
		poolChecks++
		topology, ok := readPoolTopology(probeCtx, volume, slots, storageVerificationMount(volume.mountPoint, mounts), readers)
		if !ok {
			node.Attributes["storage_health"] = "unknown"
			continue
		}
		sawMountEvidence = true
		node.Attributes["storage_health"] = topology.health
		if !topology.membershipUnverified && (topology.health == "healthy" || topology.health == "degraded") {
			// Pool health can be observed with a missing member. Keep this
			// timestamp separate from a complete member census or fault model.
			node.Attributes["storage_topology_observed_at"] = graph.CollectedAt
		}
		node.Attributes["storage_redundancy"] = topology.profile
		node.Attributes["storage_members"] = strconv.Itoa(topology.expected)
		matched, totalMatched := matchPoolTopology(topology, slots)
		completeMembership := totalMatched == topology.expected && len(topology.members) == topology.expected &&
			topology.expected > 0 && !topology.membershipUnverified && probeCtx.Err() == nil
		if completeMembership && (volume.filesystem != "btrfs" || topology.health != "degraded") {
			node.Attributes[model.PoolMembershipObservedAtAttribute] = graph.CollectedAt
			if topology.health == "healthy" && len(topology.faultGroups) != 0 {
				if encoded := poolFaultModelForSlots(topology, matched, name, graph.CollectedAt); encoded != "" {
					node.Attributes[model.StoragePoolFaultModelAttribute] = encoded
				}
			}
		}
		for i, member := range topology.members {
			slot := matched[i]
			if slot.name == "" {
				continue
			}
			memberID := model.StableID("disk", "pool-member", name, slot.name)
			memberNode := model.Node{
				ID: memberID, Kind: "disk", Name: slot.name,
				Attributes: map[string]string{
					"storage_device_class": "pool_member",
					"storage_health":       member.health,
					"storage_redundancy":   topology.profile,
				},
			}
			if completeMembership && probeCtx.Err() == nil && member.outcome != "" {
				memberNode.Attributes["storage_member_outcome"] = member.outcome
				memberNode.Attributes["storage_topology_observed_at"] = graph.CollectedAt
			}
			if smartChecks < maxNativeDisks && attachNativeSMART(probeCtx, memberNode, slot.name, captured, readers.smart) {
				smartChecks++
			}
			staged[memberID] = memberNode
			topologyEdges = append(topologyEdges, model.Edge{
				From: node.ID, To: memberID, Relation: "pool_member", Confidence: "observed",
				Evidence: []model.Evidence{{
					Source: model.NativePoolTopologyEvidenceSource, ObservedAt: graph.CollectedAt,
					Detail: "Native filesystem membership matched the Unraid pool slot.",
				}},
			})
		}
	}
	if sawMountEvidence {
		nextMounts, nextReason := readMountTable(ctx, read)
		if nextReason != mountReason || !slices.Equal(nextMounts, mounts) {
			// A concurrent remount prevents attributing the topology.
			// Slot-keyed cache readings do not require that mount proof.
			for id, candidate := range staged {
				if old, exists := nodes[id]; exists && candidate.Attributes["storage_smart"] != "" {
					old.Attributes["storage_smart"] = candidate.Attributes["storage_smart"]
					old.Attributes["storage_smart_observed_at"] = candidate.Attributes["storage_smart_observed_at"]
				}
			}
			return
		}
	}
	maps.Copy(nodes, staged)
	graph.Edges = append(graph.Edges, topologyEdges...)
}

func poolFaultModelForSlots(topology poolTopology, slots []poolSlot, poolName, observedAt string) string {
	fault := model.PoolFaultModel{
		Version: model.PoolFaultModelVersion, ObservedAt: observedAt,
		Groups: make([]model.PoolFaultGroup, len(topology.faultGroups)),
	}
	for i, group := range topology.faultGroups {
		fault.Groups[i].ToleratedLosses, fault.Groups[i].Exact = group.toleratedLosses, group.exact
	}
	for i, member := range topology.members {
		group := &fault.Groups[member.faultGroup]
		group.Members = append(group.Members, model.StableID("disk", "pool-member", poolName, slots[i].name))
	}
	return fault.Encode()
}

func matchPoolTopology(topology poolTopology, slots []poolSlot) ([]poolSlot, int) {
	matched := make([]poolSlot, len(topology.members))
	counts := map[string]int{}
	for i, member := range topology.members {
		if slot, ok := memberSlot(member.device, slots); ok {
			matched[i] = slot
			counts[slot.name]++
		}
	}
	total := 0
	for i, slot := range matched {
		if slot.name != "" && counts[slot.name] == 1 {
			total++
		} else {
			matched[i] = poolSlot{}
		}
	}
	return matched, total
}

func readPoolTopology(ctx context.Context, volume storageVolume, slots []poolSlot, mountID string, readers storageHealthReaders) (poolTopology, bool) {
	switch volume.filesystem {
	case "zfs":
		if readers.run == nil {
			return poolTopology{}, false
		}
		data, err := readers.run(ctx, "/usr/sbin/zpool", "status", "-LPpv", volume.node.Name)
		if err != nil {
			return poolTopology{}, false
		}
		return parseZFSStatus(data, volume.node.Name)
	case "btrfs":
		if volume.encrypted {
			if volume.encryptedBtrfs != nil && volume.encryptedBtrfs.mount.id == mountID {
				return volume.encryptedBtrfs.topology, true
			}
			return poolTopology{}, false
		}
		if readers.btrfs == nil || mountID == "" {
			return poolTopology{}, false
		}
		return readers.btrfs(ctx, volume.mountPoint, mountID)
	case "xfs", "ext4":
		// Unraid single-device pools can be verified by the visible mount.
		// Return no device prediction when multiple assignments exist.
		if len(slots) == 1 && configuredDeviceName(slots[0].device) {
			return poolTopology{health: "unknown", profile: "single", expected: 1,
				members: []poolMember{{device: "/dev/" + slots[0].device, health: "unknown", outcome: "unavailable"}}}, true
		}
	}
	return poolTopology{}, false
}

// The stock Dynamix monitor reads the same SMART cache. The file time and
// fixed categorical interpretation stay local; no command wakes a disk.
func attachNativeSMART(ctx context.Context, node model.Node, slot string, captured time.Time,
	reader func(context.Context, string) ([]byte, time.Time, error),
) bool {
	if reader == nil || ctx.Err() != nil || (!unraidStorageName.MatchString(slot) && !validPoolName(strings.TrimRight(slot, "0123456789"))) {
		return false
	}
	data, observed, err := reader(ctx, slot)
	if err == nil && !observed.IsZero() && !observed.After(captured) && captured.Sub(observed) <= smartCacheMaxAge {
		if status := parseNativeSMART(data); status != "" {
			node.Attributes["storage_smart"] = status
			node.Attributes["storage_smart_observed_at"] = observed.UTC().Format(time.RFC3339Nano)
		}
	}
	return true
}

func readNativeSMART(ctx context.Context, slot string) ([]byte, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, time.Time{}, err
	}
	name := unraidSMARTDirectory + slot
	info, err := os.Lstat(name)
	if err != nil {
		return nil, time.Time{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxNativeHealthData {
		return nil, time.Time{}, errStorageTooLarge
	}
	f, err := openPinnedRegularFile(name)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) ||
		current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return nil, time.Time{}, errStorageOpen
	}
	data, err := io.ReadAll(io.LimitReader(f, maxNativeHealthData+1))
	if err != nil || len(data) > maxNativeHealthData {
		return nil, time.Time{}, errStorageTooLarge
	}
	after, err := f.Stat()
	if err != nil || current.Size() != after.Size() || !current.ModTime().Equal(after.ModTime()) {
		return nil, time.Time{}, errStorageOpen
	}
	return data, after.ModTime(), nil
}

func parseNativeSMART(data []byte) string {
	var status string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if key, value, ok := strings.Cut(line, ":"); ok {
			value = strings.TrimSpace(value)
			switch key {
			case "SMART overall-health self-assessment test result", "SMART Health Status":
				switch value {
				case "PASSED", "OK":
					status = "passed"
				case "FAILED", "NOK":
					return "warning"
				}
			case "Critical Warning":
				if warning, err := strconv.ParseUint(value, 0, 8); err == nil && warning != 0 {
					return "warning"
				}
			}
		}
		f := strings.Fields(line)
		if len(f) >= 10 && decimal(f[0]) && strings.HasPrefix(f[2], "0x") && decimal(f[3]) && decimal(f[4]) && decimal(f[5]) {
			if f[8] == "FAILING_NOW" || ((f[1] == "Current_Pending_Sector" || f[1] == "Offline_Uncorrectable") && decimal(f[9]) && strings.Trim(f[9], "0") != "") {
				return "warning"
			}
			if status == "" {
				status = "attributes_only"
			}
		}
	}
	if scanner.Err() != nil {
		return ""
	}
	return status
}
