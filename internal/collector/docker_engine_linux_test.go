package collector

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestDockerEngineMetadataRefusesLinksAndFIFOs(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "metadata-fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "metadata-link")
	target := filepath.Join(dir, "contents")
	if err := os.WriteFile(target, []byte("synthetic fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{fifo, link} {
		if _, err := readDockerEngineMetadata(context.Background(), entry); err == nil {
			t.Fatalf("metadata reader accepted %s", filepath.Base(entry))
		}
	}
}
