package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/diagnostics"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/server"
)

const (
	nativeDiagnosticsFlag     = "--native-diagnostics"
	nativeDiagnosticsMax      = 32 << 10
	nativeStorageChangingFlag = "--storage-changing"
)

func webRoute(args []string) (string, error) {
	if len(args) != 2 || len(args[1]) > 4096 {
		return "", errors.New("invalid WebGUI request")
	}
	switch args[0] {
	case "health", "status", "graph", "components", "impact", "planner", "diagnostics", "history", "compare":
		return "/api/v1/" + args[0], nil
	default:
		return "", errors.New("invalid WebGUI route")
	}
}

func webStorageRoute(route string) bool {
	switch route {
	case "status", "impact", "planner", "diagnostics":
		return true
	default:
		return false
	}
}

// runWebQuery adapts the fixed read-only HTTP API to an anonymous pipe.
// The route, query and stream cannot open a host file or spawn a command.
func runWebQuery(args []string, input io.Reader, output io.Writer) error {
	var native *diagnostics.Native
	storageChanging := len(args) >= 3 && len(args) <= 4 && webStorageRoute(args[0]) && args[len(args)-1] == nativeStorageChangingFlag
	if storageChanging {
		args = args[:len(args)-1]
	}
	if len(args) == 3 && args[0] == "diagnostics" && args[2] == nativeDiagnosticsFlag {
		args = args[:2]
		meta, err := readNativeDiagnostics(input)
		if err != nil {
			return err
		}
		native = &meta
	}
	path, err := webRoute(args)
	if err != nil {
		return err
	}
	if args[0] == "history" || args[0] == "compare" {
		return runWebHistoryQuery(args[0], args[1], input, output)
	}
	reader := bufio.NewReader(input)
	snapshot := model.Graph{
		SchemaVersion: "1.0",
		CollectedAt:   time.Unix(0, 0).UTC().Format(time.RFC3339),
		Origin:        "unavailable",
		Coverage:      []model.Coverage{{Source: "unraid", Status: "unavailable", Detail: "Refresh inventory to capture the first snapshot."}},
	}
	snapshot.Normalize()
	if _, err := reader.Peek(1); !errors.Is(err, io.EOF) {
		captured, err := graph.Decode(reader)
		if err != nil {
			if native == nil {
				return errors.New("unable to load inventory snapshot")
			}
			native.SnapshotState = "invalid"
		} else {
			snapshot = captured
		}
	} else if native != nil && native.SnapshotState == "available" {
		native.SnapshotState = "invalid"
	}
	req, err := http.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	req.URL.RawQuery = args[1]
	response := httptest.NewRecorder()
	server.Server{Graph: snapshot, NativeDiagnostics: native, StorageChanging: storageChanging}.Handler().ServeHTTP(response, req)
	if _, err := fmt.Fprintf(output, "%d\n%s\n", response.Code, response.Header().Get("X-ImpactGuard-Snapshot-ID")); err != nil {
		return err
	}
	_, err = response.Body.WriteTo(output)
	return err
}

// The parent embeds a bounded, private metadata frame before the raw snapshot.
// Only the unprivileged child parses the snapshot or serves its diagnostic view.
func readNativeDiagnostics(input io.Reader) (diagnostics.Native, error) {
	var native diagnostics.Native
	var size uint32
	const invalidFrame = "unable to read native diagnostics state"
	if err := binary.Read(input, binary.BigEndian, &size); err != nil || size == 0 || size > nativeDiagnosticsMax {
		return native, errors.New(invalidFrame)
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(input, raw); err != nil || json.Unmarshal(raw, &native) != nil {
		return diagnostics.Native{}, errors.New(invalidFrame)
	}
	return native, nil
}
