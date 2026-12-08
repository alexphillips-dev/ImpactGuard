package collector

import (
	"io/fs"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

func readShareLocations(path string) (string, error) {
	file, err := openStorageMetadata(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return shareLocationsFromMetadata(file)
}

func shareLocationsFromMetadata(file *os.File) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", fs.ErrInvalid
	}
	// Resolve the procfs handle to the pinned entry. A pathname walk here
	// could follow a symlink installed after the preceding metadata check.
	name, _ := syscall.BytePtrFromString("/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10))
	attribute, _ := syscall.BytePtrFromString("system.LOCATIONS")
	// Unraid 7.4.1's SHFS requires a 4 KiB buffer for system.LOCATIONS,
	// even when it returns a single short volume name.
	var value [4096]byte
	size, _, errno := syscall.Syscall6(syscall.SYS_GETXATTR, uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(attribute)), uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)), 0, 0)
	if errno == syscall.ENODATA {
		return "", errShareLocationMissing
	}
	if errno != 0 {
		return "", errno
	}
	return string(value[:size]), nil
}
