//go:build linux

package hostevents

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

type Mover struct {
	State string
	Phase string
}

const moverPID = "/var/run/mover.pid"
const moverStatus = "/usr/local/emhttp/state/mover.ini"

func ReadMover() Mover {
	return readMover(readRootFile)
}

func readMover(read func(string, int64) ([]byte, error)) Mover {
	pidRaw, err := read(moverPID, 32)
	if errors.Is(err, os.ErrNotExist) {
		return Mover{State: "idle", Phase: "idle"}
	}
	unknown := Mover{State: "unknown", Phase: "unknown"}
	if err != nil {
		return unknown
	}
	pid := strings.TrimSpace(string(pidRaw))
	id, err := strconv.ParseUint(pid, 10, 31)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != pid {
		return unknown
	}
	command, err := read("/proc/"+pid+"/cmdline", 4096)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return unknown
	}
	args := strings.Split(string(command), "\x00")
	running := false
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "/usr/local/sbin/mover" && args[i+1] == "start" {
			running = true
			break
		}
	}
	result := Mover{State: "idle", Phase: "idle"}
	if running {
		result = Mover{State: "active", Phase: "running"}
		progress, err := read(moverStatus, 64<<10)
		if err == nil && moverProgressMatches(string(progress), pid) {
			result.Phase = "tracking"
		}
	}
	recheck, err := read(moverPID, 32)
	if err != nil || string(recheck) != string(pidRaw) {
		return unknown
	}
	return result
}

func moverProgressMatches(value, pid string) bool {
	count := 0
	for _, line := range strings.Split(value, "\n") {
		if field, ok := strings.CutPrefix(line, "MoverPid="); ok {
			count++
			if strings.TrimSpace(field) != pid {
				return false
			}
		}
	}
	return count == 1
}

func readRootFile(name string, limit int64) ([]byte, error) {
	fd, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > limit {
		return nil, errors.New("native host state could not be verified")
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(raw)) > limit {
		return nil, errors.New("native host state exceeds limit")
	}
	return raw, err
}
