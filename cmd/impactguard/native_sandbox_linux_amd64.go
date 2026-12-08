package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Read-only bind attributes are private to a provider. Never change host mount
// flags. The new /proc exposes only the worker and its subprocesses, and all
// raw devices are disabled except explicitly pinned character device mounts.
func confineNativeReader(socket, storage bool) error {
	if os.Getpid() != 1 {
		return errNativeRead
	}
	if err := readonlyReaderMounts(storage); err != nil {
		return fmt.Errorf("native read mount isolation unavailable: %w", err)
	}
	if err := restrictReaderCapabilities(storage); err != nil {
		return fmt.Errorf("native read capability isolation unavailable: %w", err)
	}
	if err := installReaderFilter(socket, storage); err != nil {
		return fmt.Errorf("native read syscall isolation unavailable: %w", err)
	}
	return nil
}

func readonlyReaderMounts(storage bool) error {
	// Do not proceed unless both namespaces are private. In the inherited
	// procfs, PID 1 is still the host; after mounting procfs it is this worker.
	self, err := os.Stat("/proc/self/ns/mnt")
	if err != nil {
		return err
	}
	parent, err := os.Stat("/proc/1/ns/mnt")
	if err != nil {
		return err
	}
	if os.SameFile(self, parent) {
		return errNativeRead
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return err
	}
	if err := unix.Mount("proc", "/proc", "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
		return err
	}
	devices := []string{"/dev/null"}
	if storage {
		var info unix.Stat_t
		if err := unix.Lstat("/dev/zfs", &info); err == nil && info.Mode&unix.S_IFMT == unix.S_IFCHR &&
			info.Uid == 0 && readerDevice("/dev/zfs", info.Rdev) {
			devices = append(devices, "/dev/zfs")
		}
	}
	for _, name := range devices {
		var before unix.Stat_t
		if err := unix.Lstat(name, &before); err != nil {
			return err
		}
		if before.Mode&unix.S_IFMT != unix.S_IFCHR || before.Uid != 0 || !readerDevice(name, before.Rdev) {
			return errNativeRead
		}
		if err := unix.Mount(name, name, "", unix.MS_BIND, ""); err != nil {
			return err
		}
		var after unix.Stat_t
		if err := unix.Lstat(name, &after); err != nil || after.Dev != before.Dev || after.Ino != before.Ino || after.Rdev != before.Rdev {
			return errNativeRead
		}
	}
	restrictions := &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY | unix.MOUNT_ATTR_NOSUID | unix.MOUNT_ATTR_NODEV}
	if err := unix.MountSetattr(unix.AT_FDCWD, "/", unix.AT_RECURSIVE, restrictions); err != nil {
		return err
	}
	for _, name := range devices {
		if err := unix.MountSetattr(unix.AT_FDCWD, name, 0, &unix.MountAttr{Attr_clr: unix.MOUNT_ATTR_NODEV}); err != nil {
			return err
		}
	}
	return nil
}

func readerDevice(name string, device uint64) bool {
	switch name {
	case "/dev/null":
		return unix.Major(device) == 1 && unix.Minor(device) == 3
	case "/dev/zfs":
		// Linux OpenZFS uses the misc-device major and the registered ZFS minor.
		raw, err := os.ReadFile("/sys/class/misc/zfs/dev")
		return err == nil && unix.Major(device) == 10 && string(raw) == fmt.Sprintf("10:%d\n", unix.Minor(device))
	}
	return false
}

func restrictReaderCapabilities(storage bool) error {
	const readCapabilities = 1<<unix.CAP_DAC_OVERRIDE | 1<<unix.CAP_DAC_READ_SEARCH
	var allowed uint32 = readCapabilities
	if storage {
		allowed |= 1 << unix.CAP_FOWNER // O_NOATIME on workload directories.
	}
	for capability := uintptr(0); capability < 64; capability++ {
		if uint64(allowed)&(1<<capability) != 0 {
			continue
		}
		present, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, capability, 0, 0, 0)
		if errors.Is(err, unix.EINVAL) {
			break
		}
		if err != nil {
			return err
		}
		if present != 0 {
			if _, _, errno := syscall.AllThreadsSyscall6(unix.SYS_PRCTL, unix.PR_CAPBSET_DROP, capability, 0, 0, 0, 0); errno != 0 {
				return errno
			}
		}
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if err := unix.Capget(&header, &caps[0]); err != nil {
		return err
	}
	caps[0].Effective &= allowed
	caps[0].Permitted &= allowed
	caps[0].Inheritable = 0
	caps[1] = unix.CapUserData{}
	if _, _, err := syscall.AllThreadsSyscall(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&caps[0])), 0); err != 0 {
		return err
	}
	if _, _, err := syscall.AllThreadsSyscall6(unix.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0, 0); err != 0 {
		return err
	}
	return nil
}

