package collector

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	fixtureNativeAPIKey = "synthetic-local-key"
	fixtureVMID         = "872ddbf2-7475-4cdc-a187-a84eec00a056"
)

func nativeGraphQLFixture(t *testing.T, response func(string) (int, string)) (func() (*http.Client, func()), *[]string) {
	t.Helper()
	var mu sync.Mutex
	queries := []string{}
	open := func() (*http.Client, func()) {
		return &http.Client{Transport: nativeStatusRoundTrip(func(r *http.Request) (*http.Response, error) {
			var payload struct {
				Query string `json:"query"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("request did not contain a GraphQL query: %v", err)
			}
			if r.URL.String() != unraidAPIURL || r.Method != http.MethodPost || r.Header.Get("x-api-key") != fixtureNativeAPIKey ||
				r.Header.Get("Origin") != "http://localhost" {
				t.Error("unexpected native GraphQL request")
			}
			mu.Lock()
			queries = append(queries, payload.Query)
			mu.Unlock()
			status, raw := response(payload.Query)
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(raw))}, nil
		})}, func() {}
	}
	return open, &queries
}

type nativeStatusRoundTrip func(*http.Request) (*http.Response, error)

func (f nativeStatusRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNativeGraphQLStatusObservations(t *testing.T) {
	rawContainerID := strings.Repeat("e", 64)
	diskID := model.StableID("disk", "disk2")
	vmID := model.StableID("vm", fixtureVMID)
	dockerNodeID := "container:" + rawContainerID
	base := model.Graph{Nodes: []model.Node{
		{ID: diskID, Kind: "disk", Name: "disk2"},
		{ID: "pool:opaque", Kind: "pool", Name: "cache"},
		{ID: vmID, Kind: "vm", Name: "test VM"},
		{ID: dockerNodeID, Kind: "container", Name: "test container", Attributes: map[string]string{"state": "created"}},
	}}
	for _, version := range []string{`version="7.2.9"`, "version=7.3.6", `version="7.4.1"`} {
		t.Run(version, func(t *testing.T) {
			open, queries := nativeGraphQLFixture(t, func(query string) (int, string) {
				switch query {
				case arrayStatusQuery:
					return 200, `{"data":{"array":{"state":"STARTED","disks":[{"name":"disk2","status":"DISK_OK"},{"name":"disk7","status":"DISK_DSBL"}]}}}`
				case dockerStatusQuery:
					return 200, `{"data":{"docker":{"containers":[{"id":"server-private:` + rawContainerID + `","state":"RUNNING","names":["raw-private"]}]}}}`
				case vmStatusQuery:
					return 200, `{"data":{"vms":{"domains":[{"id":"server-private:` + fixtureVMID + `","state":"SHUTOFF"}]}}}`
				default:
					t.Error("unexpected query")
					return 400, "{}"
				}
			})
			captured, err := collectUnraidGraphQL(context.Background(), base, time.Unix(0, 0), syntheticNativeKey,
				func() string { return version }, open)
			if err != nil || len(captured.Coverage) != 1 || captured.Coverage[0].Status != "complete" || len(*queries) != 3 {
				t.Fatalf("status collection failed: %+v, %v", captured.Coverage, err)
			}
			want := map[string]map[string]string{
				diskID:        {"unraid_api_array_state": "started", "unraid_api_disk_status": "disk_ok"},
				"pool:opaque": {"unraid_api_array_state": "started"},
				vmID:          {"unraid_api_vm_state": "shutoff"},
				dockerNodeID:  {"unraid_api_docker_state": "running"},
			}
			got := map[string]map[string]string{}
			for _, node := range captured.Nodes {
				got[node.ID] = node.Attributes
			}
			if !reflect.DeepEqual(got, want) || len(captured.Edges) != 0 || base.Nodes[3].Attributes["state"] != "created" {
				t.Fatalf("unexpected status overlays: %v", got)
			}
			wire, _ := json.Marshal(captured)
			if strings.Contains(string(wire), "server-private") || strings.Contains(string(wire), "raw-private") ||
				strings.Contains(string(wire), fixtureNativeAPIKey) {
				t.Fatal("native status capture retained raw API-only data")
			}
		})
	}
}

func TestNativeGraphQLDegradesWithoutReplacingInventory(t *testing.T) {
	diskTwo := model.StableID("disk", "disk2")
	diskThree := model.StableID("disk", "disk3")
	base := model.Graph{Nodes: []model.Node{
		{ID: diskTwo, Kind: "disk", Name: "disk2"},
		{ID: diskThree, Kind: "disk", Name: "disk3"},
	}}
	open, _ := nativeGraphQLFixture(t, func(query string) (int, string) {
		switch query {
		case arrayStatusQuery:
			return 200, `{"data":{"array":{"state":"STARTED","disks":[{"name":"disk2","status":"DISK_OK"},{"name":"disk2","status":"DISK_DSBL"},{"name":"disk3","status":"DISK_DSBL"},{"name":"malformed","status":{"sensitive":true}}]}},"errors":[{"message":"private-graphql-error"}]}`
		case dockerStatusQuery:
			return 403, `{"errors":[{"message":"private-graphql-error"}]}`
		default:
			return 200, `{"data":`
		}
	})
	got, err := collectUnraidGraphQL(context.Background(), base, time.Unix(0, 0), syntheticNativeKey, verifiedNativeRelease, open)
	if err != nil || len(got.Coverage) != 1 || got.Coverage[0].Status != "partial" {
		t.Fatalf("expected partial coverage: %+v, %v", got.Coverage, err)
	}
	for _, node := range got.Nodes {
		switch node.ID {
		case diskTwo:
			if node.Attributes["unraid_api_disk_status"] != "" {
				t.Fatal("duplicate API IDs should not add disputed state")
			}
		case diskThree:
			if node.Attributes["unraid_api_disk_status"] != "disk_dsbl" {
				t.Fatal("valid disk state was lost alongside malformed rows")
			}
		default:
			t.Fatalf("unexpected node %v", node)
		}
	}
	wire, _ := json.Marshal(got)
	if strings.Contains(string(wire), "private-graphql-error") || strings.Contains(string(wire), "sensitive") {
		t.Fatal("raw native API error data escaped the collector")
	}
}

func TestNativeGraphQLEnableAndFailureBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name       string
		key        func() ([]byte, error)
		version    func() string
		wantStatus string
		wantCall   bool
	}{
		{"disabled", func() ([]byte, error) { return nil, fs.ErrNotExist }, verifiedNativeRelease, "", false},
		{"unsafe-key", func() ([]byte, error) { return nil, fs.ErrPermission }, verifiedNativeRelease, "unavailable", false},
		{"invalid-key", func() ([]byte, error) { return []byte("fixture\nX-Unsafe: value"), nil }, verifiedNativeRelease, "unavailable", false},
		{"unverified-version", syntheticNativeKey, func() string { return `version="7.9.0"` }, "unavailable", false},
		{"invalid-response", syntheticNativeKey, verifiedNativeRelease, "unavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open, queried := nativeGraphQLFixture(t, func(string) (int, string) {
				return 200, strings.Repeat(" ", maxAPIReplyBytes) + "{}"
			})
			got, err := collectUnraidGraphQL(context.Background(), model.Graph{}, time.Unix(0, 0), tc.key, tc.version, open)
			if err != nil || (len(*queried) > 0) != tc.wantCall || len(got.Nodes) != 0 {
				t.Fatalf("unexpected boundary result: %+v %v", got.Coverage, err)
			}
			if tc.wantStatus == "" && len(got.Coverage) != 0 ||
				tc.wantStatus != "" && (len(got.Coverage) != 1 || got.Coverage[0].Status != tc.wantStatus) {
				t.Fatalf("unexpected coverage: %+v", got.Coverage)
			}
		})
	}
}

func TestNativeGraphQLCancelStopsAllOutstandingQueries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 3)
	open := func() (*http.Client, func()) {
		return &http.Client{Transport: nativeStatusRoundTrip(func(r *http.Request) (*http.Response, error) {
			started <- struct{}{}
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}, func() {}
	}
	done := make(chan model.Graph, 1)
	go func() {
		g, _ := collectUnraidGraphQL(ctx, model.Graph{}, time.Now(), syntheticNativeKey, verifiedNativeRelease, open)
		done <- g
	}()
	for range 3 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("native API fixture did not start the independent queries")
		}
	}
	cancel()
	select {
	case g := <-done:
		if len(g.Coverage) != 1 || g.Coverage[0].Status != "unavailable" || len(g.Nodes) != 0 {
			t.Fatalf("unexpected canceled status collection: %+v", g.Coverage)
		}
	case <-time.After(time.Second):
		t.Fatal("native API cancellation did not release the collector")
	}
}

func syntheticNativeKey() ([]byte, error) { return []byte(fixtureNativeAPIKey), nil }
func verifiedNativeRelease() string       { return `version="7.4.1"` }
