package collector

import (
	"os"
	"syscall"
)

func openDockerEngineMetadata(name string) (*os.File, error) {
	const flags = syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NONBLOCK | syscall.O_NOFOLLOW
	var fd int
	var err error
	if name == dockerEngineConfigFile {
		boot, err := syscall.Open("/boot", flags|syscall.O_DIRECTORY, 0)
		if err != nil {
			return nil, err
		}
		defer syscall.Close(boot)
		config, err := syscall.Openat(boot, "config", flags|syscall.O_DIRECTORY, 0)
		if err != nil {
			return nil, err
		}
		defer syscall.Close(config)
		fd, err = syscall.Openat(config, "docker.cfg", flags, 0)
		if err != nil {
			return nil, err
		}
	} else {
		// Loop metadata is in sysfs, whose device directories are kernel symlinks.
		fd, err = syscall.Open(name, flags, 0)
		if err != nil {
			return nil, err
		}
	}
	return os.NewFile(uintptr(fd), name), nil
}
