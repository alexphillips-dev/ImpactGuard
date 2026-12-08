//go:build linux

package hostevents

import (
	"errors"
	"os"
	"testing"
)

func TestMoverUsesOnlyMatchingNativeProcessAndProgress(t *testing.T) {
	const pid = "42"
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  Mover
	}{
		{"idle", nil, Mover{"idle", "idle"}},
		{"active without progress", map[string]string{
			moverPID: pid, "/proc/42/cmdline": "/bin/bash\x00/usr/local/sbin/mover\x00start\x00",
		}, Mover{"active", "running"}},
		{"active with matched progress", map[string]string{
			moverPID: pid, "/proc/42/cmdline": "/bin/bash\x00/usr/local/sbin/mover\x00start\x00",
			moverStatus: "MoverPid=42\nFile=/mnt/cache/private-fixture\n",
		}, Mover{"active", "tracking"}},
		{"ignores old progress", map[string]string{
			moverPID: pid, "/proc/42/cmdline": "/bin/bash\x00/usr/local/sbin/mover\x00start\x00",
			moverStatus: "MoverPid=38\n",
		}, Mover{"active", "running"}},
		{"rejects reused process IDs", map[string]string{
			moverPID: pid, "/proc/42/cmdline": "/usr/bin/unrelated\x00start\x00", moverStatus: "MoverPid=42\n",
		}, Mover{"idle", "idle"}},
		{"drops a dead process behind stable PID metadata", map[string]string{
			moverPID: pid,
		}, Mover{"idle", "idle"}},
		{"rejects unsafe PID", map[string]string{moverPID: "../../syslog"}, Mover{"unknown", "unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := readMover(func(name string, limit int64) ([]byte, error) {
				if value, ok := tc.files[name]; ok {
					if int64(len(value)) > limit {
						return nil, errors.New("too large")
					}
					return []byte(value), nil
				}
				return nil, os.ErrNotExist
			})
			if got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}
