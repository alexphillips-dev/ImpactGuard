package collector

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestNativeDockerRefreshInspectsOnlyAffectedContainer(t *testing.T) {
	ctx := context.Background()
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	baseline, err := collectDocker(ctx, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "ls" {
			return []byte(a + "\n" + b), nil
		}
		return []byte(`{"Id":"` + args[4] + `","Name":"/fixture-` + args[4][:1] + `","Status":"exited"}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var inspected []string
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "ls" {
			return []byte(a + "\n" + b), nil
		}
		mu.Lock()
		inspected = append(inspected, args[4])
		mu.Unlock()
		return []byte(`{"Id":"` + args[4] + `","Name":"/fixture-` + args[4][:1] + `","Status":"running"}`), nil
	}
	refreshed, err := refreshUnraidDocker(ctx, baseline, []string{a}, run)
	if err != nil || len(inspected) != 1 || inspected[0] != a || len(refreshed.Nodes) != 2 {
		t.Fatalf("incremental refresh: %v, inspected %d, nodes %d", err, len(inspected), len(refreshed.Nodes))
	}
	if refreshed.Nodes[0].Attributes["state"] != "running" || refreshed.Nodes[1].Attributes["state"] != "exited" {
		t.Fatal("targeted refresh changed an unaffected container")
	}
	baseline.Nodes[0].Attributes["network_mode"] = "container:fixture-b"
	if _, err := refreshUnraidDocker(ctx, baseline, []string{b}, run); !errors.Is(err, errFullInventoryRequired) {
		t.Fatalf("namespace peers must use fully resolved refresh: %v", err)
	}
}

func TestNativeLibvirtRefreshInspectsOnlyAffectedDomain(t *testing.T) {
	ctx := context.Background()
	raw := func(id string) []byte {
		return []byte(`<domain type="kvm"><name>fixture-` + id[:1] + `</name><uuid>` + id + `</uuid></domain>`)
	}
	var inspected []string
	run := func(_ context.Context, args ...string) ([]byte, error) {
		switch args[0] {
		case "list":
			return []byte(testVM1 + "\n" + testVM2), nil
		case "dumpxml":
			inspected = append(inspected, args[1])
			return raw(args[1]), nil
		case "dominfo":
			return []byte("State: shut off\n"), nil
		default:
			return nil, errors.New("unexpected fixture request")
		}
	}
	initial, err := collectLibvirt(ctx, run, false)
	if err != nil {
		t.Fatal(err)
	}
	inspected = nil
	graph, err := refreshLibvirtDomains(ctx, initial, []string{"fixture-a"}, run)
	if err != nil || len(inspected) != 1 || inspected[0] != testVM1 || len(graph.Nodes) != 2 {
		t.Fatalf("incremental VM refresh: %v, inspected %d, nodes %d", err, len(inspected), len(graph.Nodes))
	}
	if _, err := refreshLibvirtDomains(ctx, model.Graph{}, []string{"unknown"}, run); !errors.Is(err, errFullInventoryRequired) {
		t.Fatalf("unknown domain event must trigger full collection: %v", err)
	}
}
