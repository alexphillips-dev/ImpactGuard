package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestWebWorkerLaunchContract(t *testing.T) {
	cmd := webWorkerCommand(context.Background(), []string{"status", ""})
	cred := cmd.SysProcAttr.Credential
	if cmd.Path != "/proc/self/exe" || cmd.Dir != "/" || cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL ||
		cred == nil || cred.Uid != 65534 || cred.Gid != 65534 || cred.NoSetGroups || len(cred.Groups) != 0 {
		t.Fatal("worker must use the running executable and clear inherited privileges")
	}
	if err := webWorkerCheck([]string{"unexpected"}); err == nil {
		t.Fatal("probe accepted arguments")
	}
	if os.Geteuid() != 65534 && nativeWebQuery([]string{"health", ""}) == nil {
		t.Fatal("worker accepted unexpected credentials")
	}
}

func TestWebWorkerFailureCodes(t *testing.T) {
	for errno, want := range map[syscall.Errno]string{
		syscall.EACCES: "worker_permission_denied",
		syscall.EPERM:  "worker_privilege_failed",
		syscall.ENOENT: "worker_executable_missing",
		syscall.EAGAIN: "worker_start_failed",
	} {
		err := &os.PathError{Op: "fork/exec", Path: "/private/fixture", Err: errno}
		if got := webWorkerFailure(context.Background(), err); got != want {
			t.Errorf("launch error %v mapped to %q, want %q", errno, got, want)
		}
	}
	if got := webWorkerFailure(context.Background(), errors.New("private fixture")); got != "worker_io_failed" {
		t.Fatalf("unexpected I/O failure %q", got)
	}
}

func TestWebWorkerFallbackDiscardsPartialDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		command, code string
	}{
		{"exit 1", "worker_exit_failed"},
		{"kill -TERM $$", "worker_terminated"},
		{"exec sleep 10", "worker_timeout"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "echo private-partial; echo private-error >&2; "+tc.command)
			var output bytes.Buffer
			if err := runWebWorker(ctx, cmd, true, &output); err != nil {
				t.Fatal(err)
			}
			want := "503\n\n" + `{"error":"ImpactGuard is temporarily unavailable.","code":"` + tc.code + `"}` + "\n"
			if output.String() != want {
				t.Fatalf("expected only a sanitized failure response, got %q", output.String())
			}
		})
	}
}

func TestWebWorkerReadFailureIsRedacted(t *testing.T) {
	ctx := context.Background()
	cmd := exec.CommandContext(ctx, "/nonexistent/private-fixture", "private-query")
	var output bytes.Buffer
	err := runWebWorker(ctx, cmd, false, &output)
	if err == nil || err.Error() != "inventory analysis worker failed (worker_executable_missing)" || output.Len() != 0 {
		t.Fatalf("unexpected read failure: %v, %q", err, output.String())
	}
}
