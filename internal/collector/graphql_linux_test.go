package collector

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestNativeGraphQLKeyDescriptorBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, unraidAPIKeyFile)
	if _, err := readUnraidAPIKey(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing key did not disable collection: %v", err)
	}
	other := filepath.Join(dir, "private-synthetic")
	if err := os.WriteFile(other, []byte(fixtureNativeAPIKey), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, file); err != nil {
		t.Fatal(err)
	}
	if raw, err := readUnraidAPIKey(dir); err == nil || len(raw) != 0 {
		t.Fatal("credential reader followed a symlink")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(fixtureNativeAPIKey+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if raw, err := readUnraidAPIKey(dir); err == nil || len(raw) != 0 {
		t.Fatal("credential reader accepted a public key file")
	}
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if raw, err := readUnraidAPIKey(dir); err != nil || string(raw) != fixtureNativeAPIKey+"\n" {
		t.Fatalf("safe key read failed: %v", err)
	}
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	if raw, err := readUnraidAPIKey(dir); err == nil || len(raw) != 0 {
		t.Fatal("credential reader accepted a non-private directory")
	}
}

func TestNativeGraphQLUnixSocketDoesNotFollowRedirects(t *testing.T) {
	// Both endpoints are synthetic. The configured Unix socket is the only
	// endpoint permitted to see the synthetic key.
	var fallbackCalls atomic.Int32
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fallbackCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(fallback.Close)
	t.Setenv("HTTP_PROXY", fallback.URL)
	t.Setenv("HTTPS_PROXY", fallback.URL)
	socket := filepath.Join(t.TempDir(), "api.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var localCalls atomic.Int32
	server := http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		localCalls.Add(1)
		if r.URL.Path != "/graphql" || r.Header.Get("X-Api-Key") != fixtureNativeAPIKey {
			t.Error("native Unix socket did not receive its expected request")
		}
		http.Redirect(w, r, fallback.URL, http.StatusTemporaryRedirect)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	open := func() (*http.Client, func()) { return unraidGraphQLClientForSocket(socket) }
	got, err := collectUnraidGraphQL(context.Background(), model.Graph{}, time.Now(), syntheticNativeKey, verifiedNativeRelease, open)
	if err != nil || len(got.Coverage) != 1 || got.Coverage[0].Status != "unavailable" {
		t.Fatalf("unexpected redirect result: %+v %v", got.Coverage, err)
	}
	if localCalls.Load() != 3 || fallbackCalls.Load() != 0 {
		t.Fatalf("wrong endpoint used: local=%d fallback=%d", localCalls.Load(), fallbackCalls.Load())
	}
}
