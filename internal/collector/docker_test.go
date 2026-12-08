package collector

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestDockerOutputLimitAppliesToIOCopy(t *testing.T) {
	src := struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 4096))}
	var output boundedOutput
	output.limit = 64
	if _, err := io.Copy(&output, src); err == nil || output.buf.Len() > output.limit {
		t.Fatal("io.Copy bypassed collector output limit")
	}
}
func TestCollectDockerParsesSelectedMetadata(t *testing.T) {
	a, b, net, endpoint := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	fake := func(_ context.Context, cmd string, args ...string) ([]byte, error) {
		if cmd != "docker" || args[0] != "container" {
			return nil, errors.New("unexpected command")
		}
		if args[1] == "ls" {
			if strings.Join(args, " ") != "container ls --all --quiet --no-trunc" {
				return nil, errors.New("incomplete inventory request")
			}
			return []byte(a + "\n" + b), nil
		}
		if args[1] != "inspect" || args[2] != "--format" || !strings.Contains(args[3], ".Config.Image") ||
			strings.Contains(args[3], ".Env") || strings.Contains(args[3], ".Labels") {
			return nil, errors.New("unexpected inspect format")
		}
		running, status := "false", "exited"
		if args[4] == a {
			running, status = "true", "running"
		}
		return []byte(`{"Id":"` + args[4] + `","Name":"/test-` + args[4][:1] + `","ImageRef":"demo:latest","Status":"` + status + `","Running":` + running + `,"Mounts":[{"Type":"bind","Source":"/mnt/user/appdata/test","Destination":"/config","RW":true}],"Networks":{"bridge":{"NetworkID":"` + net + `","EndpointID":"` + endpoint + `"}},"Env":["PASSWORD=secret"]}`), nil
	}
	g, err := collectDocker(context.Background(), fake)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 4 || len(g.Edges) != 4 || g.Coverage[0].Status != "complete" {
		t.Fatalf("unexpected graph: %+v", g)
	}
	if g.Edges[0].Relation != "attached_to" || g.Edges[2].Relation != "configured_for" {
		t.Fatalf("could not distinguish live and stopped assignments: %+v", g.Edges)
	}
	for _, edge := range g.Edges {
		if strings.HasPrefix(edge.To, "container:") || edge.Evidence[0].ObservedAt == "" {
			t.Fatalf("peer dependency or missing date: %+v", edge)
		}
	}
	raw, _ := json.Marshal(g)
	if strings.Contains(string(raw), "secret") {
		t.Fatal("non-allowlisted environment value leaked")
	}
}

func TestCollectDockerPartialAndEmpty(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	g, err := collectDocker(context.Background(), func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[1] == "ls" {
			return []byte(a + "\n" + b + "\n--malformed"), nil
		}
		if args[4] == a {
			return []byte(`{"Id":"` + a + `","Name":"/present"}`), nil
		}
		return nil, errors.New("disappeared")
	})
	if err != nil || len(g.Nodes) != 1 || g.Coverage[0].Status != "partial" {
		t.Fatalf("partial inventory not retained: %v, %+v", err, g)
	}
	g, err = collectDocker(context.Background(), func(_ context.Context, _ string, _ ...string) ([]byte, error) { return nil, nil })
	if err != nil || g.Nodes == nil || g.Edges == nil || g.Coverage[0].Status != "complete" {
		t.Fatalf("empty running daemon is valid inventory: %v, %+v", err, g)
	}
}

func TestDockerFailure(t *testing.T) {
	_, err := collectDocker(context.Background(), func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("offline confidential")
	})
	if err == nil || strings.Contains(err.Error(), "confidential") {
		t.Fatal("expected sanitized Docker error")
	}
}

func TestDockerNamespaceReferencesUseCapturedIDsAndNames(t *testing.T) {
	source := strings.Repeat("d", 64)
	target := strings.Repeat("a", 64)
	other := "ab" + strings.Repeat("b", 62)
	for _, test := range []struct {
		name, ref, want string
		incomplete      bool
	}{
		{name: "full ID", ref: target, want: target},
		{name: "exact name", ref: "vpn", want: target},
		{name: "name with slash", ref: "/vpn", want: target},
		{name: "name precedes short ID", ref: "aa", want: other},
		{name: "unique short ID", ref: "aaa", want: target},
		{name: "ambiguous short ID", ref: "a"},
		{name: "incomplete inventory cannot establish short ID uniqueness", ref: "aaa", incomplete: true},
		{name: "missing name", ref: "missing"},
		{name: "self reference", ref: source},
		{name: "empty reference"},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if args[1] == "ls" {
					return []byte(source + "\n" + target + "\n" + other), nil
				}
				switch args[4] {
				case source:
					return json.Marshal(dockerContainer{ID: source, Name: "/client", NetworkMode: "container:" + test.ref})
				case target:
					return json.Marshal(dockerContainer{ID: target, Name: "/vpn"})
				default:
					if test.incomplete {
						return nil, errors.New("disappeared")
					}
					return json.Marshal(dockerContainer{ID: other, Name: "/aa"})
				}
			}
			g, err := collectDocker(context.Background(), run)
			if err != nil {
				t.Fatal(err)
			}
			if test.want != "" {
				if len(g.Edges) != 1 || g.Edges[0].From != "container:"+source || g.Edges[0].To != "container:"+test.want ||
					g.Edges[0].Relation != "shares_network_namespace" || len(g.Coverage) != 1 {
					t.Fatalf("unexpected resolved graph: %+v", g)
				}
			} else if len(g.Edges) != 0 || len(g.Coverage) != 2 ||
				g.Coverage[1].Source != "docker-dependencies" || g.Coverage[1].Status != "partial" {
				t.Fatalf("unresolved namespace reference was not reported: %+v", g)
			}
		})
	}
}
