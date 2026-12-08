package collector

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"
)

type poolTopology struct {
	health   string
	profile  string
	members  []poolMember
	expected int
}

type poolMember struct {
	device  string
	health  string
	outcome string
}

type zfsDataVdev struct {
	profile string
	members []poolMember
}

func nativePoolHealth(value string) string {
	switch value {
	case "ONLINE":
		return "healthy"
	case "DEGRADED":
		return "degraded"
	case "FAULTED", "UNAVAIL", "OFFLINE", "REMOVED", "SUSPENDED":
		return "unavailable"
	default:
		return ""
	}
}

func configuredDeviceName(s string) bool {
	return unraidStorageName.MatchString(s)
}

// Compartment paths and arbitrary aliases do not prove a disk-slot identity.
func topologyDevice(s string) bool {
	base, ok := strings.CutPrefix(s, "/dev/")
	return ok && configuredDeviceName(base)
}

func poolVdevProfile(s string) string {
	prefix, index, ok := strings.Cut(s, "-")
	if !ok || !decimal(index) {
		return ""
	}
	switch prefix {
	case "mirror", "raidz1", "raidz2", "raidz3":
		return prefix
	case "raidz":
		return "raidz1"
	default:
		return ""
	}
}

func decimal(s string) bool {
	if s == "" {
		return false
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func nativeIndent(s string) int {
	width := 0
	for _, ch := range s {
		switch ch {
		case ' ':
			width++
		case '\t':
			width = (width/8 + 1) * 8
		default:
			return width
		}
	}
	return width
}

func summarizeProfiles(profiles []string) string {
	if len(profiles) == 0 {
		return "unknown"
	}
	for _, profile := range profiles[1:] {
		if profile != profiles[0] {
			return "mixed"
		}
	}
	return profiles[0]
}

// parseZFSStatus reads the data-vdev tree of zpool status -LPv. Auxiliary
// allocations and unsupported trees leave the failure outcome conditional.
func parseZFSStatus(data []byte, pool string) (poolTopology, bool) {
	var topology poolTopology
	var groups []zfsDataVdev
	seen := map[string]bool{}
	var seenPool, inConfig, seenHeader, seenRoot, seenErrors, auxiliary, dirty, auxiliarySection bool
	rootIndent, dataIndent, childIndent := -1, -1, -1
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		value := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(value, "pool:"):
			if strings.TrimSpace(strings.TrimPrefix(value, "pool:")) != pool || seenPool || inConfig {
				return poolTopology{}, false
			}
			seenPool = true
		case strings.HasPrefix(value, "state:"):
			if !seenPool || topology.health != "" {
				return poolTopology{}, false
			}
			topology.health = nativePoolHealth(strings.TrimSpace(strings.TrimPrefix(value, "state:")))
			if topology.health == "" {
				return poolTopology{}, false
			}
		case strings.HasPrefix(value, "scan:"):
			dirty = dirty || strings.Contains(value, "in progress")
		case value == "config:":
			inConfig = true
		case strings.HasPrefix(value, "errors:"):
			seenErrors = true
			dirty = dirty || value != "errors: No known data errors"
		case inConfig && value != "":
			f := strings.Fields(value)
			if !seenHeader {
				seenHeader = len(f) == 5 && f[0] == "NAME" && f[1] == "STATE" && f[2] == "READ" && f[3] == "WRITE" && f[4] == "CKSUM"
				if !seenHeader {
					return poolTopology{}, false
				}
				continue
			}
			indent := nativeIndent(line)
			if !seenRoot {
				if len(f) < 5 || f[0] != pool || nativePoolHealth(f[1]) != topology.health {
					return poolTopology{}, false
				}
				seenRoot, rootIndent = true, indent
			}
			if len(f) == 1 {
				switch f[0] {
				case "logs", "special", "dedup", "cache", "spares":
					auxiliary, auxiliarySection = true, true
					continue
				default:
					return poolTopology{}, false
				}
			}
			if auxiliarySection {
				continue
			}
			if len(f) < 5 || nativePoolHealth(f[1]) == "" || !decimal(f[2]) || !decimal(f[3]) || !decimal(f[4]) {
				return poolTopology{}, false
			}
			dirty = dirty || f[1] != "ONLINE" || f[2] != "0" || f[3] != "0" || f[4] != "0"
			if f[0] == pool && indent == rootIndent {
				continue
			}
			if indent <= rootIndent {
				return poolTopology{}, false
			}
			if dataIndent < 0 {
				dataIndent = indent
			}
			if indent == dataIndent {
				childIndent = -1
				profile := poolVdevProfile(f[0])
				if profile != "" {
					groups = append(groups, zfsDataVdev{profile: profile})
					continue
				}
				groups = append(groups, zfsDataVdev{profile: "single"})
			} else if len(groups) == 0 || indent < dataIndent || groups[len(groups)-1].profile == "single" ||
				childIndent >= 0 && indent != childIndent {
				return poolTopology{}, false
			} else {
				childIndent = indent
			}
			if !topologyDevice(f[0]) {
				// A missing leaf may be represented by its numeric GUID.
				if !decimal(f[0]) || f[1] == "ONLINE" {
					return poolTopology{}, false
				}
				f[0] = ""
			}
			if f[0] != "" && seen[f[0]] {
				return poolTopology{}, false
			}
			seen[f[0]] = true
			group := &groups[len(groups)-1]
			group.members = append(group.members, poolMember{device: f[0], health: nativePoolHealth(f[1])})
		}
		if seenErrors {
			break
		}
	}
	if scanner.Err() != nil || !seenRoot || !seenErrors || len(groups) == 0 {
		return poolTopology{}, false
	}
	var profiles []string
	for _, group := range groups {
		minMembers := map[string]int{"single": 1, "mirror": 2, "raidz1": 2, "raidz2": 3, "raidz3": 4}[group.profile]
		if len(group.members) < minMembers {
			return poolTopology{}, false
		}
		profiles = append(profiles, group.profile)
		for _, member := range group.members {
			if !dirty && !auxiliary && topology.health == "healthy" {
				member.outcome = "available"
				if group.profile == "single" {
					member.outcome = "unavailable"
				}
			}
			topology.members = append(topology.members, member)
		}
	}
	topology.expected = len(topology.members)
	topology.profile = summarizeProfiles(profiles)
	if topology.health == "healthy" && dirty {
		topology.health = "warning"
	}
	return topology, true
}

