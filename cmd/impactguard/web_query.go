package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/server"
)

func webRoute(args []string) (string, error) {
	if len(args) != 2 || len(args[1]) > 4096 {
		return "", errors.New("invalid WebGUI request")
	}
	switch args[0] {
	case "health", "status", "graph", "components", "impact":
		return "/api/v1/" + args[0], nil
	default:
		return "", errors.New("invalid WebGUI route")
	}
}

// runWebQuery adapts the fixed read-only HTTP API to an anonymous pipe.
// The route, query and stream cannot open a host file or spawn a command.
func runWebQuery(args []string, input io.Reader, output io.Writer) error {
	path, err := webRoute(args)
	if err != nil {
		return err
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
		snapshot, err = graph.Decode(reader)
		if err != nil {
			return errors.New("unable to load inventory snapshot")
		}
	}
	req, err := http.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	req.URL.RawQuery = args[1]
	response := httptest.NewRecorder()
	server.Server{Graph: snapshot}.Handler().ServeHTTP(response, req)
	if _, err := fmt.Fprintf(output, "%d\n%s\n", response.Code, response.Header().Get("X-ImpactGuard-Snapshot-ID")); err != nil {
		return err
	}
	_, err = response.Body.WriteTo(output)
	return err
}
