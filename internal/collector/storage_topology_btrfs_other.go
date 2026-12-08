//go:build !linux || !amd64

package collector

import "context"

func readBtrfsTopology(context.Context, string, string) (poolTopology, bool) {
	return poolTopology{}, false
}
