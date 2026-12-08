package inventory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"math"
	"os"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	generationsFile = "capture-generations.json"
	snapshotFile    = "snapshot.json"
	// Each side of the journal can contain three graph-sized source snapshots.
	maxGenerationsBytes = 6*graph.MaxBytes + 4096
)

var errStateTooLarge = errors.New("inventory state exceeds size limit")

type stateFileOpener func(name string, maxBytes int64) (*os.File, error)

type sourceGeneration struct {
	Snapshot string                     `json:"snapshot"`
	Sources  map[string]json.RawMessage `json:"sources"`
	visible  map[string]model.Coverage
}

type captureGenerations struct {
	Previous sourceGeneration `json:"previous"`
	Next     sourceGeneration `json:"next"`
}

func loadGeneration(open stateFileOpener) (sourceGeneration, error) {
	current := sourceGeneration{Sources: make(map[string]json.RawMessage)}
	snapshot, err := readStateFile(open, snapshotFile, graph.MaxBytes)
	if err == nil {
		current.Snapshot = snapshotDigest(snapshot)
		var header struct {
			Coverage []model.Coverage `json:"coverage"`
		}
		if json.Unmarshal(snapshot, &header) == nil {
			current.visible = make(map[string]model.Coverage, len(header.Coverage))
			for _, row := range header.Coverage {
				current.visible[row.Source] = row
			}
		}
	} else if errors.Is(err, errStateTooLarge) {
		// An oversized file passed the owner, mode and regular-file checks.
		// A fresh capture can replace it without using its data or caches.
		return current, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return sourceGeneration{}, errors.New("unable to read current inventory snapshot")
	}

	raw, err := readStateFile(open, generationsFile, maxGenerationsBytes)
	requireObservation := false
	if err == nil {
		var journal captureGenerations
		if json.Unmarshal(raw, &journal) != nil || journal.Next.Sources == nil || journal.Previous.Sources == nil {
			return current, nil
		}
		for _, candidate := range []sourceGeneration{journal.Next, journal.Previous} {
			if candidate.Snapshot != current.Snapshot {
				continue
			}
			for _, name := range [...]string{"docker", "libvirt", "storage"} {
				if source := candidate.Sources[name]; len(source) > 0 && len(source) <= graph.MaxBytes {
					current.Sources[name] = source
				}
			}
			return current, nil
		}
		// A rollback may have published a newer snapshot using flat caches.
		// Require proof that any imported source belongs to that snapshot.
		requireObservation = true
	} else if !errors.Is(err, os.ErrNotExist) {
		// A fresh capture can replace an unreadable journal. Its sources
		// cannot be trusted as a fallback for this capture.
		return current, nil
	}

	// Import legacy files on upgrade. Legacy writes could move a source
	// cache ahead of the visible snapshot. Exclude a cache whose observation
	// disagrees with the snapshot when it recorded the source timestamp.
	var visible struct {
		Coverage []model.Coverage `json:"coverage"`
	}
	if len(snapshot) > 0 && json.Unmarshal(snapshot, &visible) != nil {
		return current, nil
	}
	observed := make(map[string]string, len(visible.Coverage))
	for _, row := range visible.Coverage {
		observed[row.Source] = row.ObservedAt
	}
	for _, legacy := range [...]struct{ name, source string }{
		{"docker", "docker"}, {"libvirt", "libvirt"}, {"storage", "unraid-storage"},
	} {
		name := legacy.name
		raw, err := readStateFile(open, name+".json", graph.MaxBytes)
		var header struct {
			CollectedAt string `json:"collected_at"`
		}
		at := observed[legacy.source]
		if err == nil && json.Unmarshal(raw, &header) == nil && header.CollectedAt != "" &&
			(at == header.CollectedAt || at == "" && !requireObservation) {
			current.Sources[name] = raw
		}
	}
	return current, nil
}

func readStateFile(open stateFileOpener, name string, limit int64) ([]byte, error) {
	openLimit := limit
	if name == snapshotFile {
		// Size errors for an otherwise trusted snapshot can be repaired on
		// refresh. The native opener still rejects unsafe ownership or type.
		openLimit = math.MaxInt64
	}
	file, err := open(name, openLimit)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, errStateTooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(raw)) > limit {
		err = errStateTooLarge
	}
	return raw, err
}

func snapshotDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func encodeGraph(g model.Graph) ([]byte, error) {
	raw, err := json.Marshal(g)
	if err == nil && len(raw) > graph.MaxBytes {
		err = errors.New("inventory exceeds snapshot size limit")
	}
	return raw, err
}

// The atomic snapshot replacement commits the generation. Both journal entries
// remain available if a reader follows a restart between the two writes.
func publishGeneration(g model.Graph, previous sourceGeneration, sources []stagedSource, write func(string, []byte) error) error {
	snapshot, err := encodeGraph(g)
	if err != nil {
		return errors.New("unable to publish inventory snapshot")
	}
	next := sourceGeneration{Snapshot: snapshotDigest(snapshot), Sources: maps.Clone(previous.Sources)}
	if next.Snapshot == previous.Snapshot {
		return nil
	}
	for _, source := range sources {
		if source.cache {
			raw, err := encodeGraph(source.graph)
			if err != nil {
				return errors.New("unable to save source inventory")
			}
			next.Sources[source.id] = raw
		}
	}
	raw, err := json.Marshal(captureGenerations{Previous: previous, Next: next})
	if err != nil || len(raw) > maxGenerationsBytes || write(generationsFile, raw) != nil {
		return errors.New("unable to save source inventory")
	}
	if err := write(snapshotFile, snapshot); err != nil {
		return errors.New("unable to publish inventory snapshot")
	}
	return nil
}
