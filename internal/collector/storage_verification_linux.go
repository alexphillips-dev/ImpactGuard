package collector

import (
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

var storageVerificationReaders = storageFileReaders{
	stat:      storageVerificationStat,
	locations: storageVerificationLocations,
	directory: openStorageVerificationDirectory,
}

func storageDescriptorMountID(file *os.File) (string, error) {
	fdinfo, err := os.Open("/proc/self/fdinfo/" + strconv.FormatUint(uint64(file.Fd()), 10))
	if err != nil {
		return "", err
	}
	defer fdinfo.Close()
	const limit = 4096
	data, err := io.ReadAll(io.LimitReader(fdinfo, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) <= limit {
		for _, line := range strings.Split(string(data), "\n") {
			if value, ok := strings.CutPrefix(line, "mnt_id:"); ok {
				if id := strings.TrimSpace(value); mountNumber(id) {
					return id, nil
				}
				break
			}
		}
	}
	return "", fs.ErrInvalid
}

func openStorageVerificationMetadata(name, expectedMount string) (*os.File, error) {
	file, err := openStorageMetadata(name)
	if err != nil {
		return nil, err
	}
	// An ancestor above the recorded filesystem still receives a pinned,
	// symlink-safe lookup. The target and every entry on the recorded mount
	// must match the mount ID read from the mount table.
	if expectedMount == "" {
		return file, nil
	}
	if mountID, err := storageDescriptorMountID(file); err != nil || mountID != expectedMount {
		file.Close()
		return nil, fs.ErrInvalid
	}
	return file, nil
}

func storageVerificationStat(name, expectedMount string) (fs.FileInfo, error) {
	file, err := openStorageVerificationMetadata(name, expectedMount)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

func storageVerificationLocations(name, expectedMount string) (string, error) {
	file, err := openStorageVerificationMetadata(name, expectedMount)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return shareLocationsFromMetadata(file)
}

func openStorageVerificationDirectory(name, expectedMount string) (storageDirectory, error) {
	file, err := openMountedStorageDirectory(name, expectedMount)
	if err != nil {
		return nil, err
	}
	return file, nil
}

func openMountedStorageDirectory(name, expectedMount string) (*os.File, error) {
	metadata, err := openStorageVerificationMetadata(name, expectedMount)
	if err != nil {
		return nil, err
	}
	defer metadata.Close()
	// Open only the directory pinned by the metadata descriptor. A later
	// replacement of its pathname cannot redirect the directory read.
	fd, err := syscall.Openat(int(metadata.Fd()), ".", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NOATIME, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(fd), name)
	if mountID, err := storageDescriptorMountID(directory); err != nil || mountID != expectedMount {
		directory.Close()
		return nil, fs.ErrInvalid
	}
	return directory, nil
}
