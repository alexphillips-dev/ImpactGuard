package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/history"
	"github.com/alexphillips-dev/ImpactGuard/internal/hostevents"
	"github.com/alexphillips-dev/ImpactGuard/internal/inventory"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestPlannerRecheckPinnedStorageCapture(t *testing.T) {
	selected := model.Node{Kind: "storage_path", Name: "/mnt/user/fixture/example"}
	selected.ID = model.StableID("mount", "bind", selected.Name)
	other := model.Node{Kind: "storage_path", Name: "/mnt/fixture/example"}
	other.ID = model.StableID("mount", "bind", other.Name)
	observed := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	storageFixture := func(at string, withProof bool) model.Graph {
		path := selected
		path.Attributes = map[string]string{"storage_resolution": "virtual_share"}
		if withProof {
			path.Attributes[model.StorageFileVerificationAttribute] = model.StorageFileVerification{ObservedAt: at, Verified: 2, Complete: true}.Encode()
		}
		return model.Graph{SchemaVersion: "1.0", Origin: "unraid-storage", CollectedAt: at, Nodes: []model.Node{path, other},
			Coverage: []model.Coverage{{Source: "unraid-storage", Status: "complete"}, {Source: "storage-path-resolution", Status: "complete"}}}
	}
	for _, tc := range []struct {
		name, mover, behavior, response string
		status, calls                   int
		committed                       bool
	}{
		{name: "refresh pinned path", mover: "idle", status: 200, calls: 1, committed: true},
		{name: "mover active", mover: "active", status: 409, response: recheckStorageChanging},
		{name: "mount changes", mover: "idle", behavior: "remount", status: 409, calls: 1, response: recheckStorageChanging},
		{name: "mount changes after snapshot commit", mover: "idle", behavior: "late remount", status: 409, calls: 1, response: recheckStorageChanging, committed: true},
		{name: "mover starts after snapshot commit", mover: "idle", behavior: "late mover", status: 409, calls: 1, response: recheckStorageChanging, committed: true},
		{name: "receipt cannot be saved", mover: "idle", behavior: "receipt write failed", status: 409, calls: 1, response: recheckPlacementUnavailable, committed: true},
		{name: "stale digest", behavior: "stale", status: 409, response: recheckSnapshotChanged},
		{name: "invalid path id", behavior: "other", status: 400, response: recheckInvalid},
		{name: "no verified observation", mover: "idle", behavior: "no proof", status: 409, calls: 1, response: recheckPlacementUnavailable},
		{name: "no files could be inspected", mover: "idle", behavior: "unverified only", status: 409, calls: 1, response: recheckPlacementUnavailable},
		{name: "provider failure", mover: "idle", behavior: "failure", status: 409, calls: 1, response: recheckPlacementUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "state")
			providers := fixtureHostProviders()
			var workloadCalls int
			providers.Docker = func(context.Context) (model.Graph, error) {
				workloadCalls++
				return model.Graph{SchemaVersion: "1.0", Origin: "docker", CollectedAt: observed, Nodes: []model.Node{selected, other},
					Coverage: []model.Coverage{{Source: "docker", Status: "complete"}}}, nil
			}
			providers.Storage = func(context.Context, []model.Node) (model.Graph, error) { return storageFixture(observed, false), nil }
			if status, body := refreshInventory(dir, providers); status != 200 {
				t.Fatalf("seed capture returned %d %s", status, body)
			}
			if err := inventory.WriteAtomic(dir, "last-attempt", []byte("0")); err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(dir, "snapshot.json")
			before, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			request := nativeCaptureRequest{Scope: inventory.Scope{Storage: true}, Trigger: "webgui",
				PlannerSnapshot: history.ID(bytes.TrimSuffix(before, []byte{'\n'})), PlannerPath: selected.ID}
			switch tc.behavior {
			case "stale":
				request.PlannerSnapshot = strings.Repeat("f", 64)
			case "other":
				request.PlannerPath = other.ID
			case "receipt write failed":
				if err := os.Mkdir(filepath.Join(dir, storageObservationFile), 0700); err != nil {
					t.Fatal(err)
				}
			}
			var calls int
			mount := storageMountGeneration{Marker: "fixture", Digest: "native-fixture"}
			snapshotCommitted := func() bool {
				current, err := os.ReadFile(filename)
				return err == nil && !bytes.Equal(current, before)
			}
			gate := &captureStorageGate{sampleMount: func() storageMountGeneration {
				if tc.behavior == "late remount" && snapshotCommitted() {
					return storageMountGeneration{Marker: "late-remount", Digest: mount.Digest}
				}
				return mount
			}, readMover: func() hostevents.Mover {
				if tc.behavior == "late mover" && snapshotCommitted() {
					return hostevents.Mover{State: "active"}
				}
				return hostevents.Mover{State: tc.mover}
			}}
			gate.readPath = func(_ context.Context, paths []model.Node, target string) (model.Graph, error) {
				calls++
				if len(paths) != 2 || target != selected.ID {
					t.Fatalf("recheck only accepts the captured target and discovered paths: len=%d target=%q", len(paths), target)
				}
				if tc.behavior == "remount" {
					mount.Marker = "remounted"
				}
				if tc.behavior == "failure" {
					return model.Graph{}, errors.New("private-fault-fixture")
				}
				result := storageFixture(time.Now().UTC().Format(time.RFC3339Nano), tc.behavior != "no proof")
				if tc.behavior == "unverified only" {
					result.Nodes[0].Attributes[model.StorageFileVerificationAttribute] = model.StorageFileVerification{
						ObservedAt: result.CollectedAt, Unverified: 2,
					}.Encode()
				}
				return result, nil
			}
			status, body := refreshInventoryScoped(context.Background(), dir, providers, request, gate)
			if status != tc.status || tc.response != "" && body != tc.response || calls != tc.calls || workloadCalls != 1 {
				t.Fatalf("recheck = %d %s with %d recheck reads and %d workload reads", status, body, calls, workloadCalls)
			}
			after, err := os.ReadFile(filename)
			if err != nil || !bytes.Equal(before, after) != tc.committed {
				t.Fatalf("unexpected recheck publication for status %d: %v", status, err)
			}
			if status != 200 {
				if proof := readStorageObservation(dir); proof.ObservedAt != "" {
					t.Fatalf("failed recheck issued a storage receipt: %+v", proof)
				}
				return
			}
			captured, err := graph.Decode(bytes.NewReader(after))
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range captured.Coverage {
				if row.Source == "docker" && row.ObservedAt != observed {
					t.Fatalf("cached workload observation was retimestamped: %+v", row)
				}
			}
			for _, node := range captured.Nodes {
				proof, ok := model.DecodeStorageFileVerification(node.Attributes[model.StorageFileVerificationAttribute])
				if (node.ID == selected.ID) != ok || ok && (proof.Verified != 2 || proof.ObservedAt == observed) {
					t.Fatalf("unexpected path proof attached: %+v", node)
				}
			}
			if proof := readStorageObservation(dir); proof.Mount != mount || proof.ObservedAt == "" || proof.ObservedAt == observed {
				t.Fatalf("successful recheck did not issue a new storage receipt: %+v", proof)
			}
		})
	}
}

func TestPlannerRecheckFrameRejectsUntrustedTargets(t *testing.T) {
	snapshot := strings.Repeat("b", 64)
	request := nativeCaptureRequest{Scope: inventory.Scope{Storage: true}, Trigger: "webgui",
		PlannerSnapshot: snapshot, PlannerPath: "mount:" + snapshot}
	wire, err := json.Marshal(request)
	if parsed, parseErr := readCaptureScope(bytes.NewReader(wire)); err != nil || parseErr != nil || parsed.PlannerPath != request.PlannerPath {
		t.Fatalf("valid recheck frame could not be read: %v %v", err, parseErr)
	}
	for _, frame := range [][]byte{
		bytes.Replace(wire, []byte(request.PlannerPath), []byte("/mnt/private-fixture"), 1),
		bytes.Replace(wire, []byte(snapshot), []byte("wrong-capture"), 1),
		bytes.Replace(wire, []byte(`"Storage":true`), []byte(`"Storage":false`), 1),
		bytes.Replace(wire, []byte(`"webgui"`), []byte(`"watcher"`), 1),
	} {
		if _, err := readCaptureScope(bytes.NewReader(frame)); err == nil {
			t.Fatal("accepted an invalid recheck frame")
		}
	}
}
