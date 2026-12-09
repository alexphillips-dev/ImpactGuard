package history

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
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

// OpenInputs opens a bounded listing, or opens two selected snapshots in one
// read lock for a comparison. Listing omissions count as unavailable. Open
// files remain usable when a subsequent refresh prunes or replaces their names.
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
		if len(inputs) >= MaxInputSnapshots || info.Size() > MaxInputBytes-total {
			return ErrTooLarge
		}
		file, err := s.openRecord(id, info)
		if err != nil {
			return err
		}
		inputs = append(inputs, Input{ID: id, Size: info.Size(), File: file})
		total += info.Size()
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
		type candidate struct {
			id   string
			info os.FileInfo
		}
		candidates := make([]candidate, 0, len(entries))
		for _, entry := range entries {
			id, ok := recordID(entry.Name())
			if !ok {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				unavailable++
				continue
			}
			candidates = append(candidates, candidate{id, info})
		}
		// The unprivileged reader verifies capture times. Use publication
		// metadata here to prefer recently written records if pruning failed.
		sort.Slice(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if a.info.ModTime().Equal(b.info.ModTime()) {
				return a.id < b.id
			}
			return a.info.ModTime().After(b.info.ModTime())
		})
		for _, candidate := range candidates {
			if err := open(candidate.id, candidate.info); err != nil {
				unavailable++
			}
		}
	}
	complete = true
	return inputs, unavailable, nil
}
