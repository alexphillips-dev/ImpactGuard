//go:build !linux

package collector

import (
	"io/fs"
	"os"
)

var nativeStoragePathReaders storagePathReaders

var openStorageState = os.Open

func openPinnedRegularFile(name string) (*os.File, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) {
		file.Close()
		return nil, fs.ErrInvalid
	}
	return file, nil
}
