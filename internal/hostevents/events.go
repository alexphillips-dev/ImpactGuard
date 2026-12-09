package hostevents

import (
	"encoding/json"
	"regexp"
	"strings"
)

// DockerDataRootMountPoint is the Unraid host mount verified by the Docker engine collector.
const DockerDataRootMountPoint = "/var/lib/docker"

type Event struct {
	Kind   string
	Target string
}

var workloadID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// DockerEvent reads the bounded four-string format emitted by the native
// watcher. Labels, names and daemon messages are excluded at the source.
func DockerEvent(line string) (Event, bool) {
	var fields []string
	if json.Unmarshal([]byte(line), &fields) != nil || len(fields) != 4 {
		return Event{Kind: "docker"}, true
	}
	kind, action, id, attached := fields[0], fields[1], fields[2], fields[3]
	target := ""
	switch kind {
	case "container":
		switch action {
		case "create", "destroy", "start", "die", "stop", "pause", "unpause", "restart", "rename", "update":
			if workloadID.MatchString(id) {
				target = id
			}
		default:
			return Event{}, false
		}
	case "network":
		switch action {
		case "connect", "disconnect":
			if workloadID.MatchString(attached) {
				target = attached
			}
		case "create", "destroy", "remove":
		default:
			return Event{}, false
		}
	default:
		return Event{}, false
	}
	return Event{Kind: "docker", Target: target}, true
}

func LibvirtEvent(line string) (Event, bool) {
	line, prefixed := strings.CutPrefix(line, "event '")
	kind, value, found := strings.Cut(line, "' for domain '")
	if !prefixed || !found {
		return Event{}, false
	}
	switch kind {
	case "lifecycle", "device-added", "device-removed":
	default:
		return Event{}, false
	}
	name, _, found := strings.Cut(value, "': ")
	if !found || name == "" || len(name) > 256 || strings.ContainsAny(name, "'\r\n\x00") {
		return Event{Kind: "libvirt"}, true
	}
	return Event{Kind: "libvirt", Target: name}, true
}

func ConfigEvent(dir, name string) (Event, bool) {
	switch dir {
	case "/boot/config":
		switch name {
		case "docker.cfg":
			return Event{Kind: "docker"}, true
		case "domain.cfg":
			return Event{Kind: "libvirt"}, true
		case "network.cfg", "network-rules.cfg":
			return Event{Kind: "network"}, true
		case "disk.cfg", "share.cfg", "shares":
			return Event{Kind: "storage"}, true
		}
	case "/boot/config/shares":
		if strings.HasSuffix(name, ".cfg") {
			return Event{Kind: "storage"}, true
		}
	case "/boot/config/plugins/dockerMan/templates-user":
		if strings.HasSuffix(name, ".xml") {
			return Event{Kind: "docker"}, true
		}
	case "/boot/config/plugins/impactguard":
		if strings.HasSuffix(name, ".json") {
			return Event{Kind: "configuration"}, true
		}
	case "/var/run":
		if name == "mover.pid" {
			return Event{Kind: "mover"}, true
		}
	}
	return Event{}, false
}

func HardwareEvent(message []byte) bool {
	action, subsystem := "", ""
	for _, field := range strings.Split(string(message), "\x00") {
		if value, ok := strings.CutPrefix(field, "ACTION="); ok {
			action = value
		} else if value, ok := strings.CutPrefix(field, "SUBSYSTEM="); ok {
			subsystem = value
		}
	}
	return subsystem == "block" && (action == "add" || action == "remove" || action == "change")
}

// Logs are correlation hints only. Never retain or replay a source line.
func SyslogEvent(line string) (Event, bool) {
	switch {
	case strings.Contains(line, "kernel: md:") || strings.Contains(line, "emhttpd: unmounting"):
		return Event{Kind: "array-log"}, true
	case strings.Contains(line, "kernel: BTRFS error") || strings.Contains(line, "ZFS: vdev state changed"):
		return Event{Kind: "storage-log"}, true
	}
	return Event{}, false
}
