package collector

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

var diskStateFields = map[string]bool{
	"name": true, "type": true, "status": true, "device": true, "fsType": true,
	"fsMountpoint": true, "fsStatus": true, "spundown": true, "rotational": true,
}

var shareStateFields = map[string]bool{
	"name": true, "useCache": true, "cachePool": true, "cachePool2": true, "exclusive": true,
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
			warning = "partial"
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !allowed[key] {
			continue
		}
		_, repeated := sections[current][key]
		valid := ok && !repeated && len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"'
		var value string
		if valid {
			value = raw[1 : len(raw)-1]
			valid = !strings.ContainsRune(value, '"') && (key != "name" || value == "" || value == current)
		}
		if !valid {
			conflicts[current] = true
			delete(sections, current)
			current = ""
			warning = "partial"
			continue
		}
		sections[current][key] = value
	}
	if scanner.Err() != nil {
		return nil, "unavailable"
	}
	return sections, warning
}

type storageMount struct {
	id         string
	parentID   string
	device     string
	point      string
	root       string
	filesystem string
	source     string
	uncertain  bool
}

const maxMountInfoRecord = 1 << 20

var mountEscapes = map[string]byte{
	"040": ' ', "011": '\t', "012": '\n', "134": '\\', "043": '#',
}

func readMountTable(ctx context.Context, read storageRead) ([]storageMount, string) {
	data, err := read(ctx, unraidMountInfo)
	switch {
	case err == nil:
		return parseMountTable(data)
	case errors.Is(err, fs.ErrPermission):
		return nil, "mountinfo_access_denied"
	case errors.Is(err, errStorageOpen):
		return nil, "mountinfo_open_failed"
	case errors.Is(err, errStorageTooLarge):
		return nil, "mountinfo_too_large"
	default:
		return nil, "mountinfo_read_failed"
	}
}

func parseMountTable(data []byte) ([]storageMount, string) {
	if len(data) > maxStorageState {
		return nil, "mountinfo_too_large"
	}
	if len(data) == 0 {
		return nil, "mountinfo_empty"
	}
	var mounts []storageMount
	var reason string
	var validRecords int
	for len(data) > 0 {
		var line []byte
		line, data, _ = bytes.Cut(data, []byte{'\n'})
		tooLong := len(line) > maxMountInfoRecord
		if tooLong {
			line = line[:maxMountInfoRecord]
		}
		m := parseMountRecord(string(line), tooLong)
		if m.point == "" {
			// Without a trustworthy mount point this record could cover any
			// path. Earlier records alone cannot establish physical ownership.
			if tooLong {
				return nil, "mountinfo_line_too_long"
			}
			return nil, "mountinfo_parse_failed"
		}
		if m.uncertain && m.point != "/" && m.point != "/mnt" && !strings.HasPrefix(m.point, "/mnt/") {
			// Managed storage and user shares are below /mnt. This mount's
			// known point cannot hide managed storage, but can hide an
			// external mount. Retain it only as a scope boundary.
			mounts = append(mounts, m)
			continue
		}
		if !m.uncertain {
			validRecords++
		} else if tooLong {
			reason = "mountinfo_line_too_long"
		} else if reason == "" {
			reason = "mountinfo_partial"
		}
		mounts = append(mounts, m)
	}
	if validRecords == 0 {
		if reason == "" || reason == "mountinfo_partial" {
			return nil, "mountinfo_parse_failed"
		}
		return nil, reason
	}
	return mounts, reason
}

func parseMountRecord(line string, tooLong bool) storageMount {
	// Linux uses literal ASCII spaces between fields and escapes whitespace
	// within the mount point. Unicode whitespace can be part of a path.
	base := strings.SplitN(line, " ", 7)
	if len(base) < 6 || (tooLong && len(base) != 7) || !mountNumber(base[0]) || !mountNumber(base[1]) {
		return storageMount{}
	}
	major, minor, _ := strings.Cut(base[2], ":")
	if !mountNumber(major) || !mountNumber(minor) || !mountOptions(base[5]) {
		return storageMount{}
	}
	point, pointOK := mountPath(base[4])
	if !pointOK {
		return storageMount{}
	}
	m := storageMount{id: base[0], parentID: base[1], device: base[2], point: point, uncertain: true}
	if tooLong || len(base) != 7 {
		return m
	}
	// Linux can emit a namespace-relative or deleted filesystem root. The
	// separate mount point still bounds the paths that this mount could cover.
	root, rootOK := mountPath(base[3])
	if !rootOK {
		return m
	}
	// Unknown optional tags are permitted. Only the required fields on the
	// right of the separator are used as evidence.
	details := base[6]
	if strings.HasPrefix(details, "- ") {
		details = details[2:]
	} else {
		var ok bool
		_, details, ok = strings.Cut(details, " - ")
		if !ok {
			return m
		}
	}
	fields := strings.SplitN(details, " ", 3)
	if len(fields) != 3 || fields[0] == "" || fields[1] == "" || !mountOptions(fields[2]) {
		return m
	}
	filesystem, fsOK := decodeMountField(fields[0])
	source, sourceOK := decodeMountField(fields[1])
	if !fsOK || !sourceOK {
		return m
	}
	m.root, m.filesystem, m.source, m.uncertain = root, filesystem, source, false
	return m
}

func mountNumber(field string) bool {
	return field != "" && strings.Trim(field, "0123456789") == ""
}

func mountOptions(field string) bool {
	mode, _, _ := strings.Cut(field, ",")
	return mode == "rw" || mode == "ro"
}

