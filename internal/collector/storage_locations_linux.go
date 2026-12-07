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
	// A singleton volume name fits in this buffer. A larger value is not
	// needed for backing verification and leaves the path at share level.
	var value [256]byte
	size, _, errno := syscall.Syscall6(syscall.SYS_LGETXATTR, uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(attribute)), uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)), 0, 0)
	if errno != 0 {
		return "", errno
	}
	return string(value[:size]), nil
}
