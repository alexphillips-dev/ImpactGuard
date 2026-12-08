package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/history"
)

func TestNativeHistoryOpensOnlySavedPrivateSnapshots(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "runtime")
	historyDir := filepath.Join(dir, "history")
	store := history.NewStore(historyDir)
	read := func(route, query string) (int, string) {
		t.Helper()
		readers, closeInputs, code := openWebHistoryInput(dir, route, query)
		if code != http.StatusOK {
			return code, ""
		}
		defer closeInputs()
		var output bytes.Buffer
		if err := runWebQuery([]string{route, query}, io.MultiReader(readers...), &output); err != nil {
			t.Fatal(err)
		}
		return code, output.String()
	}
	if code, actual := read("history", ""); code != http.StatusOK || !strings.Contains(actual, `"snapshots":[]`) {
		t.Fatalf("empty history should be available: %d %s", code, actual)
	}
	missing := strings.Repeat("a", 64)
	invalid := strings.Repeat("b", 64)
	if code, _ := read("compare", "base="+missing+"&target="+invalid); code != http.StatusNotFound {
		t.Fatalf("compare before first capture returned %d", code)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	base, err := store.Save(webHistoryFixture("2026-12-08T12:00:00Z", "old-mount", "/mnt/old/example"))
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.Save(webHistoryFixture("2026-12-08T13:00:00Z", "new-mount", "/mnt/new/example"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(historyDir, "snapshot-"+base.ID+".json"), filepath.Join(historyDir, "snapshot-"+invalid+".json")); err != nil {
		t.Fatal(err)
	}
	if code, actual := read("history", ""); code != http.StatusOK || !strings.Contains(actual, base.ID) || !strings.Contains(actual, target.ID) ||
		strings.Contains(actual, invalid) || !strings.Contains(actual, `"unavailable":1`) {
		t.Fatalf("native listing should include only usable snapshots: %d %s", code, actual)
	}
	if code, actual := read("compare", "base="+base.ID+"&target="+target.ID); code != http.StatusOK || !strings.HasPrefix(actual, "200\n\n") {
		t.Fatalf("saved comparison returned %d %s", code, actual)
	}
	for _, tc := range []struct {
		query string
		code  int
	}{
		{query: "base=" + missing + "&target=" + target.ID, code: http.StatusNotFound},
		{query: "base=" + invalid + "&target=" + target.ID, code: http.StatusServiceUnavailable},
		{query: "base=../../outside&target=" + target.ID, code: http.StatusBadRequest},
	} {
		if code, _ := read("compare", tc.query); code != tc.code {
			t.Fatalf("native history returned %d, want %d", code, tc.code)
		}
	}
}
