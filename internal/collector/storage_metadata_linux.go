package collector

import (
	"io/fs"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// O_PATH obtains a metadata-only descriptor without opening the file for
// input. With O_NOFOLLOW a final symbolic link is opened as a link.
const storageOPath = 0x200000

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

func storageLstat(name string) (fs.FileInfo, error) {
	file, err := openStorageMetadata(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

func storageReadlink(name string) (string, error) {
	file, err := openStorageMetadata(name)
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
