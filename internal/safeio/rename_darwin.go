package safeio

import "golang.org/x/sys/unix"

// RenameNew atomically publishes a file without replacing an existing target.
func RenameNew(from, to string) error { return unix.RenamexNp(from, to, unix.RENAME_EXCL) }
