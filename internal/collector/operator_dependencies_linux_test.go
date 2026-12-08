package collector

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestReadOperatorDependencyFileUsesOnlySafeLocalFile(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, string, string)
		err   error
	}{
		{name: "missing", err: fs.ErrNotExist},
		{name: "regular", setup: func(t *testing.T, _, file string) {
			writeOperatorCatalogFixture(t, file, `{"version":1,"dependencies":[]}`, 0600)
		}},
		{name: "oversized", err: errOperatorCatalogFile, setup: func(t *testing.T, _, file string) {
			writeOperatorCatalogFixture(t, file, strings.Repeat(" ", maxOperatorCatalogBytes+1), 0600)
		}},
		{name: "directory in place of file", err: errOperatorCatalogFile, setup: func(t *testing.T, _, file string) {
			if err := os.Mkdir(file, 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "fifo", err: errOperatorCatalogFile, setup: func(t *testing.T, _, file string) {
			if err := syscall.Mkfifo(file, 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "file symlink", err: syscall.ELOOP, setup: func(t *testing.T, dir, file string) {
			target := filepath.Join(dir, "other-file")
			writeOperatorCatalogFixture(t, target, `{"version":1,"dependencies":[]}`, 0600)
			if err := os.Symlink(target, file); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "writable file", err: errOperatorCatalogFile, setup: func(t *testing.T, _, file string) {
			writeOperatorCatalogFixture(t, file, `{"version":1,"dependencies":[]}`, 0666)
		}},
		{name: "writable directory", err: errOperatorCatalogFile, setup: func(t *testing.T, dir, file string) {
			writeOperatorCatalogFixture(t, file, `{"version":1,"dependencies":[]}`, 0600)
			if err := os.Chmod(dir, 0777); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, dir, filepath.Join(dir, operatorDependenciesFile))
			}
			data, err := readOperatorDependencyFile(dir, operatorDependenciesFile)
			if !errors.Is(err, tc.err) {
				t.Fatalf("read error = %v, want %v", err, tc.err)
			}
			if tc.err == nil && string(data) != `{"version":1,"dependencies":[]}` {
				t.Fatalf("regular read = %q", data)
			}
		})
	}
	dir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := readOperatorDependencyFile(alias, operatorDependenciesFile); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("accepted symlinked catalog directory: %v", err)
	}
	if _, err := readOperatorDependencyFile(dir, "../elsewhere.json"); !errors.Is(err, errOperatorCatalogFile) {
		t.Fatalf("accepted path outside the operator directory: %v", err)
	}
}

func writeOperatorCatalogFixture(t *testing.T, file, data string, mode fs.FileMode) {
	t.Helper()
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
}
