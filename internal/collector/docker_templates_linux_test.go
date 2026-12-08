package collector

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestSavedDockerTemplateFileReaderRejectsLinksAndSpecialFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "templates-user")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-example.xml"), []byte(savedDockerExample), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.xml")
	if err := os.WriteFile(outside, []byte(strings.Replace(savedDockerExample, "example", "outside", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "my-link.xml")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "my-fifo.xml"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-large.xml"), make([]byte, maxDockerTemplateSize+1), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := collectDockerTemplatesAt(context.Background(), model.Graph{}, dir)
	if err != nil || got.Coverage[0].Status != "partial" || len(got.Edges) != 5 {
		t.Fatalf("unsafe directory entries affected usable templates: %+v, %v", got, err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]string{alias: "unavailable", filepath.Join(root, "absent"): "complete"} {
		got, err := collectDockerTemplatesAt(context.Background(), model.Graph{}, name)
		if err != nil || got.Coverage[0].Status != status || len(got.Nodes) != 0 {
			t.Fatalf("untrusted directory was opened or missing directory misclassified: %+v, %v", got, err)
		}
	}
}
