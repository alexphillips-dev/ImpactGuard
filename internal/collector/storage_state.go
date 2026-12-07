package collector

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

var diskStateFields = map[string]bool{
	"name": true, "type": true, "status": true, "device": true, "fsType": true,
	"fsMountpoint": true, "fsStatus": true,
}

var shareStateFields = map[string]bool{
	"name": true, "useCache": true, "cachePool": true, "cachePool2": true,
}

// emhttp state uses quoted INI sections and assignments. Only fields used for
// inventory and provenance are decoded. Hardware IDs, comments and settings
// outside these allowlists are not retained.
func readStorageINI(ctx context.Context, read storageRead, file string, allowed map[string]bool) (map[string]map[string]string, string) {
	data, err := read(ctx, file)
	if err != nil || len(data) > maxStorageState || !utf8.Valid(data) {
		return nil, "unavailable"
	}
	sections := map[string]map[string]string{}
	conflicts := map[string]bool{}
	warning := ""
	var current string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") {
			current = ""
			if !strings.HasPrefix(line, "[\"") || !strings.HasSuffix(line, "\"]") || len(line) <= 4 {
				warning = "partial"
				continue
			}
			name := line[2 : len(line)-2]
			if !validPathPart(name) || strings.ContainsRune(name, '"') {
				warning = "partial"
				continue
			}
			if _, duplicate := sections[name]; duplicate || conflicts[name] {
				conflicts[name] = true
				delete(sections, name)
				warning = "partial"
				continue
			}
			current = name
			sections[name] = map[string]string{}
			continue
		}
		if current == "" {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !allowed[key] {
			continue
		}
		_, repeated := sections[current][key]
		if !ok || repeated || len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' || strings.ContainsRune(raw[1:len(raw)-1], '"') {
			conflicts[current] = true
			delete(sections, current)
			current = ""
			warning = "partial"
			continue
		}
		sections[current][key] = raw[1 : len(raw)-1]
	}
	if scanner.Err() != nil {
		return nil, "unavailable"
	}
	return sections, warning
}

type storageMount struct {
	point      string
	root       string
	filesystem string
	source     string
}

var mountEscapes = strings.NewReplacer(
	"\\"+"040", " ", "\\"+"011", "\t", "\\"+"012", "\n", "\\"+"134", "\\",
)

func parseMountTable(data []byte) ([]storageMount, error) {
	if len(data) == 0 || len(data) > maxStorageState {
		return nil, errors.New("invalid mount table size")
	}
	mounts := []storageMount{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		left, right, ok := strings.Cut(scanner.Text(), " - ")
		base, fsDetails := strings.Fields(left), strings.Fields(right)
		if !ok || len(base) < 6 || len(fsDetails) < 3 || !strings.HasPrefix(base[3], "/") || !strings.HasPrefix(base[4], "/") {
			return nil, errors.New("invalid mount table record")
		}
		mounts = append(mounts, storageMount{
			point: mountEscapes.Replace(base[4]), root: mountEscapes.Replace(base[3]),
			filesystem: fsDetails[0], source: mountEscapes.Replace(fsDetails[1]),
		})
	}
	return mounts, scanner.Err()
}

func volumeOwnsMount(volume storageVolume, target string, mounts []storageMount) bool {
	found := false
	seen := map[string]bool{}
	for _, m := range mounts {
		if m.point != volume.mountPoint && !strings.HasPrefix(m.point, volume.mountPoint+"/") {
			continue
		}
		if m.point != target && !strings.HasPrefix(target, m.point+"/") {
			continue
		}
		if seen[m.point] || m.filesystem != volume.filesystem || m.root != "/" {
			return false
		}
		seen[m.point] = true
		if m.point == volume.mountPoint {
			if !matchesVolumeSource(volume, m.source) {
				return false
			}
			found = true
			continue
		}
		// A nested mount is only attributable if it is a dataset in the
		// proven ZFS pool. A local or remote bind, an alien dataset, and
		// an unrelated filesystem mounted below a volume are unresolved.
		if m.filesystem != "zfs" || !strings.HasPrefix(m.source, volume.node.Name+"/") {
			return false
		}
	}
	return found
}

func matchesVolumeSource(volume storageVolume, source string) bool {
	if volume.filesystem == "zfs" {
		return source == volume.node.Name
	}
	if volume.node.Kind == "disk" {
		md := "/dev/md" + strings.TrimPrefix(volume.node.Name, "disk")
		return source == md+"p1"
	}
	for _, device := range volume.devices {
		if unraidStorageName.MatchString(device) {
			devicePath := "/dev/" + device
			if source == devicePath+"1" || source == devicePath+"p1" {
				return true
			}
		}
	}
	return false
}
