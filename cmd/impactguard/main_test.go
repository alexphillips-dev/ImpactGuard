package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevelopmentCaptureDoesNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "capture.json")
	if err := writeNewCapture(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := writeNewCapture(path, []byte("second")); err == nil {
		t.Fatal("existing capture was overwritten")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "first" {
		t.Fatalf("existing output changed: %q, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary capture remained: %v, %v", entries, err)
	}
}

func TestUnraidDistributionRejectsDeveloperEntrypoints(t *testing.T) {
	previous := distribution
	t.Cleanup(func() { distribution = previous })
	distribution = "unraid"
	for _, name := range []string{"serve", "collect-docker"} {
		if err := run([]string{name}); err == nil || !strings.Contains(err.Error(), "development build") {
			t.Fatalf("installed command %s was enabled: %v", name, err)
		}
	}
}