func mountPath(field string) (string, bool) {
	name, valid := decodeMountField(field)
	return name, valid && path.IsAbs(name) && path.Clean(name) == name
}

func decodeMountField(field string) (string, bool) {
	if strings.ContainsAny(field, "\x00\t\n") {
		return "", false
	}
	i := strings.IndexByte(field, '\\')
	if i < 0 {
		return field, true
	}
	var decoded strings.Builder
	decoded.Grow(len(field))
	for i >= 0 {
		decoded.WriteString(field[:i])
		field = field[i+1:]
		if len(field) < 3 {
			return "", false
		}
		value, ok := mountEscapes[field[:3]]
		if !ok {
			return "", false
		}
		decoded.WriteByte(value)
		field = field[3:]
		i = strings.IndexByte(field, '\\')
	}
	decoded.WriteString(field)
	return decoded.String(), true
}

// Unraid 7.4.1 binds /mnt onto itself during startup before mounting
// storage. Require the original directory on the same root filesystem,
// then use the bind's mount ID to check visibility of direct children.
func storageMountParent(mounts []storageMount) (string, bool) {
	var root, bind *storageMount
	rootCount := 0
	for i := range mounts {
		mount := &mounts[i]
		switch mount.point {
		case "/":
			root, rootCount = mount, rootCount+1
		case "/mnt":
			if bind != nil {
				return "", false
			}
			bind = mount
		}
	}
	if bind == nil {
		return "", true
	}
	if rootCount != 1 || root.uncertain || root.root != "/" || bind.uncertain || bind.root != "/mnt" ||
		bind.id == root.id || bind.parentID != root.id || bind.device != root.device ||
		bind.filesystem != root.filesystem || bind.source != root.source {
		return "", false
	}
	return bind.id, true
}

func volumeMountUnresolvedReason(volume storageVolume, target string, mounts []storageMount) string {
	return checkVolumeMounts(volume, target, mounts, func(mount storageMount) bool {
		return matchesVolumeSource(volume, mount)
	})
}

func omittedMountedArraySlot(volumes map[string]storageVolume, mounts []storageMount) bool {
	for _, mount := range mounts {
		slot, direct := strings.CutPrefix(mount.point, "/mnt/")
		if !direct || !unraidDataDisk.MatchString(slot) || mount.uncertain || !localFileSystem(mount.filesystem) {
			continue
		}
		if _, listed := volumes[slot]; listed {
			continue
		}
		partition := arraySlotPartition(slot)
		sourceMatches := func(mount storageMount) bool {
			return mount.source == "/dev/"+partition || mount.source == "/dev/mapper/"+partition
		}
		// A mount named diskN alone is insufficient. Require the actual
		// array slot device and verify that the mount is visible.
		volume := storageVolume{mountPoint: mount.point, filesystem: mount.filesystem}
		if sourceMatches(mount) && checkVolumeMounts(volume, mount.point, mounts, sourceMatches) == "" {
			return true
		}
	}
	return false
}

func arraySlotPartition(slot string) string {
	return "md" + strings.TrimPrefix(slot, "disk") + "p1"
}

func checkVolumeMounts(volume storageVolume, target string, mounts []storageMount, matchSource func(storageMount) bool) string {
	if len(mounts) == 0 {
		return model.StorageMountTableUnavailable
	}
	parentID, parentVerified := storageMountParent(mounts)
	if !parentVerified {
		return model.StorageMountScopeUncertain
	}
	found := false
	seen := map[string]bool{}
	for _, m := range mounts {
		if m.point != "/" && m.point != target && !strings.HasPrefix(target, m.point+"/") {
			continue
		}
		if m.uncertain || seen[m.point] {
			return model.StorageMountScopeUncertain
		}
		seen[m.point] = true
		if m.point == "/" || m.point == "/mnt" {
			continue
		}
		if m.point != volume.mountPoint && !strings.HasPrefix(m.point, volume.mountPoint+"/") {
			// An intervening mount above the expected volume root could
			// hide the recorded mount. Its visibility is unverified.
			return model.StorageMountScopeUncertain
		}
		if m.filesystem != volume.filesystem || m.root != "/" {
			return model.StorageMountBackingMismatch
		}
		if m.point == volume.mountPoint {
			if parentID != "" && m.parentID != parentID {
				return model.StorageMountScopeUncertain
			}
			if !matchSource(m) {
				return model.StorageMountBackingMismatch
			}
			found = true
			continue
		}
		// A nested mount is only attributable if it is a dataset in the
		// proven ZFS pool. A local or remote bind, an alien dataset, and
		// an unrelated filesystem mounted below a volume are unresolved.
		if m.filesystem != "zfs" || !strings.HasPrefix(m.source, volume.node.Name+"/") {
			return model.StorageMountBackingMismatch
		}
	}
	if !found {
		return model.StorageMountNotFound
	}
	return ""
}

func matchesVolumeSource(volume storageVolume, mount storageMount) bool {
	source := mount.source
	if volume.filesystem == "zfs" {
		return source == volume.node.Name
	}
	if volume.node.Kind == "disk" {
		partition := arraySlotPartition(volume.node.Name)
		if volume.encrypted && (volume.filesystem == "xfs" || volume.filesystem == "ext4") {
			return source == "/dev/mapper/"+partition
		}
		return source == "/dev/"+partition
	}
	if volume.encrypted && volume.filesystem == "btrfs" {
		return volume.encryptedBtrfs != nil && volume.encryptedBtrfs.mount == mount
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
