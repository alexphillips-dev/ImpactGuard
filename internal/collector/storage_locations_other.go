//go:build !linux

package collector

import "errors"

func readShareLocations(string) (string, error) {
	return "", errors.ErrUnsupported
}
