package safeio

import "golang.org/x/sys/unix"

// RenameNew atomically publishes a file without replacing an existing target.
func RenameNew(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
