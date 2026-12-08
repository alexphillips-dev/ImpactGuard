//go:build !linux

package collector

import (
	"io/fs"
	"os"
)

func openNativeSMARTFile(string) (*os.File, error) {
	return nil, fs.ErrInvalid
}
