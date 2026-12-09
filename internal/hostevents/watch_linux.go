//go:build linux

package hostevents

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	netlinkKObjectUEvent = 15
	groupLink            = 1
	groupIPv4Address     = 0x10
	groupIPv6Address     = 0x100
)

// Observe starts bounded local change watchers. The caller owns coordination,
// caching and lifecycle. Observations are hints that require fresh evidence.
func Observe(ctx context.Context, emit func(Event), command func(context.Context, string) *exec.Cmd) func() {
	var watches sync.WaitGroup
	for _, watch := range []func(){
		func() { watchConfig(ctx, emit) },
		func() { watchUdev(ctx, emit) },
		func() { watchNetwork(ctx, emit) },
		func() { watchSyslog(ctx, emit) },
	} {
		watches.Add(1)
		go func() {
			defer watches.Done()
			watch()
		}()
	}
	for _, stream := range []struct {
		kind, source string
		decode       func(string) (Event, bool)
	}{
		{"docker", "docker-events", DockerEvent},
		{"libvirt", "libvirt-events", LibvirtEvent},
		{"libvirt", "libvirt-device-added-events", LibvirtEvent},
		{"libvirt", "libvirt-device-removed-events", LibvirtEvent},
	} {
		watches.Add(1)
		go func() {
			defer watches.Done()
			watchCommand(ctx, emit, stream.kind, stream.source, stream.decode, command)
		}()
	}
	return watches.Wait
}

func wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func watchCommand(ctx context.Context, emit func(Event), kind, source string, decode func(string) (Event, bool),
	command func(context.Context, string) *exec.Cmd,
) {
	watchCommandWithTiming(ctx, emit, kind, source, decode, 750*time.Millisecond, 5*time.Second, command)
}

func watchCommandWithTiming(ctx context.Context, emit func(Event), kind, source string, decode func(string) (Event, bool),
	healthyAfter, retryAfter time.Duration, command func(context.Context, string) *exec.Cmd,
) {
	for ctx.Err() == nil {
		cmd := command(ctx, source)
		if cmd == nil {
			return
		}
		cmd.WaitDelay = 250 * time.Millisecond
		if stdout, err := cmd.StdoutPipe(); err == nil {
			if cmd.Start() == nil {
				started := time.Now()
				// A quiet stream can still be healthy. Reconcile after
				// each credible attach so a silent disconnect cannot
				// hide changes indefinitely. Rapid failures are ignored.
				attached := time.AfterFunc(healthyAfter, func() {
					if ctx.Err() == nil {
						emit(Event{Kind: kind})
					}
				})
				seen := false
				scanner := bufio.NewScanner(stdout)
				scanner.Buffer(make([]byte, 4096), 16<<10)
				for scanner.Scan() {
					event, ok := decode(scanner.Text())
					if ok {
						seen = true
						emit(event)
					}
				}
				attached.Stop()
				_ = stdout.Close()
				if scanner.Err() != nil {
					_ = cmd.Process.Kill()
				}
				_ = cmd.Wait()
				if ctx.Err() == nil && (seen || scanner.Err() != nil || time.Since(started) >= 4*time.Second) {
					emit(Event{Kind: kind})
				}
			} else {
				_ = stdout.Close()
			}
		}
		if !wait(ctx, retryAfter) {
			return
		}
	}
}

func watchConfig(ctx context.Context, emit func(Event)) {
	paths := []string{"/boot/config", "/boot/config/shares", "/boot/config/plugins/dockerMan/templates-user",
		"/boot/config/plugins/impactguard", "/var/run"}
	watchConfigPaths(ctx, paths, ConfigEvent, emit, nil, 5*time.Second)
}

func watchConfigPaths(ctx context.Context, configs []string, classify func(string, string) (Event, bool),
	emit func(Event), ready func(), rescanEvery time.Duration,
) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return
	}
	defer syscall.Close(fd)
	const mask = syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_CLOSE_WRITE | syscall.IN_MOVED_FROM |
		syscall.IN_MOVED_TO | syscall.IN_ATTRIB | syscall.IN_MOVE_SELF | syscall.IN_DELETE_SELF | syscall.IN_ONLYDIR
	watched := make(map[int]string)
	known := make(map[string]bool)
	detach := func(parent string) {
		for id, path := range watched {
			if parent != "" && path != parent && !strings.HasPrefix(path, parent+"/") {
				continue
			}
			// Renaming a directory preserves its inode and the kernel
			// watches on it and its children. Release those watches to
			// avoid reporting changes to the retired subtree.
			_, _ = syscall.InotifyRmWatch(fd, uint32(id))
			delete(watched, id)
			delete(known, path)
		}
	}
	watchMissing := func() bool {
		added := false
		for _, path := range configs {
			if known[path] {
				continue
			}
			if id, err := syscall.InotifyAddWatch(fd, path, mask); err == nil {
				watched[id], known[path] = path, true
				added = true
			}
		}
		return added
	}
	watchMissing()
	if ready != nil {
		ready()
	}
	lastWatch := time.Now()
	buffer := make([]byte, 32<<10)
	for ctx.Err() == nil {
		if time.Since(lastWatch) >= rescanEvery {
			if watchMissing() {
				// This directory may have been populated already when it
				// reappeared, before the new watch attached.
				emit(Event{Kind: "configuration"})
			}
			lastWatch = time.Now()
		}
		n, err := syscall.Read(fd, buffer)
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) || n == 0 && err == nil {
			if !wait(ctx, 250*time.Millisecond) {
				return
			}
			continue
		}
		if err != nil {
			emit(Event{Kind: "configuration"})
			return
		}
		for raw := buffer[:n]; len(raw) >= syscall.SizeofInotifyEvent; {
			id := int(int32(binary.NativeEndian.Uint32(raw)))
			flags := binary.NativeEndian.Uint32(raw[4:])
			length := int(binary.NativeEndian.Uint32(raw[12:]))
			if length > len(raw)-syscall.SizeofInotifyEvent {
				emit(Event{Kind: "configuration"})
				break
			}
			dir := watched[id]
			if flags&syscall.IN_Q_OVERFLOW != 0 {
				// A dropped MOVE_SELF event can strand descendant
				// registrations as well. Rebuild from the named paths.
				detach("")
				emit(Event{Kind: "configuration"})
			} else if dir != "" {
				if flags&(syscall.IN_IGNORED|syscall.IN_MOVE_SELF|syscall.IN_DELETE_SELF) != 0 {
					detach(dir)
					emit(Event{Kind: "configuration"})
				} else if length > 0 {
					name := string(bytes.TrimRight(raw[syscall.SizeofInotifyEvent:syscall.SizeofInotifyEvent+length], "\x00"))
					if event, ok := classify(dir, name); ok {
						emit(event)
					}
				}
			}
			raw = raw[syscall.SizeofInotifyEvent+length:]
		}
	}
}

