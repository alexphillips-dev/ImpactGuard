package collector

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	unraidDisksFile  = "/usr/local/emhttp/state/disks.ini"
	unraidSharesFile = "/usr/local/emhttp/state/shares.ini"
	unraidMountInfo  = "/proc/self/mountinfo"
	maxStorageState  = 4 << 20
	maxStoragePaths  = 4096
)

var (
	unraidStorageName  = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
	unraidDataDisk     = regexp.MustCompile("^disk[1-9][0-9]*$")
	errStorageOpen     = errors.New("storage state open failed")
	errStorageTooLarge = errors.New("storage state exceeds size limit")
)

type storageRead func(context.Context, string) ([]byte, error)
type storageProbe func(string) (fs.FileInfo, error)

// CollectStorage reads emhttp state and this process's mount table. It only
// checks filesystem metadata on paths a caller already obtained from a
// collector, and only after establishing a supported local mount root.
func CollectStorage(ctx context.Context, paths []model.Node) (model.Graph, error) {
	return collectStorage(ctx, paths, readStorageState, os.Lstat)
}

func readStorageState(ctx context.Context, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, errors.Join(errStorageOpen, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxStorageState+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxStorageState {
		return nil, errStorageTooLarge
	}
	return data, nil
}

type storageVolume struct {
	node       model.Node
	filesystem string
	mountPoint string
	mounted    bool
	devices    []string
}

func collectStorage(ctx context.Context, paths []model.Node, read storageRead, probe storageProbe) (model.Graph, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	g := model.Graph{SchemaVersion: "1.0", CollectedAt: now, Origin: "unraid-storage"}
	nodes := map[string]model.Node{}
	disks, disksWarning := readStorageINI(ctx, read, unraidDisksFile, diskStateFields)
	volumes := map[string]storageVolume{}
	for section, fields := range disks {
		volume, ok := unraidVolume(section, fields)
		if ok {
			if volume.node.Kind == "pool" && volume.filesystem == "btrfs" {
				for member, device := range disks {
					if member != section && strings.TrimRight(member, "0123456789") == section && device["type"] == "Cache" {
						volume.devices = append(volume.devices, device["device"])
					}
				}
			}
			volumes[section] = volume
			nodes[volume.node.ID] = volume.node
		}
	}
	diskCoverage := stateCoverage("unraid-storage", "Unraid disk and pool inventory", disksWarning)
	if disksWarning == "unavailable" {
		diskCoverage.Reason = "storage_inventory_unavailable"
	}
	g.Coverage = append(g.Coverage, diskCoverage)

	shareState, sharesWarning := readStorageINI(ctx, read, unraidSharesFile, shareStateFields)
	shares := map[string]model.Node{}
	for name, fields := range shareState {
		if !validPathPart(name) || (fields["name"] != "" && fields["name"] != name) {
			continue
		}
		n := shareNode(name, "listed")
		for _, key := range []string{"cachePool", "cachePool2"} {
			if unraidStorageName.MatchString(fields[key]) {
				n.Attributes[key] = fields[key]
			}
		}
		switch fields["useCache"] {
		case "yes", "no", "only", "prefer":
			n.Attributes["useCache"] = fields["useCache"]
		}
		nodes[n.ID] = n
		shares[name] = n
	}
	g.Coverage = append(g.Coverage, stateCoverage("unraid-shares", "Unraid share inventory and configured storage policy", sharesWarning))

	mounts, mountReason := readMountTable(ctx, read)
	coverage := model.Coverage{Source: "storage-path-resolution", Status: "complete", Detail: "Direct paths checked against Unraid storage state and kernel mounts."}
	switch {
	case disksWarning == "unavailable":
		coverage.Status, coverage.Reason = "unavailable", "storage_inventory_unavailable"
		coverage.Detail = "Unraid disk and pool state was unavailable."
	case mountReason != "":
		coverage.Status, coverage.Reason = "unavailable", mountReason
		if len(mounts) > 0 {
			coverage.Status = "partial"
		}
		coverage.Detail = mountCoverageDetail(mountReason)
	}
	var virtual, unresolved int
	for i, p := range paths {
		if err := ctx.Err(); err != nil {
			return model.Graph{}, err
		}
		if i >= maxStoragePaths {
			if coverage.Status == "complete" {
				coverage.Status, coverage.Reason = "partial", "storage_path_limit"
				coverage.Detail = "The storage path inspection limit was reached."
			}
			break
		}
		if p.Kind != "storage_path" || p.ID == "" || strings.TrimSpace(p.Name) == "" {
			continue
		}
		target, relation, resolution, evidence := storagePath(p.Name, volumes, shares, mounts, probe)
		switch resolution {
		case "virtual_share":
			virtual++
		case "unresolved":
			unresolved++
		}
		p.Attributes = storagePathAttributes(p.Attributes, resolution)
		nodes[p.ID] = p
		if relation == "" || p.ID == target.ID {
			continue
		}
		nodes[target.ID] = target
		evidence.ObservedAt = now
		g.Edges = append(g.Edges, model.Edge{
			From: p.ID, To: target.ID, Relation: relation, Confidence: "observed", Evidence: []model.Evidence{evidence},
		})
	}
	if coverage.Status == "complete" && (virtual > 0 || unresolved > 0 || disksWarning != "") {
		coverage.Status, coverage.Reason = "partial", "storage_backing_unresolved"
		coverage.Detail = "Some configured paths have virtual backing or unresolved physical ownership."
	}
	if virtual > 0 {
		g.Warnings = append(g.Warnings, model.VirtualShareBackingWarning)
	}
	g.Coverage = append(g.Coverage, coverage)
	for _, n := range nodes {
		g.Nodes = append(g.Nodes, n)
	}
	g.Normalize()
	return g, g.Validate()
}

func mountCoverageDetail(reason string) string {
	switch reason {
	case "mountinfo_open_failed":
		return "The kernel mount table could not be opened."
	case "mountinfo_access_denied":
		return "Access to the kernel mount table was denied."
	case "mountinfo_read_failed":
		return "The kernel mount table could not be read."
	case "mountinfo_too_large":
		return "The kernel mount table exceeded the total size limit."
	case "mountinfo_empty":
		return "The kernel mount table was empty."
	case "mountinfo_line_too_long":
		return "A kernel mount table record exceeded the size limit."
	case "mountinfo_partial":
		return "Some mount records could not verify physical storage. ImpactGuard checked paths outside the affected mounts."
	default:
		return "ImpactGuard could not verify physical storage from the kernel mount records."
	}
}

func stateCoverage(source, subject, warning string) model.Coverage {
	switch warning {
	case "unavailable":
		return model.Coverage{Source: source, Status: "unavailable", Detail: subject + " could not be read."}
	case "partial":
		return model.Coverage{Source: source, Status: "partial", Detail: subject + " contained malformed or conflicting records."}
	default:
		return model.Coverage{Source: source, Status: "complete", Detail: subject + " was read."}
	}
}

func unraidVolume(name string, fields map[string]string) (storageVolume, bool) {
	if !unraidStorageName.MatchString(name) || (fields["name"] != "" && fields["name"] != name) {
		return storageVolume{}, false
	}
	var kind string
	switch fields["type"] {
	case "Data":
		if !unraidDataDisk.MatchString(name) || strings.HasPrefix(fields["status"], "DISK_NP") {
			return storageVolume{}, false
		}
		kind = "disk"
	case "Cache":
		// WebGUI groups numbered cache members under the base pool name.
		if name != strings.TrimRight(name, "0123456789") || reservedVolume(name) {
			return storageVolume{}, false
		}
		kind = "pool"
	default:
		return storageVolume{}, false
	}
	expected := "/mnt/" + name
	fstype := strings.TrimPrefix(fields["fsType"], "luks:")
	state := "unknown"
	if fields["fsStatus"] == "Mounted" {
		state = "mounted"
	} else if fields["fsStatus"] == "Unmounted" || fields["fsStatus"] == "Not mounted" || fields["fsStatus"] == "-" {
		state = "unmounted"
	}
	attrs := map[string]string{"mount_state": state, "mount_point": expected}
	if localFileSystem(fstype) {
		attrs["filesystem"] = fstype
	}
	n := model.Node{ID: model.StableID(kind, name), Kind: kind, Name: name, Attributes: attrs}
	return storageVolume{
		node: n, filesystem: fstype, mountPoint: expected,
		mounted: state == "mounted" && localFileSystem(fstype) && (fields["fsMountpoint"] == "" || fields["fsMountpoint"] == expected),
		devices: []string{fields["device"]},
	}, true
}

func reservedVolume(name string) bool {
	switch strings.ToLower(name) {
	case "user", "user0", "disks", "remotes", "rootshare", "addons", "recyclebin", "flash", "disk", "parity":
		return true
	default:
		return false
	}
}

func localFileSystem(name string) bool {
	switch name {
	case "xfs", "btrfs", "zfs", "ext4":
		return true
	default:
		return false
	}
}

func shareNode(name, inventory string) model.Node {
	return model.Node{
		ID: model.StableID("share", name), Kind: "share", Name: name,
		Attributes: map[string]string{"backing": "virtual", "inventory": inventory},
	}
}

func storagePath(name string, volumes map[string]storageVolume, shares map[string]model.Node, mounts []storageMount, probe storageProbe) (model.Node, string, string, model.Evidence) {
	unresolved := model.Evidence{}
	if !cleanHostPath(name) || !strings.HasPrefix(name, "/mnt/") {
		return model.Node{}, "", "unresolved", unresolved
	}
	parts := strings.Split(strings.TrimPrefix(name, "/mnt/"), "/")
	first := parts[0]
	if first == "user" || first == "user0" {
		if len(parts) < 2 || !validPathPart(parts[1]) {
			return model.Node{}, "", "unresolved", unresolved
		}
		share, ok := shares[parts[1]]
		if !ok {
			share = shareNode(parts[1], "reference_only")
		}
		return share, "within_share", "virtual_share", model.Evidence{
			Source: "Unraid user share path", Detail: "Configured path uses the " + first + " virtual share view.",
		}
	}
	volume, exists := volumes[first]
	if !exists || !volume.mounted || !volumeOwnsMount(volume, name, mounts) {
		return model.Node{}, "", "unresolved", unresolved
	}
	switch inspectLocalPath(name, probe) {
	case "missing":
		return model.Node{}, "", "missing", unresolved
	case "unresolved":
		return model.Node{}, "", "unresolved", unresolved
	}
	return volume.node, "hosted_on", "verified", model.Evidence{
		Source: "Unraid disks.ini and kernel mount table", Detail: "The local " + volume.filesystem + " mount at " + volume.mountPoint + " covers the configured path; no symlinks were found.",
	}
}

func cleanHostPath(name string) bool {
	return len(name) <= 4096 && path.IsAbs(name) && path.Clean(name) == name && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func validPathPart(name string) bool {
	return len(name) <= 255 && strings.TrimSpace(name) != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\") && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func inspectLocalPath(name string, probe storageProbe) string {
	parent := ""
	parts := strings.Split(strings.TrimPrefix(name, "/"), "/")
	for i, part := range parts {
		parent += "/" + part
		info, err := probe(parent)
		switch {
		case errors.Is(err, fs.ErrNotExist) && i >= 2:
			return "missing"
		case err != nil || info.Mode()&fs.ModeSymlink != 0:
			return "unresolved"
		case i+1 < len(parts) && !info.IsDir():
			return "unresolved"
		}
	}
	return "verified"
}

func storagePathAttributes(previous map[string]string, resolution string) map[string]string {
	attrs := make(map[string]string, len(previous)+1)
	for key, value := range previous {
		attrs[key] = value
	}
	attrs["storage_resolution"] = resolution
	return attrs
}
