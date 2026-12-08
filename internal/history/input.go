package history

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

const (
	MaxInputSnapshots = defaultCount
	MaxInputBytes     = defaultBytes
	maxDirectoryItems = 256
)

// Input transfers a validated open handle to the read-only history worker.
// The caller closes File. The reader still verifies the content and digest.
type Input struct {
	ID   string
	Size int64
	File *os.File
}

// OpenInputs opens all eligible history inputs for a listing, or opens two
// selected snapshots under a single read lock for a comparison. Open files
// remain usable when a subsequent refresh prunes or replaces their names.
func (s *Store) OpenInputs(ids ...string) ([]Input, int, error) {
	if len(ids) != 0 && (len(ids) != 2 || !ValidID(ids[0]) || !ValidID(ids[1]) || ids[0] == ids[1]) {
		return nil, 0, ErrInvalidID
	}
	dir, err := s.open(false, false)
	if err != nil {
		if len(ids) == 0 && errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	defer unlockDirectory(dir)

	var inputs []Input
	var total int64
	complete := false
	defer func() {
		if !complete {
			for _, input := range inputs {
				input.File.Close()
			}
		}
	}()
	open := func(id string, info os.FileInfo) error {
		file, err := s.openRecord(id, info)
		if err != nil {
			return err
		}
		inputs = append(inputs, Input{ID: id, Size: info.Size(), File: file})
		total += info.Size()
		if len(inputs) > MaxInputSnapshots || total > MaxInputBytes {
			return ErrTooLarge
		}
		return nil
	}
	unavailable := 0
	if len(ids) != 0 {
		for _, id := range ids {
			info, err := os.Lstat(filepath.Join(s.dir, snapshotName(id)))
			if err != nil {
				return nil, 0, err
			}
			if err := open(id, info); err != nil {
				return nil, 0, err
			}
		}
	} else {
		entries, err := dir.ReadDir(maxDirectoryItems + 1)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, err
		}
		if len(entries) > maxDirectoryItems {
			return nil, 0, ErrTooLarge
		}
		for _, entry := range entries {
			id, ok := recordID(entry.Name())
			if !ok {
				continue
			}
			info, err := entry.Info()
			if err == nil {
				err = open(id, info)
			}
			if errors.Is(err, ErrTooLarge) {
				return nil, 0, err
			}
			if err != nil {
				unavailable++
			}
		}
	}
	complete = true
	return inputs, unavailable, nil
}
