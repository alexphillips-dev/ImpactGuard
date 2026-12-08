//go:build !linux

package collector

import (
	"io/fs"
	"os"
)

func openDockerEngineMetadata(name string) (*os.File, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return os.Open(name)
}