// parseBtrfsShow identifies the actual filesystem devices and distinguishes
// absent devices without retaining their UUID or configured hardware IDs.
func parseBtrfsShow(data []byte) (poolTopology, bool) {
	result := poolTopology{health: "unknown", profile: "unknown"}
	seenIDs, seenPaths := map[string]bool{}, map[string]bool{}
	missing := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		switch {
		case len(f) == 0:
		case len(f) >= 3 && f[0] == "Total" && f[1] == "devices":
			if result.expected != 0 {
				return poolTopology{}, false
			}
			count, err := strconv.Atoi(f[2])
			if err != nil || count < 1 || count > 256 {
				return poolTopology{}, false
			}
			result.expected = count
		case f[0] == "devid":
			if len(f) < 8 || !decimal(f[1]) || f[2] != "size" || !decimal(f[3]) || f[4] != "used" ||
				!decimal(f[5]) || f[6] != "path" || seenIDs[f[1]] {
				return poolTopology{}, false
			}
			seenIDs[f[1]] = true
			device := f[7]
			if device == "missing" || device == "<missing>" || f[3] == "0" {
				missing = true
				result.members = append(result.members, poolMember{health: "unavailable"})
				continue
			}
			if len(f) != 8 || !topologyDevice(device) || seenPaths[device] {
				return poolTopology{}, false
			}
			seenPaths[device] = true
			result.members = append(result.members, poolMember{device: device, health: "unknown"})
		case strings.EqualFold(strings.TrimSpace(scanner.Text()), "*** Some devices missing"):
			missing = true
		}
	}
	if scanner.Err() != nil || result.expected == 0 || len(result.members) == 0 ||
		len(result.members) > result.expected || len(result.members) < result.expected && !missing {
		return poolTopology{}, false
	}
	if missing {
		result.health = "degraded"
	}
	return result, true
}

func parseBtrfsProfiles(data []byte) (string, int) {
	classes := map[string]bool{}
	var profiles []string
	replicated, minimum := true, 2
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		class, body, ok := strings.Cut(strings.TrimSpace(scanner.Text()), ",")
		if !ok || class == "GlobalReserve" {
			continue
		}
		profile, counts, ok := strings.Cut(body, ":")
		if !ok || !strings.HasPrefix(strings.TrimSpace(counts), "total=") {
			return "unknown", 0
		}
		switch class {
		case "Data", "Metadata", "System":
			classes[class] = true
		case "Data+Metadata":
			classes["Data"], classes["Metadata"] = true, true
		default:
			return "unknown", 0
		}
		profile = strings.ToLower(strings.TrimSpace(profile))
		switch profile {
		case "raid1":
		case "raid1c3":
			minimum = max(minimum, 3)
		case "raid1c4", "raid10":
			minimum = max(minimum, 4)
		case "single", "dup", "raid0", "raid5", "raid6":
			replicated = false
		default:
			return "unknown", 0
		}
		profiles = append(profiles, profile)
	}
	if scanner.Err() != nil || !classes["Data"] || !classes["Metadata"] || !classes["System"] {
		return "unknown", 0
	}
	summary := summarizeProfiles(profiles)
	if !replicated {
		minimum = 0
	}
	return summary, minimum
}

// The five persistent Btrfs error counters can be read on a mounted pool.
// Missing rows, a foreign device or any nonzero counter make a positive
// survival estimate ineligible.
func btrfsCountersClean(data []byte, members []poolMember) (clean, valid bool) {
	known := make(map[string]bool, len(members))
	for _, member := range members {
		known[member.device] = true
	}
	seen := make(map[[2]string]bool, len(members)*5)
	clean = true
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		if len(f) == 0 {
			continue
		}
		if len(f) != 2 || !decimal(f[1]) {
			return false, false
		}
		device, counter, ok := strings.Cut(f[0], "].")
		device = strings.TrimPrefix(device, "[")
		if !ok || !known[device] {
			return false, false
		}
		switch counter {
		case "write_io_errs", "read_io_errs", "flush_io_errs", "corruption_errs", "generation_errs":
		default:
			return false, false
		}
		key := [2]string{device, counter}
		if seen[key] {
			return false, false
		}
		clean = clean && f[1] == "0"
		seen[key] = true
	}
	return clean, scanner.Err() == nil && len(seen) == len(members)*5
}
