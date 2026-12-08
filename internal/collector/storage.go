package collector

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strconv"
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
	maxBackingChecks = 4096
)

var (
	unraidStorageName  = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
	unraidDataDisk     = regexp.MustCompile("^disk[1-9][0-9]*$")
	errStorageOpen     = errors.New("storage state open failed")
	errStorageTooLarge = errors.New("storage state exceeds size limit")
)

type storageRead func(context.Context, string) ([]byte, error)
type storageProbe func(string) (fs.FileInfo, error)
type storageReadPathMetadata func(string) (string, error)

// CollectStorage reads emhttp state and this process's mount table. It checks
// metadata for collected paths and bounded share descendants after establishing
// a supported local mount root.
func CollectStorage(ctx context.Context, paths []model.Node) (model.Graph, error) {
	return collectStorageWithReaders(ctx, paths, readStorageState, storageLstat, storageReadlink, readShareLocations, storageVerificationReaders, nativeStorageHealth)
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
	encrypted  bool
	devices    []string
}

type storagePathResult struct {
	target     model.Node
	relation   string
	confidence string
	resolution string
	reason     string
	evidence   model.Evidence
	entryMode  fs.FileMode
	parent     string
	missing    string
	symlink    string
	resolved   string
	mountKind  string
	mountPoint string
}

func collectStorage(ctx context.Context, paths []model.Node, read storageRead, probe storageProbe, readLink, readLocations storageReadPathMetadata) (model.Graph, error) {
	return collectStorageWithVerification(ctx, paths, read, probe, readLink, readLocations, storageFileReaders{})
}

func collectStorageWithVerification(ctx context.Context, paths []model.Node, read storageRead, probe storageProbe,
	readLink, readLocations storageReadPathMetadata, verification storageFileReaders,
) (model.Graph, error) {
	return collectStorageWithReaders(ctx, paths, read, probe, readLink, readLocations, verification, storageHealthReaders{})
}

