package collector

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestStorageMetadataDoesNotFollowSymlinkAncestors(t *testing.T) {
	dir := t.TempDir()
	actual := filepath.Join(dir, "actual")
	if err := os.Mkdir(actual, 0700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(actual, "child")
	if err := os.WriteFile(child, nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alias")
	if err := os.Symlink("actual", link); err != nil {
		t.Fatal(err)
	}
	if info, err := storageVerificationStat(link, ""); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("final symlink was not inspected as a link: %v, %v", info, err)
	}
	if value, err := storageReadlink(link, ""); err != nil || value != "actual" {
		t.Fatalf("unable to read the pinned symlink: %q, %v", value, err)
	}
	if _, err := storageVerificationStat(filepath.Join(link, "child"), ""); err == nil {
		t.Fatal("metadata traversed a symbolic link ancestor")
	}
	if _, err := storageVerificationLocations(filepath.Join(link, "child"), ""); err == nil {
		t.Fatal("location query traversed a symbolic link ancestor")
	}
	if info, err := storageVerificationStat(child, ""); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("unable to inspect an ordinary file: %v, %v", info, err)
	}
}

func TestStorageVerificationDirectoryUsesExpectedMountAndNoSymlinks(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	metadata, err := openStorageMetadata(root)
	if err != nil {
		t.Fatal(err)
	}
	mount, err := storageDescriptorMountID(metadata)
	metadata.Close()
	if err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1, 0)
	if err := os.Chtimes(root, old, time.Now()); err != nil {
		t.Fatal(err)
	}
	directory, err := openStorageVerificationDirectory(root, mount)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	if names, err := directory.Readdirnames(1); err != nil || len(names) != 1 || names[0] != "file" {
		t.Fatalf("unable to read verified directory: %v %v", names, err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if actual := info.Sys().(*syscall.Stat_t).Atim.Nano(); actual != old.UnixNano() {
		t.Fatalf("census updated access time: %v", actual)
	}
	if _, err := openStorageVerificationDirectory(root, mount+"0"); err == nil {
		t.Fatal("directory accepted a mismatching mount ID")
	}
	if _, err := storageVerificationStat(file, mount+"0"); err == nil {
		t.Fatal("stat accepted a mismatching mount ID")
	}
	if _, err := storageVerificationLocations(file, mount+"0"); err != os.ErrInvalid {
		t.Fatalf("xattr lookup did not reject the mismatching mount before querying the filesystem: %v", err)
	}
	alias := filepath.Join(root, "alias")
	actual := t.TempDir()
	if err := os.Symlink(actual, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := openStorageVerificationDirectory(alias, mount); err == nil {
		t.Fatal("directory enumeration followed a symlink")
	}
	if _, err := storageReadlink(alias, mount+"0"); err != os.ErrInvalid {
		t.Fatalf("readlink accepted a mismatching mount: %v", err)
	}
}

func TestStorageStateRejectsSymlinksAndSpecialFiles(t *testing.T) {
	root := t.TempDir()
	pipe := filepath.Join(root, "pipe")
	if err := syscall.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(pipe, alias); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{pipe, alias} {
		if file, err := openStorageState(name); err == nil {
			file.Close()
			t.Fatal("accepted a symlink or special file as native state")
		}
	}
}

func TestLibvirtConfigDoesNotFollowASymlink(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "real.cfg")
	if err := os.WriteFile(config, []byte("SERVICE=\"disable\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "domain.cfg")
	if err := os.Symlink(config, alias); err != nil {
		t.Fatal(err)
	}
	if !libvirtManagerDisabled(context.Background(), config) || libvirtManagerDisabled(context.Background(), alias) {
		t.Fatal("VM settings reader did not require a pinned regular file")
	}
}
