//go:build !linux && !windows && !darwin

package safeio

import "errors"

func RenameNew(_, _ string) error {
	return errors.New("atomic no-replace rename unavailable on this platform")
}
