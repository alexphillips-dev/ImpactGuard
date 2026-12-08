package collector

import (
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// O_PATH obtains a metadata-only descriptor without opening the file for
// input. With O_NOFOLLOW a final symbolic link is opened as a link.
const storageOPath = 0x200000

var nativeStoragePathReaders = storagePathReaders{
	stat:      storageVerificationStat,
	link:      storageReadlink,
	locations: storageVerificationLocations,
}

func openStorageState(name string) (*os.File, error) {
	var (
		file *os.File
		err  error
	)
	if name == unraidMountInfo {
		// /proc/self is a kernel-provided pointer to this process.
		fd, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		file = os.NewFile(uintptr(fd), name)
	} else {
		file, err = openPinnedRegularFile(name)
		if err != nil {
			return nil, err
		}
	}
	if err := verifyStorageStateFile(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// Reopen only the regular inode pinned by the metadata descriptor. A pathname
// replacement with a link, pipe or device can't change the object we read.
func openPinnedRegularFile(name string) (*os.File, error) {
	metadata, err := openStorageMetadata(name)
	if err != nil {
		return nil, err
	}
	defer metadata.Close()
	info, err := metadata.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	descriptor := "/proc/self/fd/" + strconv.FormatUint(uint64(metadata.Fd()), 10)
	fd, err := syscall.Open(descriptor, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOATIME, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func verifyStorageStateFile(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Uid != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return fs.ErrInvalid
	}
	return nil
}

func openStorageMetadata(name string) (*os.File, error) {
	if !cleanHostPath(name) || name == "/" {
		return nil, fs.ErrInvalid
	}
	fd, err := syscall.Open("/", storageOPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimPrefix(name, "/"), "/")
	for i, part := range parts {
		flags := storageOPath | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
		if i < len(parts)-1 {
			flags |= syscall.O_DIRECTORY
		}
		next, err := syscall.Openat(fd, part, flags, 0)
		_ = syscall.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), name), nil
}

func storageReadlink(name, expectedMount string) (string, error) {
	file, err := openStorageVerificationMetadata(name, expectedMount)
	if err != nil {
		return "", err
	}
	defer file.Close()
	// An empty path reads the symbolic link pinned by its O_PATH descriptor.
	var empty [1]byte
	var target [4096]byte
	size, _, errno := syscall.Syscall6(syscall.SYS_READLINKAT, file.Fd(), uintptr(unsafe.Pointer(&empty[0])),
		uintptr(unsafe.Pointer(&target[0])), uintptr(len(target)), 0, 0)
	if errno != 0 {
		return "", errno
	}
	if size == uintptr(len(target)) {
		return "", fs.ErrInvalid
	}
	return string(target[:size]), nil
}
