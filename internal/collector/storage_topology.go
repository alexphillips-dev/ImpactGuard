package collector

import (
	"bufio"
	"bytes"
	"strings"
)

type poolTopology struct {
	fsid                 [16]byte
	health               string
	profile              string
	members              []poolMember
	expected             int
	membershipUnverified bool
	faultGroups          []poolFaultGroup
}

type poolMember struct {
	device     string
	health     string
	outcome    string
	faultGroup int
}

type poolFaultGroup struct {
	toleratedLosses int
	exact           bool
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

func mapperDevicePath(name string) bool {
	if base, ok := strings.CutPrefix(name, "/dev/mapper/"); ok {
		return configuredDeviceName(base) && base != "control"
	}
	base, ok := strings.CutPrefix(name, "/dev/dm-")
	return ok && len(base) <= 10 && decimal(base)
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
		case strings.HasPrefix(value, "scan:"), strings.HasPrefix(value, "expand:"), strings.HasPrefix(value, "remove:"):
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
	for i, group := range groups {
		minMembers := map[string]int{"single": 1, "mirror": 2, "raidz1": 2, "raidz2": 3, "raidz3": 4}[group.profile]
		if len(group.members) < minMembers {
			return poolTopology{}, false
		}
		profiles = append(profiles, group.profile)
		current := !dirty && !auxiliary && topology.health == "healthy"
		if current {
			tolerated := minMembers - 1
			if group.profile == "mirror" {
				tolerated = len(group.members) - 1
			}
			topology.faultGroups = append(topology.faultGroups, poolFaultGroup{toleratedLosses: tolerated, exact: true})
		}
		for _, member := range group.members {
			if current {
				member.faultGroup = i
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
