package collector

import (
	"syscall"
	"unsafe"
)

func readShareLocations(path string) (string, error) {
	name, err := syscall.BytePtrFromString(path)
	if err != nil {
		return "", err
	}
	attribute, _ := syscall.BytePtrFromString("system.LOCATIONS")
	// Unraid 7.4.1's SHFS requires a 4 KiB buffer for system.LOCATIONS,
	// even when it returns a single short volume name.
	var value [4096]byte
	size, _, errno := syscall.Syscall6(syscall.SYS_LGETXATTR, uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(attribute)), uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)), 0, 0)
	if errno == syscall.ENODATA {
		return "", errShareLocationMissing
	}
	if errno != 0 {
		return "", errno
	}
	return string(value[:size]), nil
}