// seccomp_data carries the syscall number at offset 0, the architecture at 4,
// and the low word of argument n at 16+8*n on the shipped x86-64 ABI.
func installReaderFilter(socket, storage bool) error {
	const (
		allow  = unix.SECCOMP_RET_ALLOW
		denied = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
		noCall = unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)
		arg0   = 16
		arg1   = 24
	)
	load := func(off uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: off}
	}
	test := func(code uint16, value uint32, yes, no uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | code | unix.BPF_K, K: value, Jt: yes, Jf: no}
	}
	ret := func(action uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: action}
	}
	filter := []unix.SockFilter{
		load(4), test(unix.BPF_JEQ, unix.AUDIT_ARCH_X86_64, 1, 0), ret(unix.SECCOMP_RET_KILL_PROCESS),
		load(0), test(unix.BPF_JSET, 1<<30, 0, 1), ret(unix.SECCOMP_RET_KILL_PROCESS),
		test(unix.BPF_JEQ, unix.SYS_CLONE3, 0, 1), ret(noCall), // libc falls back to clone.
	}
	for _, call := range []uint32{
		unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_PIVOT_ROOT, unix.SYS_CHROOT,
		unix.SYS_OPEN_TREE, unix.SYS_MOVE_MOUNT, unix.SYS_FSOPEN, unix.SYS_FSCONFIG, unix.SYS_FSMOUNT, unix.SYS_FSPICK, unix.SYS_MOUNT_SETATTR,
		unix.SYS_SETNS, unix.SYS_UNSHARE, unix.SYS_OPEN_BY_HANDLE_AT, unix.SYS_PTRACE, unix.SYS_PROCESS_VM_WRITEV,
		unix.SYS_PIDFD_GETFD, unix.SYS_IO_URING_SETUP, unix.SYS_BPF, unix.SYS_INIT_MODULE, unix.SYS_FINIT_MODULE,
		unix.SYS_DELETE_MODULE, unix.SYS_USERFAULTFD, unix.SYS_BIND, unix.SYS_LISTEN,
	} {
		filter = append(filter, test(unix.BPF_JEQ, call, 0, 1), ret(denied))
	}
	const namespaceFlags = unix.CLONE_NEWNS | unix.CLONE_NEWUSER | unix.CLONE_NEWPID | unix.CLONE_NEWNET | unix.CLONE_NEWIPC | unix.CLONE_NEWUTS | unix.CLONE_NEWCGROUP
	filter = append(filter, test(unix.BPF_JEQ, unix.SYS_CLONE, 0, 4), load(arg0), test(unix.BPF_JSET, namespaceFlags, 0, 1), ret(denied), ret(allow))
	if socket {
		filter = append(filter, test(unix.BPF_JEQ, unix.SYS_SOCKET, 0, 4), load(arg0), test(unix.BPF_JEQ, unix.AF_UNIX, 1, 0), ret(denied), ret(allow))
	} else {
		filter = append(filter, test(unix.BPF_JEQ, unix.SYS_SOCKET, 0, 1), ret(denied))
	}
	const fionread, fionbio = 0x541b, 0x5421
	requests := []uint32{unix.TCGETS, unix.TIOCGWINSZ, fionread, fionbio}
	if storage {
		requests = append(requests, readerStorageIOCTLs...)
	}
	filter = append(filter, test(unix.BPF_JEQ, unix.SYS_IOCTL, 0, uint8(2+2*len(requests))), load(arg1))
	for _, request := range requests {
		filter = append(filter, test(unix.BPF_JEQ, request, 0, 1), ret(allow))
	}
	filter = append(filter, ret(denied), ret(allow))
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	// Linux can report a thread ID, with errno zero, on a sync failure.
	failedThread, _, err := syscall.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(filter)
	if err != 0 {
		return err
	}
	if failedThread != 0 {
		return errNativeRead
	}
	return nil
}

var readerStorageIOCTLs = []uint32{
	// Linux Btrfs UAPI. GET_DEV_STATS with its reset flag requires
	// CAP_SYS_ADMIN, which neither this process nor its children retain.
	0x8400941f, 0xd000941e, 0xc0109414, 0xc4089434,
	// OpenZFS Linux ABI, include/sys/fs/zfs.h. Read-only status, error
	// details, and error pathname lookup. There is no pool mutation request.
	0x5a04, 0x5a05, 0x5a20, 0x5a24, 0x5a25, 0x5a27,
}
