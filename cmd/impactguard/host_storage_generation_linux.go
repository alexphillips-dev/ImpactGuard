package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
)

const (
	storageObservationFile  = "storage-observation.json"
	storageObservationLimit = 512
)

var (
	errStorageChanging     = errors.New("storage verification deferred during native activity")
	errStorageProofMissing = errors.New("capture has no matching storage observation")
)

type storageMountGeneration struct {
	Marker string `json:"marker,omitempty"`
	Digest string `json:"digest"`
}

type storageObservation struct {
	Mount      storageMountGeneration `json:"mount"`
	ObservedAt string                 `json:"observed_at"`
	Snapshot   activityFileIdentity   `json:"snapshot"`
}

func readStorageMountGeneration(dir string, readMount func() ([32]byte, bool)) storageMountGeneration {
	marker, present := readActivityMarker(dir, hostMountMarker)
	if !present {
		return storageMountGeneration{}
	}
	value, known := readMount()
	if !known {
		return storageMountGeneration{}
	}
	if after, ok := readActivityMarker(dir, hostMountMarker); !ok || after != marker {
		return storageMountGeneration{}
	}
	return storageMountGeneration{Marker: marker, Digest: hex.EncodeToString(value[:])}
}

func captureStableStorage(ctx context.Context, paths []model.Node, sampleMount func() storageMountGeneration, readMover func() hostevents.Mover,
	collect func(context.Context, []model.Node) (model.Graph, error),
) (model.Graph, storageObservation, error) {
	before := sampleMount()
	if before.Digest == "" || readMover().State != "idle" {
		return model.Graph{}, storageObservation{}, errStorageChanging
	}
	snapshot, err := collect(ctx, paths)
	if err != nil {
		return snapshot, storageObservation{}, err
	}
	if readMover().State != "idle" || sampleMount() != before {
		return model.Graph{}, storageObservation{}, errStorageChanging
	}
	return snapshot, storageObservation{Mount: before, ObservedAt: snapshot.CollectedAt}, nil
}

// A receipt is useful only when the committed snapshot retained this exact
// storage observation. A scoped rebuild can reuse that receipt for the same
// observation; a newer or stale observation cannot use it.
func publishStorageObservation(dir string, snapshot model.Graph, proof storageObservation, sampleMount func() storageMountGeneration, readMover func() hostevents.Mover) error {
	at, verified := activityStorageCoverage(snapshot)
	if !verified || at != proof.ObservedAt || proof.Mount.Digest == "" {
		return errStorageProofMissing
	}
	if readMover().State != "idle" || sampleMount() != proof.Mount {
		return errStorageChanging
	}
	// The worker still owns capture.lock. Record the exact file published
	// with the validated observation before reporting the capture complete.
	file, err := openRuntimeFile(dir, "snapshot.json", syscall.O_RDONLY, graph.MaxBytes)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	proof.Snapshot = activityIdentity(info)
	data, err := json.Marshal(proof)
	if err != nil {
		return err
	}
	return inventory.WriteAtomic(dir, storageObservationFile, data)
}

func readStorageObservation(dir string) storageObservation {
	input, err := openRuntimeFile(dir, storageObservationFile, syscall.O_RDONLY, storageObservationLimit)
	if err != nil {
		return storageObservation{}
	}
	defer input.Close()
	raw, err := io.ReadAll(io.LimitReader(input, storageObservationLimit+1))
	if err != nil || len(raw) > storageObservationLimit || strictjson.Check(raw, "") != nil {
		return storageObservation{}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var proof storageObservation
	if err := decoder.Decode(&proof); err != nil {
		return storageObservation{}
	}
	return proof
}

type activityFileIdentity struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
	Change int64  `json:"change_ns"`
	Size   int64  `json:"size"`
}

func activityIdentity(info os.FileInfo) activityFileIdentity {
	if info != nil {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			return activityFileIdentity{Device: stat.Dev, Inode: stat.Ino, Change: stat.Ctim.Nano(), Size: stat.Size}
		}
	}
	return activityFileIdentity{}
}

func nativeStorageChanging(snapshot *os.File) bool {
	var info os.FileInfo
	if snapshot != nil {
		info, _ = snapshot.Stat()
	}
	latest := readActivity(hostStateDir)
	return storageInTransition(latest, readStorageObservation(hostStateDir), activityIdentity(info),
		hostevents.ReadMover(), readStorageMountGeneration(hostStateDir, hostevents.MountGeneration), time.Now())
}

func storageInTransition(latest activityFile, proof storageObservation, snapshot activityFileIdentity,
	mover hostevents.Mover, mount storageMountGeneration, now time.Time,
) bool {
	if mover.State != "idle" || latest.Mover != "idle" || latest.PendingStorage || latest.Watcher != "active" || activityExpired(latest, now) ||
		mount.Digest == "" || mount.Digest != latest.MountDigest || mount.Marker != latest.MountMarker ||
		snapshot.Inode == 0 || !history.ValidID(latest.SnapshotID) || mount != proof.Mount {
		return true
	}
	if latest.StorageSnapshot == snapshot {
		return latest.StorageObservedAt == "" || latest.StorageObservedAt != proof.ObservedAt
	}
	// A foreground capture can complete between watcher heartbeats. A new
	// receipt can bridge that gap only for the exact opened file, with a
	// newer proof and unchanged idle watcher and mount fences.
	prior, priorErr := time.Parse(time.RFC3339Nano, latest.StorageObservedAt)
	observed, observedErr := time.Parse(time.RFC3339Nano, proof.ObservedAt)
	return proof.Snapshot != snapshot || priorErr != nil || observedErr != nil || !observed.After(prior) ||
		observed.After(now) || now.Sub(observed) >= activityHeartbeatLimit
}