func watchNetlink(ctx context.Context, protocol int, groups uint32, kind string, handle func([]byte), emit func(Event)) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, protocol)
	if err != nil {
		return
	}
	defer syscall.Close(fd)
	timeout := syscall.NsecToTimeval(int64(time.Second))
	if syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &timeout) != nil ||
		syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: groups}) != nil {
		return
	}
	buf := make([]byte, 32<<10)
	for ctx.Err() == nil {
		n, sender, err := syscall.Recvfrom(fd, buf, syscall.MSG_TRUNC)
		switch {
		case errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.ENOBUFS) || n > len(buf):
			emit(Event{Kind: kind})
			continue
		case err != nil:
			return
		}
		if from, ok := sender.(*syscall.SockaddrNetlink); ok && from.Pid == 0 {
			handle(buf[:n])
		}
	}
}

func watchUdev(ctx context.Context, emit func(Event)) {
	watchNetlink(ctx, netlinkKObjectUEvent, 1, "hardware", func(raw []byte) {
		if HardwareEvent(raw) {
			emit(Event{Kind: "hardware"})
		}
	}, emit)
}

func watchNetwork(ctx context.Context, emit func(Event)) {
	watchNetlink(ctx, syscall.NETLINK_ROUTE, groupLink|groupIPv4Address|groupIPv6Address, "network", func(raw []byte) {
		messages, err := syscall.ParseNetlinkMessage(raw)
		if err != nil {
			emit(Event{Kind: "network"})
			return
		}
		for _, message := range messages {
			switch message.Header.Type {
			case syscall.RTM_NEWLINK, syscall.RTM_DELLINK, syscall.RTM_NEWADDR, syscall.RTM_DELADDR, syscall.NLMSG_OVERRUN:
				emit(Event{Kind: "network"})
				return
			}
		}
	}, emit)
}

// MountGeneration fingerprints the host mount namespace so watchers, query
// workers and capture controllers compare the same generation. Collectors
// use their own mountinfo for descriptor mount IDs.
func MountGeneration() ([32]byte, bool) {
	raw, err := readRootFile("/proc/1/mountinfo", 4<<20)
	if err != nil {
		return [32]byte{}, false
	}
	return mountGeneration(raw)
}

func mountGeneration(raw []byte) ([32]byte, bool) {
	hash := sha256.New()
	var roots int
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 6)
		if len(parts) != 6 || !strings.HasPrefix(parts[4], "/") {
			return [32]byte{}, false
		}
		point := parts[4]
		if point == "/" {
			roots++
		}
		// Docker's data-root mount can change independently of /mnt.
		// Include ancestors that can hide it, but exclude container submounts.
		dockerRoot := point == DockerDataRootMountPoint || strings.HasPrefix(DockerDataRootMountPoint, point+"/")
		if point != "/" && point != "/mnt" && !strings.HasPrefix(point, "/mnt/") && !dockerRoot {
			continue
		}
		_, _ = io.WriteString(hash, line)
		_, _ = io.WriteString(hash, "\n")
	}
	if roots != 1 {
		return [32]byte{}, false
	}
	return [32]byte(hash.Sum(nil)), true
}

func watchSyslog(ctx context.Context, emit func(Event)) {
	const limit = 32 << 10
	var previous os.FileInfo
	var offset int64
	for wait(ctx, 2*time.Second) {
		file, err := os.OpenFile("/var/log/syslog", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			continue
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
			_ = file.Close()
			continue
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != 0 {
			_ = file.Close()
			continue
		}
		if previous == nil {
			previous, offset = info, info.Size()
			_ = file.Close()
			continue
		}
		if !os.SameFile(previous, info) || offset > info.Size() {
			offset = 0
		}
		offset = max(offset, info.Size()-limit)
		if _, err := file.Seek(offset, io.SeekStart); err == nil {
			raw, _ := io.ReadAll(io.LimitReader(file, limit))
			for _, line := range strings.Split(string(raw), "\n") {
				if event, ok := SyslogEvent(line); ok {
					emit(event)
				}
			}
		}
		previous, offset = info, info.Size()
		_ = file.Close()
	}
}
