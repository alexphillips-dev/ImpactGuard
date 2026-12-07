package history

import (
	"errors"
	"io"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
)

const historyDiagnosticScanLimit = 64

// DiagnosticFileCounts inspects the directory with a shared lock. It counts
// eligible snapshot files without opening their contents or verifying digests.
// Unavailable counts candidates with inaccessible or unsafe file metadata.
func (s *Store) DiagnosticFileCounts() (files, unavailable int, err error) {
	dir, err := s.open(false, false)
	if err != nil {
		return 0, 0, err
	}
	defer unlockDirectory(dir)
	entries, err := dir.ReadDir(historyDiagnosticScanLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, 0, err
	}
	if len(entries) > historyDiagnosticScanLimit {
		return 0, 0, errors.New("history diagnostic scan limit reached")
	}
	for _, entry := range entries {
		if _, ok := recordID(entry.Name()); !ok {
			continue
		}
		info, err := entry.Info()
		if err != nil || !recordFile(info) || info.Size() < 1 || info.Size() > graph.MaxBytes {
			unavailable++
		} else {
			files++
		}
	}
	return files, unavailable, nil
}
