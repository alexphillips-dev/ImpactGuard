package collector

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	maxStorageVerificationEntries = 1024
	maxStorageEntriesPerPath      = 128
	maxStorageRecheckEntries      = 2048
	maxStorageVerificationDepth   = 12
	storageVerificationTimeout    = 2 * time.Second
	storageRecheckTimeout         = 4 * time.Second
)

// The native readers verify the mount ID of each opened descriptor before
// collecting metadata. No reader opens a regular file for data I/O.
type storageFileReaders struct {
	stat      func(string, string) (fs.FileInfo, error)
	locations func(string, string) (string, error)
	directory func(string, string) (storageDirectory, error)
}

type storageDirectory interface {
	Readdirnames(int) ([]string, error)
	Close() error
}

// verifyStorageFiles checks known workload paths after ordinary inventory has
// been assembled. Each listed entry consumes budget, including unsupported
// types, so wide or overlapping directories cannot outrun the capture budget.
func verifyStorageFiles(ctx context.Context, graph *model.Graph, paths []string, nodes map[string]model.Node,
	volumes map[string]storageVolume, mounts []storageMount, mountReason string, read storageRead, readers storageFileReaders, priority string,
) {
	if len(paths) == 0 || readers.directory == nil || readers.locations == nil || readers.stat == nil {
		return
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= 2*storageVerificationTimeout {
		return
	}
	logicalMount := storageVerificationMount("/mnt/user", mounts)
	if logicalMount == "" {
		return
	}
	poolNodes := make(map[string]model.Node)
	for _, volume := range volumes {
		if volume.node.Kind == "pool" {
			poolNodes[volume.node.ID] = volume.node
		}
	}
	remaining := maxStorageVerificationEntries
	results := make(map[string]model.StorageFileVerification)
	slices.Sort(paths)
	paths = slices.Compact(paths)
	if i, found := slices.BinarySearch(paths, priority); found {
		checkCtx, cancel := context.WithTimeout(ctx, storageRecheckTimeout)
		result, _ := scanStorageFiles(checkCtx, nodes[priority].Name, logicalMount, volumes, mounts, readers, maxStorageRecheckEntries)
		cancel()
		result.ObservedAt = graph.CollectedAt
		results[priority] = result
		paths = slices.Delete(paths, i, i+1)
	}
	checkCtx, cancel := context.WithTimeout(ctx, storageVerificationTimeout)
	defer cancel()
	for i, id := range paths {
		if remaining == 0 || checkCtx.Err() != nil {
			break
		}
		// Allocate a share of the remaining budget to each configured path
		// so a single large directory cannot consume the capture's work.
		limit := min(maxStorageEntriesPerPath, max(1, remaining/(len(paths)-i)))
		result, reserved := scanStorageFiles(checkCtx, nodes[id].Name, logicalMount, volumes, mounts, readers, limit)
		remaining -= reserved
		result.ObservedAt = graph.CollectedAt
		results[id] = result
	}
	if len(results) == 0 || ctx.Err() != nil {
		return
	}

	// The mount proof observed before scanning cannot be reused across a
	// detected remount. Publish an incomplete result without confirmed files.
	currentMounts, currentReason := readMountTable(ctx, read)
	mountsChanged := currentReason != mountReason || !slices.Equal(mounts, currentMounts)
	knownBacking := make(map[[2]string]bool)
	for _, edge := range graph.Edges {
		if edge.Relation == "hosted_on" {
			knownBacking[[2]string{edge.From, edge.To}] = true
		}
	}
	for id, result := range results {
		if mountsChanged {
			result = model.StorageFileVerification{
				ObservedAt: result.ObservedAt, Unverified: result.Verified + result.MultipleLocations + result.Unverified,
			}
		}
		node := nodes[id]
		if encoded := result.Encode(); encoded != "" {
			node.Attributes[model.StorageFileVerificationAttribute] = encoded
			nodes[id] = node
		}
		for _, pool := range result.Pools {
			target, ok := poolNodes[pool.PoolID]
			if !ok || knownBacking[[2]string{id, target.ID}] {
				continue
			}
			// The files establish some data on the pool. The virtual
			// directory itself still has possible, potentially mixed backing.
			graph.Edges = append(graph.Edges, model.Edge{
				From: id, To: target.ID, Relation: "hosted_on", Confidence: "inferred",
				Evidence: []model.Evidence{{
					Source: "Unraid share entry location and kernel mount table", ObservedAt: result.ObservedAt,
					Detail: "File location metadata verified entries under this configured share path.",
				}},
			})
		}
	}
}

func scanStorageFiles(ctx context.Context, root, logicalMount string, volumes map[string]storageVolume,
	mounts []storageMount, readers storageFileReaders, limit int,
) (model.StorageFileVerification, int) {
	reserved := 0
	result := model.StorageFileVerification{Complete: true}
	pools := make(map[string]int)
	canCheck := func() bool { return reserved < limit && ctx.Err() == nil }
	unverified := func() {
		result.Unverified++
		result.Complete = false
	}
	var visit func(string, int)
	visit = func(name string, depth int) {
		reserved++
		if !cleanHostPath(name) || userShareMountReason(name, mounts) != "" {
			unverified()
			return
		}
		info, err := readers.stat(name, logicalMount)
		if err != nil {
			unverified()
			return
		}
		if info.IsDir() {
			if !canCheck() || depth >= maxStorageVerificationDepth {
				unverified()
				return
			}
			directory, err := readers.directory(name, logicalMount)
			if err != nil {
				unverified()
				return
			}
			defer directory.Close()
			checkpoint, previousPools := result, maps.Clone(pools)
			exhausted := false
			// Stream descendants before fetching the next child name.
			// Listing a wide directory cannot reserve the entire budget.
			for canCheck() {
				children, err := directory.Readdirnames(1)
				for _, child := range children {
					if !validPathPart(child) {
						reserved++
						unverified()
						continue
					}
					visit(name+"/"+child, depth+1)
				}
				if errors.Is(err, io.EOF) {
					exhausted = true
					break
				}
				if err != nil || len(children) == 0 {
					unverified()
					break
				}
			}
			if !exhausted {
				result.Complete = false
			}
			current, statErr := readers.stat(name, logicalMount)
			if statErr != nil || !sameStorageVerificationEntry(info, current) {
				// A directory changed while its cursor was open. Discard
				// attribution beneath it, including results from children.
				examined := result.Verified + result.MultipleLocations + result.Unverified -
					checkpoint.Verified - checkpoint.MultipleLocations - checkpoint.Unverified
				result, pools = checkpoint, previousPools
				result.Unverified += max(1, examined)
				result.Complete = false
			}
			return
		}
		if !info.Mode().IsRegular() {
			unverified()
			return
		}

		volume, multiple := verifyStorageFile(name, logicalMount, info, volumes, mounts, readers)
		switch {
		case multiple:
			result.MultipleLocations++
		case volume.ID == "":
			unverified()
		default:
			result.Verified++
			if volume.Kind == "pool" {
				pools[volume.ID]++
			}
		}
	}
	if canCheck() {
		visit(root, 0)
	} else {
		result.Complete = false
	}
	for id, files := range pools {
		result.Pools = append(result.Pools, model.StoragePoolFileCount{PoolID: id, Files: files})
	}
	slices.SortFunc(result.Pools, func(a, b model.StoragePoolFileCount) int { return strings.Compare(a.PoolID, b.PoolID) })
	return result, reserved
}

func verifyStorageFile(name, logicalMount string, logical fs.FileInfo, volumes map[string]storageVolume,
	mounts []storageMount, readers storageFileReaders,
) (model.Node, bool) {
	raw, err := readers.locations(name, logicalMount)
	labels, reason := shareLocations(raw, err)
	if reason == model.StorageMultipleLocations {
		repeated, err := readers.locations(name, logicalMount)
		current, statErr := readers.stat(name, logicalMount)
		return model.Node{}, err == nil && repeated == raw && statErr == nil && sameStorageVerificationEntry(logical, current)
	}
	if reason != "" || len(labels) != 1 {
		return model.Node{}, false
	}
	volume, known := volumes[labels[0]]
	direct := volume.mountPoint + "/" + strings.TrimPrefix(name, "/mnt/user/")
	if !known || !volume.mounted || !cleanHostPath(direct) || volumeMountUnresolvedReason(volume, direct, mounts) != "" {
		return model.Node{}, false
	}
	directMount := storageVerificationMount(direct, mounts)
	if directMount == "" {
		return model.Node{}, false
	}
	backing, err := readers.stat(direct, directMount)
	if err != nil || !backing.Mode().IsRegular() || backing.Size() != logical.Size() || !backing.ModTime().Equal(logical.ModTime()) {
		return model.Node{}, false
	}
	repeated, err := readers.locations(name, logicalMount)
	if err != nil || repeated != raw {
		return model.Node{}, false
	}
	currentBacking, backingErr := readers.stat(direct, directMount)
	currentLogical, logicalErr := readers.stat(name, logicalMount)
	if backingErr != nil || logicalErr != nil || !sameStorageVerificationEntry(backing, currentBacking) ||
		!sameStorageVerificationEntry(logical, currentLogical) {
		return model.Node{}, false
	}
	return volume.node, false
}

func sameStorageVerificationEntry(before, after fs.FileInfo) bool {
	return os.SameFile(before, after) && before.Mode() == after.Mode() && before.Size() == after.Size() &&
		before.ModTime().Equal(after.ModTime())
}

// Callers first verify the corresponding user-share or physical mount chain.
func storageVerificationMount(name string, mounts []storageMount) string {
	var closest storageMount
	for _, m := range mounts {
		if len(m.point) > len(closest.point) && (m.point == name || strings.HasPrefix(name, m.point+"/")) {
			closest = m
		}
	}
	return closest.id
}
