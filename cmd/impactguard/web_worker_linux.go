package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const webWorkerID = 65534

func nativeWebQuery(args []string) error {
	groups, err := os.Getgroups()
	if err != nil || len(groups) != 0 || os.Getuid() != webWorkerID || os.Geteuid() != webWorkerID ||
		os.Getgid() != webWorkerID || os.Getegid() != webWorkerID {
		return errors.New("invalid analysis worker credentials")
	}
	return runWebQuery(args, os.Stdin, os.Stdout)
}

func webWorkerCommand(ctx context.Context, args []string) *exec.Cmd {
	// Re-execute the running inode after dropping credentials. Resolving the
	// installed path again can fail on a private ancestor or cross an upgrade.
	cmd := exec.CommandContext(ctx, "/proc/self/exe", append([]string{"web-query-worker"}, args...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"LANG=C", "TZ=UTC", "GOMEMLIMIT=192MiB"}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Pdeathsig:  syscall.SIGKILL,
		Credential: &syscall.Credential{Uid: webWorkerID, Gid: webWorkerID, Groups: []uint32{}},
	}
	return cmd
}

// The installation probe uses the real launcher and an empty input stream.
// Existing inventory can be absent, stale or invalid during an upgrade.
func webWorkerCheck(args []string) error {
	if len(args) != 0 || os.Geteuid() != 0 {
		return errors.New("invalid analysis worker check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := webWorkerCommand(ctx, []string{"health", ""})
	var reply providerOutput
	cmd.Stdout = &reply
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("inventory analysis worker failed (%s)", webWorkerFailure(ctx, err))
	}
	if !bytes.HasPrefix(reply.data.Bytes(), []byte("200\n")) {
		return errors.New("invalid analysis worker health response")
	}
	return nil
}

func webWorkerFailure(ctx context.Context, err error) string {
	var exit *exec.ExitError
	var launch *os.PathError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "worker_timeout"
	case errors.As(err, &exit):
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return "worker_terminated"
		}
		return "worker_exit_failed"
	case errors.As(err, &launch) && launch.Op == "fork/exec":
		switch {
		case errors.Is(err, syscall.EACCES):
			return "worker_permission_denied"
		case errors.Is(err, syscall.ENOENT):
			return "worker_executable_missing"
		case errors.Is(err, syscall.EPERM):
			return "worker_privilege_failed"
		}
		return "worker_start_failed"
	default:
		return "worker_io_failed"
	}
}

func webWorker(args []string) error {
	if _, err := webRoute(args); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("WebGUI bridge requires the Unraid WebGUI worker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := webWorkerCommand(ctx, args)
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
	return runWebWorker(ctx, cmd, args[0] == "diagnostics", os.Stdout)
}

func runWebWorker(ctx context.Context, cmd *exec.Cmd, diagnostics bool, output io.Writer) error {
	// Hold only the bounded diagnostics response until the child succeeds.
	// Never append fallback JSON to partial output or parse inventory as root.
	var reply providerOutput
	cmd.Stdout = output
	if diagnostics {
		cmd.Stdout = &reply
	}
	if err := cmd.Run(); err != nil {
		code := webWorkerFailure(ctx, err)
		if diagnostics {
			_, err = fmt.Fprintf(output, "503\n\n{\"error\":\"ImpactGuard is temporarily unavailable.\",\"code\":%q}\n", code)
			return err
		}
		return fmt.Errorf("inventory analysis worker failed (%s)", code)
	}
	if diagnostics {
		_, err := reply.data.WriteTo(output)
		return err
	}
	return nil
}
