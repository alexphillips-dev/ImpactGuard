//go:build !linux

package collector

import "context"

func readEncryptedBtrfsPartitions(context.Context, [16]byte, storageMount, []poolMember) ([]string, bool) {
	return nil, false
}
