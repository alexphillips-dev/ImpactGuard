package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func webWorker(args []string) error {
	if _, err := webRoute(args); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("WebGUI bridge requires the Unraid WebGUI worker")
	}
	binary, err := os.Executable()
	if err != nil {
		return errors.New("unable to locate analysis worker")
	}
	snapshot, err := openSnapshot()
	if err != nil {
		return errors.New("unable to open inventory snapshot")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, append([]string{"web-query"}, args...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"LANG=C", "TZ=UTC", "GOMEMLIMIT=192MiB"}
	if snapshot != nil {
		defer snapshot.Close()
		cmd.Stdin = snapshot
	}
	cmd.Stdout = os.Stdout
	// Keep the authenticated worker's privileged host access out of analysis.
	// An empty supplementary group list is required to drop inherited access.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Pdeathsig:  syscall.SIGKILL,
		Credential: &syscall.Credential{Uid: 65534, Gid: 65534, Groups: []uint32{}},
	}
	if err := cmd.Run(); err != nil {
		return errors.New("inventory analysis worker failed")
	}
	return nil
}
