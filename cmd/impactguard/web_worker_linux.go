package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	executable, err := os.Executable()
	if err != nil {
		return errors.New("unable to locate analysis worker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, append([]string{"web-query"}, args...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"LANG=C", "TZ=UTC", "GOMEMLIMIT=192MiB"}
	var storageSnapshot *os.File
	if args[0] == "history" || args[0] == "compare" {
		readers, closeInputs, status := openWebHistoryInput(hostStateDir, args[0], args[1])
		if status != http.StatusOK {
			return writeHistoryError(os.Stdout, status)
		}
		defer closeInputs()
		cmd.Stdin = io.MultiReader(readers...)
	} else if args[0] == "diagnostics" {
		native, snapshot := diagnosticsInput(hostStateDir)
		if snapshot != nil {
			defer snapshot.Close()
			storageSnapshot = snapshot
		}
		data, err := json.Marshal(native)
		if err != nil || len(data) > nativeDiagnosticsMax {
			return errors.New("unable to prepare native diagnostics")
		}
		prefix := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		readers := []io.Reader{bytes.NewReader(prefix), bytes.NewReader(data)}
		if snapshot != nil {
			readers = append(readers, snapshot)
		}
		cmd.Args = append(cmd.Args, nativeDiagnosticsFlag)
		cmd.Stdin = io.MultiReader(readers...)
	} else {
		snapshot, err := openSnapshot()
		if err != nil {
			return errors.New("unable to open inventory snapshot")
		}
		if snapshot != nil {
			defer snapshot.Close()
			cmd.Stdin = snapshot
			storageSnapshot = snapshot
		}
	}
	if webStorageRoute(args[0]) && storageSnapshot != nil && nativeStorageChanging(storageSnapshot) {
		cmd.Args = append(cmd.Args, nativeStorageChangingFlag)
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
