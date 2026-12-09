package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const verificationFixtureMounts = storageTestMounts +
	"27 20 0:40 / /mnt/user rw - fuse.shfs shfs rw\n" +
	"28 27 0:41 / /mnt/user/appdata/example/external rw - nfs tmpfs rw\n"

type verificationDirectory struct{ names []string }

func (d *verificationDirectory) Readdirnames(n int) ([]string, error) {
	if len(d.names) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(d.names))
	names := d.names[:n]
	d.names = d.names[n:]
	return names, nil
}

func (*verificationDirectory) Close() error { return nil }

func verificationFixtureMetadata(t *testing.T) (directory, file, replacement fs.FileInfo) {
	t.Helper()
	root := t.TempDir()
	directory, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	statFile := func(name string) fs.FileInfo {
		f, err := os.Create(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	return directory, statFile("one"), statFile("two")
}

func TestCollectStorageVerifiesMixedShareFiles(t *testing.T) {
	const path = "/mnt/user/appdata/example"
	const hiddenName = "private-fixture-name"
	directory, file, replacement := verificationFixtureMetadata(t)
	for _, changeMount := range []bool{false, true} {
		t.Run(fmt.Sprintf("mount_change=%t", changeMount), func(t *testing.T) {
			baseRead := fixtureStorageReader(storageTestDisks, storageTestShares, verificationFixtureMounts)
			reads := 0
			read := func(ctx context.Context, name string) ([]byte, error) {
				if name == unraidMountInfo {
					reads++
					if changeMount && reads > 1 {
						return []byte(strings.Replace(verificationFixtureMounts, "\n21 20 ", "\n31 20 ", 1)), nil
					}
				}
				return baseRead(ctx, name)
			}
			placements := map[string]string{
				path + "/" + hiddenName: "cache_apps",
				path + "/nested/file":   "cache_data",
				path + "/array":         "disk1",
				path + "/duplicate":     "cache_apps,disk1",
				path + "/moving":        "cache_apps",
				path + "/replaced":      "cache_apps",
			}
			locationsSeen := map[string]int{}
			var replaced int
			readers := storageFileReaders{
				directory: func(name, mount string) (storageDirectory, error) {
					if mount != "27" {
						t.Fatalf("wrong user share mount %q", mount)
					}
					switch name {
					case path:
						return &verificationDirectory{names: []string{hiddenName, "nested", "array", "duplicate", "moving", "replaced", "alias", "external"}}, nil
					case path + "/nested":
						return &verificationDirectory{names: []string{"file"}}, nil
					default:
						t.Fatalf("opened unsupported directory %q", name)
						return nil, fs.ErrInvalid
					}
				},
				stat: func(name, mount string) (fs.FileInfo, error) {
					if strings.HasPrefix(name, path+"/external") {
						t.Fatalf("probed a nested remote mount %q", name)
					}
					switch name {
					case path, path + "/nested":
						return directory, nil
					case path + "/alias":
						return simpleStorageInfo{mode: fs.ModeSymlink}, nil
					case "/mnt/cache_apps/appdata/example/replaced":
						replaced++
						if replaced == 2 {
							return replacement, nil
						}
					}
					for prefix, want := range map[string]string{"/mnt/cache_apps/": "21", "/mnt/cache_data/": "22", "/mnt/disk1/": "25", "/mnt/user/": "27"} {
						if strings.HasPrefix(name, prefix) && mount != want {
							t.Fatalf("wrong mount for %q: got %q, want %q", name, mount, want)
						}
					}
					return file, nil
				},
				locations: func(name, mount string) (string, error) {
					where, ok := placements[name]
					if !ok || mount != "27" {
						t.Fatalf("unexpected file location check %q on %q", name, mount)
					}
					locationsSeen[name]++
					if name == path+"/moving" && locationsSeen[name] > 1 {
						return "disk1", nil
					}
					return where, nil
				},
			}
			graph, err := collectStorageWithReaders(context.Background(),
				[]model.Node{{ID: "path", Kind: "storage_path", Name: path}}, read,
				fixtureStoragePaths(func(string) (fs.FileInfo, error) { return directory, nil }, nil,
					func(string) (string, error) { return "cache_apps", nil }), readers, storageHealthReaders{})
			if err != nil {
				t.Fatal(err)
			}
			pathIndex := slices.IndexFunc(graph.Nodes, func(n model.Node) bool { return n.ID == "path" })
			node := graph.Nodes[pathIndex]
			snapshot, ok := model.DecodeStorageFileVerification(node.Attributes[model.StorageFileVerificationAttribute])
			if !ok || snapshot.Complete || snapshot.ObservedAt != graph.CollectedAt || node.Attributes["storage_resolution"] != "virtual_share" {
				t.Fatalf("unexpected partial path proof: %+v", snapshot)
			}
			wantPools := map[string]int{model.StableID("pool", "cache_apps"): 1, model.StableID("pool", "cache_data"): 1}
			wantVerified, wantMultiple, wantUnverified := 3, 1, 4
			if changeMount {
				wantVerified, wantMultiple, wantUnverified = 0, 0, 8
				wantPools = nil
			}
			if snapshot.Verified != wantVerified || snapshot.MultipleLocations != wantMultiple || snapshot.Unverified != wantUnverified ||
				len(snapshot.Pools) != len(wantPools) {
				t.Fatalf("incorrect verification totals: %+v", snapshot)
			}
			for _, pool := range snapshot.Pools {
				if wantPools[pool.PoolID] != pool.Files {
					t.Fatalf("incorrect verification for pool: %+v", pool)
				}
			}
			for _, edge := range graph.Edges {
				if edge.Relation == "hosted_on" && edge.Confidence != "inferred" {
					t.Fatalf("overstated backing for the virtual path: %+v", edge)
				}
			}
			extra := slices.ContainsFunc(graph.Edges, func(e model.Edge) bool {
				return e.From == "path" && e.To == model.StableID("pool", "cache_data") && e.Relation == "hosted_on"
			})
			if extra == changeMount {
				t.Fatal("new backing candidate should be published only with current proof")
			}
			if encoded, err := json.Marshal(graph); err != nil || strings.Contains(string(encoded), hiddenName) {
				t.Fatalf("descendant filename left verifier: %v", err)
			}
		})
	}
}

func TestStoragePathRecheckScansRequestedPathFirstWithExpandedBound(t *testing.T) {
	const root = "/mnt/user/appdata/"
	const selected = root + "selected"
	const other = root + "other"
	directory, file, _ := verificationFixtureMetadata(t)
	names := make([]string, 256)
	for i := range names {
		names[i] = fmt.Sprintf("file-%d", i)
	}
	var opens []string
	readers := storageFileReaders{
		stat: func(name, _ string) (fs.FileInfo, error) {
			if name == selected || name == other {
				return directory, nil
			}
			return file, nil
		},
		locations: func(string, string) (string, error) { return "cache_apps", nil },
		directory: func(name, _ string) (storageDirectory, error) {
			opens = append(opens, name)
			return &verificationDirectory{names: names}, nil
		},
	}
	paths := []model.Node{
		{ID: "a-other", Name: other, Kind: "storage_path"},
		{ID: "z-chosen", Name: selected, Kind: "storage_path"},
	}
	g, err := collectStorageWithPathRecheck(context.Background(), paths, "z-chosen",
		fixtureStorageReader(storageTestDisks, storageTestShares, verificationFixtureMounts),
		fixtureStoragePaths(func(string) (fs.FileInfo, error) { return directory, nil }, nil,
			func(string) (string, error) { return "cache_apps", nil }), readers, storageHealthReaders{})
	if err != nil || !slices.Equal(opens, []string{selected, other}) || paths[0].Name != other {
		t.Fatalf("recheck did not prioritize only its selected path: opens=%v err=%v", opens, err)
	}
	checks := map[string]model.StorageFileVerification{}
	for _, node := range g.Nodes {
		if proof, ok := model.DecodeStorageFileVerification(node.Attributes[model.StorageFileVerificationAttribute]); ok {
			checks[node.ID] = proof
		}
	}
	if proof := checks["z-chosen"]; proof.Verified != len(names) || !proof.Complete || proof.ObservedAt != g.CollectedAt {
		t.Fatalf("selected path lacks expanded proof: %+v", proof)
	}
	if proof := checks["a-other"]; proof.Verified != maxStorageEntriesPerPath-1 || proof.Complete || proof.ObservedAt != g.CollectedAt {
		t.Fatalf("other path should receive an ordinary fresh scan: %+v", proof)
	}
}

func TestStorageVerificationVisitsNestedFilesWithinWideDirectoryBudget(t *testing.T) {
	const root = "/mnt/user/appdata/example"
	directory, file, _ := verificationFixtureMetadata(t)
	mounts, reason := parseMountTable([]byte(verificationFixtureMounts))
	if reason != "" {
		t.Fatal(reason)
	}
	poolNode := model.Node{ID: "pool:cache_apps", Kind: "pool", Name: "cache_apps"}
	volumes := map[string]storageVolume{"cache_apps": {
		node: poolNode, mountPoint: "/mnt/cache_apps", mounted: true, filesystem: "btrfs", devices: []string{"sdc"},
	}}
	names := make([]string, 1000)
	for i := range names {
		names[i] = fmt.Sprintf("folder-%d", i)
	}
	readers := storageFileReaders{
		directory: func(name, _ string) (storageDirectory, error) {
			if name == root {
				return &verificationDirectory{names: names}, nil
			}
			return &verificationDirectory{names: []string{"file"}}, nil
		},
		stat: func(name, _ string) (fs.FileInfo, error) {
			if strings.HasSuffix(name, "/file") {
				return file, nil
			}
			return directory, nil
		},
		locations: func(string, string) (string, error) { return "cache_apps", nil },
	}
	proof, used := scanStorageFiles(context.Background(), root, "27", volumes, mounts, readers, 8)
	if used != 8 || proof.Complete || proof.Verified != 3 || len(proof.Pools) != 1 || proof.Pools[0].Files != 3 {
		t.Fatalf("wide root starved verification or exceeded budget: used %d, proof %+v", used, proof)
	}
	proof, used = scanStorageFiles(context.Background(), root+"/file", "27", volumes, mounts, readers, 1)
	if used != 1 || !proof.Complete || proof.Verified != 1 {
		t.Fatalf("regular-file scope did not complete: used %d, proof %+v", used, proof)
	}
}