func collectStorageWithReaders(ctx context.Context, paths []model.Node, read storageRead, probe storageProbe,
	readLink, readLocations storageReadPathMetadata, verification storageFileReaders, health storageHealthReaders,
) (model.Graph, error) {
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
		if fields["exclusive"] == "yes" {
			n.Attributes["exclusive"] = "yes"
		}
		for _, key := range []string{"cachePool", "cachePool2"} {
			if unraidStorageName.MatchString(fields[key]) {
				n.Attributes[key] = fields[key]
			}
		}
		switch fields["useCache"] {
		case "yes", "no", "only", "prefer":
			n.Attributes["useCache"] = fields["useCache"]
		}
		attachSharePolicy(n.Attributes, disks)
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
	var verificationPaths []string
	remainingBackingChecks := maxBackingChecks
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
		result := storagePath(p.Name, volumes, disksWarning == "", shares, mounts, probe)
		if result.reason == model.StorageSymlink {
			result = resolveStorageAlias(p.Name, result, volumes, mounts, probe, readLink)
		}
		if result.reason == model.StorageOutsideManaged || result.reason == model.StorageMountBackingMismatch {
			if external := externalStorageMount(p.Name, mounts); external.mountKind != "" {
				root, _, _ := strings.Cut(strings.TrimPrefix(p.Name, "/mnt/"), "/")
				volume, managed := volumes[root]
				if result.reason == model.StorageOutsideManaged || !managed || external.mountPoint != volume.mountPoint {
					result = external
				}
			}
		}
		links := []storagePathResult{result}
		var reported, candidates int
		if result.relation == "within_share" {
			if result.target.Attributes["exclusive"] == "yes" {
				backing := exclusiveShareBacking(p.Name, result.target, volumes, mounts, probe, readLink)
				if backing.resolution == "verified" {
					result.resolution = "verified"
				}
				result.reason, result.parent, result.missing = backing.reason, backing.parent, backing.missing
				links = append(links, backing)
			} else {
				backing, count, placement := ordinaryShareBacking(ctx, p.Name, volumes, mounts, probe, readLocations, &remainingBackingChecks)
				reported, candidates = count, len(backing)
				result.reason, result.parent, result.missing = placement.reason, placement.parent, placement.missing
				if result.reason == model.StorageLocationCheckLimit && coverage.Status == "complete" {
					coverage.Status, coverage.Reason = "partial", "storage_path_limit"
					coverage.Detail = "The storage path inspection limit was reached."
				}
				links = append(links, backing...)
				for _, candidate := range backing {
					if candidate.target.Kind == "pool" {
						verificationPaths = append(verificationPaths, p.ID)
						break
					}
				}
			}
		}
		switch result.resolution {
		case "virtual_share":
			virtual++
		case "unresolved":
			unresolved++
		}
		p.Attributes = storagePathAttributes(p.Attributes, result.resolution, result.reason)
		for key, value := range map[string]string{
			"storage_existing_parent": result.parent, "storage_missing_suffix": result.missing,
			"storage_resolved_path": result.resolved, "storage_mount_kind": result.mountKind,
			"storage_mount_point": result.mountPoint,
		} {
			delete(p.Attributes, key)
			if value != "" {
				p.Attributes[key] = value
			}
		}
		if reported > 0 {
			p.Attributes["storage_backing_reported"] = strconv.Itoa(reported)
			p.Attributes["storage_backing_candidates"] = strconv.Itoa(candidates)
		}
		nodes[p.ID] = p
		for _, link := range links {
			if link.relation == "" || p.ID == link.target.ID {
				continue
			}
			nodes[link.target.ID] = link.target
			link.evidence.ObservedAt = now
			g.Edges = append(g.Edges, model.Edge{
				From: p.ID, To: link.target.ID, Relation: link.relation, Confidence: link.confidence, Evidence: []model.Evidence{link.evidence},
			})
		}
	}
	if coverage.Status == "complete" && (virtual > 0 || unresolved > 0 || disksWarning != "") {
		coverage.Status, coverage.Reason = "partial", "storage_backing_unresolved"
		coverage.Detail = "Some configured paths have virtual backing or unresolved physical ownership."
	}
	if virtual > 0 {
		g.Warnings = append(g.Warnings, model.VirtualShareBackingWarning)
	}
	verifyStorageFiles(ctx, &g, verificationPaths, nodes, volumes, mounts, mountReason, read, verification)
	if disksWarning == "" {
		enrichStorageHealth(ctx, &g, nodes, volumes, disks, mounts, mountReason, read, health)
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
		return "Some kernel mount records could not be used. Direct storage paths can still be verified where the evidence is complete."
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
		if !unraidDataDisk.MatchString(name) || strings.HasPrefix(fields["status"], "DISK_NP") && fields["status"] != "DISK_NP_DSBL" {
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
	fstype, encrypted := strings.CutPrefix(fields["fsType"], "luks:")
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
		mounted:   state == "mounted" && localFileSystem(fstype) && (fields["fsMountpoint"] == "" || fields["fsMountpoint"] == expected),
		encrypted: encrypted,
		devices:   []string{fields["device"]},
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

func storagePath(name string, volumes map[string]storageVolume, volumeInventoryComplete bool, shares map[string]model.Node, mounts []storageMount, probe storageProbe) storagePathResult {
	if !cleanHostPath(name) {
		return storagePathResult{resolution: "unresolved", reason: model.StorageInvalidPath}
	}
	if !strings.HasPrefix(name, "/mnt/") {
		return storagePathResult{resolution: "unresolved", reason: model.StorageOutsideManaged}
	}
	parts := strings.Split(strings.TrimPrefix(name, "/mnt/"), "/")
	first := parts[0]
	if first == "user" || first == "user0" {
		if len(parts) == 1 {
			return storagePathResult{resolution: "virtual_share", reason: model.StorageAggregateShareView}
		}
		if !validPathPart(parts[1]) {
			return storagePathResult{resolution: "unresolved", reason: model.StorageInvalidPath}
		}
		share, ok := shares[parts[1]]
		if !ok {
			share = shareNode(parts[1], "reference_only")
		}
		return storagePathResult{
			target: share, relation: "within_share", resolution: "virtual_share", confidence: "observed",
			evidence: model.Evidence{Source: "Unraid user share path", Detail: "Configured path uses the " + first + " virtual share view."},
		}
	}
	volume, exists := volumes[first]
	if !exists {
		if !volumeInventoryComplete {
			return storagePathResult{resolution: "unresolved", reason: model.StorageVolumeUnverified}
		}
		return storagePathResult{resolution: "unresolved", reason: model.StorageOutsideManaged}
	}
	return directStoragePath(name, volume, mounts, probe)
}

func directStoragePath(name string, volume storageVolume, mounts []storageMount, probe storageProbe) storagePathResult {
	if !volume.mounted {
		return storagePathResult{resolution: "unresolved", reason: model.StorageVolumeUnverified}
	}
	if reason := volumeMountUnresolvedReason(volume, name, mounts); reason != "" {
		return storagePathResult{resolution: "unresolved", reason: reason}
	}
	result := inspectLocalPathDetail(name, probe)
	if result.resolution != "verified" {
		return result
	}
	return storagePathResult{
		target: volume.node, relation: "hosted_on", resolution: "verified", confidence: "observed", entryMode: result.entryMode,
		evidence: model.Evidence{
			Source: "Unraid disks.ini and kernel mount table", Detail: "The local " + volume.filesystem + " mount at " + volume.mountPoint + " covers the configured path; no symlinks were found.",
		},
	}
}

func cleanHostPath(name string) bool {
	return len(name) <= 4096 && path.IsAbs(name) && path.Clean(name) == name && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func validPathPart(name string) bool {
	return len(name) <= 255 && strings.TrimSpace(name) != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\") && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) == -1
}

func inspectLocalPath(name string, probe storageProbe) (fs.FileMode, string, string) {
	result := inspectLocalPathDetail(name, probe)
	return result.entryMode, result.resolution, result.reason
}

func inspectLocalPathDetail(name string, probe storageProbe) storagePathResult {
	parent := ""
	var mode fs.FileMode
	parts := strings.Split(strings.TrimPrefix(name, "/"), "/")
	for i, part := range parts {
		previous := parent
		parent += "/" + part
		info, err := probe(parent)
		switch {
		case errors.Is(err, fs.ErrNotExist) && i >= 2:
			return storagePathResult{resolution: "missing", parent: previous, missing: strings.Join(parts[i:], "/")}
		case err != nil:
			return storagePathResult{resolution: "unresolved", reason: model.StoragePathMetadataUnavailable}
		case info.Mode()&fs.ModeSymlink != 0:
			return storagePathResult{resolution: "unresolved", reason: model.StorageSymlink, symlink: parent}
		case i+1 < len(parts) && !info.IsDir():
			return storagePathResult{resolution: "unresolved", reason: model.StoragePathMetadataUnavailable}
		}
		mode = info.Mode()
	}
	return storagePathResult{entryMode: mode, resolution: "verified"}
}

func storagePathAttributes(previous map[string]string, resolution, reason string) map[string]string {
	attrs := make(map[string]string, len(previous)+2)
	for key, value := range previous {
		attrs[key] = value
	}
	delete(attrs, "storage_backing_reported")
	delete(attrs, "storage_backing_candidates")
	delete(attrs, model.StorageFileVerificationAttribute)
	attrs["storage_resolution"] = resolution
	delete(attrs, model.StorageUnresolvedReasonAttribute)
	delete(attrs, model.StorageShareBackingReasonAttribute)
	switch {
	case resolution == "virtual_share" && reason != "":
		attrs[model.StorageShareBackingReasonAttribute] = reason
	case resolution == "unresolved" && reason != "":
		attrs[model.StorageUnresolvedReasonAttribute] = reason
	}
	return attrs
}
