package history

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestListingKeepsRecentSnapshotsWhenPruningWasInterrupted(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	store := NewStore(dir)
	// Save one more file than the native bound. This is the disk state
	// when publication succeeds but pruning fails or is interrupted.
	store.maxCount = MaxInputSnapshots + 1
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	var oldest, newest Entry
	for i := range store.maxCount {
		at := start.Add(time.Duration(i) * time.Minute)
		newest = requireSave(t, store, capture(at.Format(time.RFC3339)))
		if err := os.Chtimes(filepath.Join(dir, snapshotName(newest.ID)), at, at); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			oldest = newest
		}
	}

	reader := NewStore(dir)
	inputs, unavailable, err := reader.OpenInputs()
	for _, item := range inputs {
		defer item.File.Close()
	}
	if err != nil || unavailable != 1 || len(inputs) != MaxInputSnapshots || inputs[0].ID != newest.ID ||
		slices.ContainsFunc(inputs, func(input Input) bool { return input.ID == oldest.ID }) {
		t.Fatalf("interrupted prune prevented recent history: inputs=%d unavailable=%d error=%v", len(inputs), unavailable, err)
	}
	for _, item := range inputs {
		if _, err := DecodeRecord(item.ID, item.File); err != nil {
			t.Fatal(err)
		}
	}
	selected, _, err := reader.OpenInputs(oldest.ID, newest.ID)
	for _, item := range selected {
		defer item.File.Close()
	}
	if err != nil || len(selected) != 2 || selected[0].ID != oldest.ID || selected[1].ID != newest.ID {
		t.Fatalf("listing cap changed direct comparison: %+v, %v", selected, err)
	}
}

func TestListingBoundsTotalInputBytesBeforeOpening(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	store := NewStore(dir)
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	var records []Entry
	for i := range 4 {
		at := start.Add(time.Duration(i) * time.Minute)
		records = append(records, requireSave(t, store, capture(at.Format(time.RFC3339))))
	}
	for i, entry := range records {
		file := filepath.Join(dir, snapshotName(entry.ID))
		// Expand the file to exercise native input sizing without allocating
		// a real large graph. Its digest must still fail in the reader.
		if err := os.Truncate(file, MaxInputBytes/4+1); err != nil {
			t.Fatal(err)
		}
		at := start.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
	}

	inputs, unavailable, err := store.OpenInputs()
	var size int64
	for _, item := range inputs {
		defer item.File.Close()
		size += item.Size
	}
	if err != nil || unavailable != 1 || len(inputs) != 3 || inputs[0].ID != records[3].ID || size > MaxInputBytes {
		t.Fatalf("byte cap prevented recent history or became unbounded: inputs=%d bytes=%d unavailable=%d error=%v", len(inputs), size, unavailable, err)
	}
	if _, err := DecodeRecord(inputs[0].ID, inputs[0].File); err != ErrCorrupt {
		t.Fatalf("unverified retained file passed integrity checks: %v", err)
	}
}
