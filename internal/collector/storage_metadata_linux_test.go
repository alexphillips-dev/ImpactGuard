package collector

import (
	"os"
	"path/filepath"
	"testing"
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
	if info, err := storageLstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("final symlink was not inspected as a link: %v, %v", info, err)
	}
	if value, err := storageReadlink(link); err != nil || value != "actual" {
		t.Fatalf("unable to read the pinned symlink: %q, %v", value, err)
	}
	if _, err := storageLstat(filepath.Join(link, "child")); err == nil {
		t.Fatal("metadata traversed a symbolic link ancestor")
	}
	if _, err := readShareLocations(filepath.Join(link, "child")); err == nil {
		t.Fatal("location query traversed a symbolic link ancestor")
	}
	if info, err := storageLstat(child); err != nil || !info.Mode().IsRegular() {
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
	directory, err := openStorageVerificationDirectory(root, mount)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	if names, err := directory.Readdirnames(1); err != nil || len(names) != 1 || names[0] != "file" {
		t.Fatalf("unable to read verified directory: %v %v", names, err)
	}
	if _, err := openStorageVerificationDirectory(root, mount+"0"); err == nil {
		t.Fatal("directory accepted a mismatching mount ID")
	}
	if _, err := storageVerificationStat(file, mount+"0"); err == nil {
		t.Fatal("stat accepted a mismatching mount ID")
	}
	alias := filepath.Join(root, "alias")
	actual := t.TempDir()
	if err := os.Symlink(actual, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := openStorageVerificationDirectory(alias, mount); err == nil {
		t.Fatal("directory enumeration followed a symlink")
	}
}
