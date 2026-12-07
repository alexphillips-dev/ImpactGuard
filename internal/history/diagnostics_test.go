package history

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDiagnosticFileCounts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	store := NewStore(dir)
	if _, _, err := store.DiagnosticFileCounts(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent history: %v", err)
	}
	entry := requireSave(t, store, capture("2026-12-07T11:00:00Z"))
	// A file with corrupt contents is counted as present. This check avoids a
	// full private snapshot read and makes no claim about its content integrity.
	if err := os.WriteFile(filepath.Join(dir, snapshotName(entry.ID)), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, snapshotName(strings.Repeat("f", 64))), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated"), []byte("ignored"), 0600); err != nil {
		t.Fatal(err)
	}
	if files, unavailable, err := store.DiagnosticFileCounts(); err != nil || files != 1 || unavailable != 1 {
		t.Fatalf("got %d present, %d unavailable, %v", files, unavailable, err)
	}
	for i := 0; i <= historyDiagnosticScanLimit; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("extra-%d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if files, unavailable, err := store.DiagnosticFileCounts(); err == nil || files != 0 || unavailable != 0 {
		t.Fatalf("expected bounded scan failure, got %d present, %d unavailable, %v", files, unavailable, err)
	}
}

func TestDiagnosticFileCountsReportsBusy(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native history uses Linux directory locks")
	}
	store := NewStore(filepath.Join(t.TempDir(), "history"))
	writer, err := store.open(true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer unlockDirectory(writer)
	if files, unavailable, err := store.DiagnosticFileCounts(); !errors.Is(err, ErrBusy) || files != 0 || unavailable != 0 {
		t.Fatalf("history scan bypassed write lock: %d present, %d unavailable, %v", files, unavailable, err)
	}
}
