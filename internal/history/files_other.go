//go:build !linux

package history

import (
	"os"
	"sync"
)

// The non-Linux implementation is used for local development. Linux supplies
// native UID checks, cross-process locking, and directory fsync.
var developmentLock sync.Mutex

func openHistorySnapshot(path string) (*os.File, error) { return os.Open(path) }

func currentOwner(os.FileInfo) bool    { return true }
func trustedAncestor(os.FileInfo) bool { return true }
func singleLink(os.FileInfo) bool      { return true }
func syncDirectory(*os.File) error     { return nil }
func lockDirectory(*os.File, bool) error {
	developmentLock.Lock()
	return nil
}

func unlockDirectory(dir *os.File) {
	dir.Close()
	developmentLock.Unlock()
}
