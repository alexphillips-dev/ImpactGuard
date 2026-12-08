//go:build linux

package collector

import (
	"io/fs"
	"os"
	"strconv"
)

func openNativeSMARTFile(name string) (*os.File, error) {
	metadata, err := openStorageMetadata(name)
	if err != nil {
		return nil, err
	}
	defer metadata.Close()
	info, err := metadata.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return os.Open("/proc/self/fd/" + strconv.FormatUint(uint64(metadata.Fd()), 10))
}
