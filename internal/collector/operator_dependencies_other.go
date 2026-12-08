//go:build !linux

package collector

import "io/fs"

func readOperatorDependencyFile(string, string) ([]byte, error) {
	return nil, fs.ErrNotExist
}
