package collector

import (
	"errors"
	"io"
	"os"
	"syscall"
)

var errOperatorCatalogFile = errors.New("unsafe operator catalog file")

func readOperatorDependencyFile(directory, name string) ([]byte, error) {
	if !operatorJSONFile.MatchString(name) {
		return nil, errOperatorCatalogFile
	}
	const readFlags = syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	dir, err := syscall.Open(directory, readFlags|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(dir)
	var directoryStat syscall.Stat_t
	if err := syscall.Fstat(dir, &directoryStat); err != nil || directoryStat.Uid != uint32(os.Geteuid()) || directoryStat.Mode&0022 != 0 {
		return nil, errOperatorCatalogFile
	}
	fd, err := syscall.Openat(dir, name, readFlags, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Uid != directoryStat.Uid || stat.Mode&0022 != 0 || stat.Size > maxOperatorCatalogBytes {
		return nil, errOperatorCatalogFile
	}
	data, err := io.ReadAll(io.LimitReader(file, maxOperatorCatalogBytes+1))
	if err != nil || len(data) > maxOperatorCatalogBytes {
		return nil, errOperatorCatalogFile
	}
	return data, nil
}
