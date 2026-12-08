package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestProviderInputRejectsAdditionalAuthority(t *testing.T) {
	for _, sample := range []struct{ source, raw string }{
		{"docker", `{"command":"anything"}`},
		{"docker", `{"targets":["other"]}`},
		{"libvirt", `{"paths":[{"name":"/tmp/sample"}]}`},
		{"storage", `{} {}`},
		{"storage", `null`},
		{"storage", `{"paths":[],"Paths":[]}`},
		{"docker-refresh", `{}`},
	} {
		if _, err := readProviderInput(sample.source, strings.NewReader(sample.raw)); err == nil {
			t.Fatalf("accepted out-of-contract %s request %q", sample.source, sample.raw)
		}
	}
	if _, err := readProviderInput("docker", strings.NewReader(`{}`)); err != nil {
		t.Fatalf("fixed collection request: %v", err)
	}
}

func TestNativeReadSandbox(t *testing.T) {
	if os.Geteuid() != 0 || os.Getenv("IMPACTGUARD_TEST_NAMESPACES") != "1" {
		t.Skip("requires isolated Linux root test with IMPACTGUARD_TEST_NAMESPACES=1")
	}
	root := t.TempDir()
	path := filepath.Join(root, "fixture")
	if err := os.WriteFile(path, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	socketDir, err := os.MkdirTemp("", "ig-sandbox-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(socketDir) })
	socketName := filepath.Join(socketDir, "local.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketName, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, mode := range []string{"storage", "local-socket"} {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeReadSandboxChild$")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWPID}
		cmd.Env = []string{"IMPACTGUARD_TEST_SANDBOX_CHILD=" + mode, "IMPACTGUARD_TEST_FIXTURE=" + path, "IMPACTGUARD_TEST_SOCKET=" + socketName}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s sandbox: %v\n%s", mode, err, out)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "unchanged" {
		t.Fatalf("child changed parent fixture: %q, %v", got, err)
	}
}

func TestNativeReadSandboxChild(t *testing.T) {
	mode := os.Getenv("IMPACTGUARD_TEST_SANDBOX_CHILD")
	if mode == "" {
		return
	}
	local := mode == "local-socket"
	if err := confineNativeReader(local, !local); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("IMPACTGUARD_TEST_FIXTURE")
	if got, err := os.ReadFile(path); err != nil || string(got) != "unchanged" {
		t.Fatalf("fixture cannot be read: %q, %v", got, err)
	}
	for _, op := range []func() error{
		func() error { return os.WriteFile(path, []byte("modified"), 0600) },
		func() error { return os.WriteFile(path+".new", []byte("created"), 0600) },
		func() error { return os.Rename(path, path+".renamed") },
		func() error { return os.Remove(path) },
	} {
		if err := op(); !errors.Is(err, syscall.EROFS) {
			t.Fatalf("write escaped the private read-only view: %v", err)
		}
	}
	if _, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("IP socket accepted: %v", err)
	}
	if err := unix.Unshare(unix.CLONE_NEWUSER); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("nested namespace creation accepted: %v", err)
	}
	if _, err := os.Open("/dev/full"); !errors.Is(err, syscall.EACCES) {
		t.Fatalf("unexpected access to unapproved device: %v", err)
	}
	file, err := os.Open("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := unix.IoctlSetInt(int(file.Fd()), 0x5a01, 0); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("unexpected ioctl available: %v", err)
	}
	if local {
		conn, err := net.Dial("unix", os.Getenv("IMPACTGUARD_TEST_SOCKET"))
		if err != nil {
			t.Fatalf("local Unix transport unavailable: %v", err)
		}
		conn.Close()
	} else if _, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("storage provider could open a socket: %v", err)
	}
}
