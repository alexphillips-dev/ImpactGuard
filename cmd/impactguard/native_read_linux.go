package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/collector"
	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
)

type providerInput struct {
	Graph       *model.Graph `json:"graph,omitempty"`
	Paths       []model.Node `json:"paths,omitempty"`
	Targets     []string     `json:"targets,omitempty"`
	PathRecheck string       `json:"path_recheck,omitempty"`
}

var errNativeRead = errors.New("native read provider unavailable")

func nativeReadCommand(ctx context.Context, source string) *exec.Cmd {
	binary, err := os.Executable()
	if err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, binary, "host-read-provider", source)
	cmd.Dir = "/"
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "TZ=UTC", "GOMEMLIMIT=128MiB", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWPID}
	cmd.WaitDelay = 250 * time.Millisecond
	return cmd
}

type providerOutput struct{ data bytes.Buffer }

func (out *providerOutput) Write(data []byte) (int, error) {
	if len(data) > graph.MaxBytes-out.data.Len() {
		return 0, errNativeRead
	}
	return out.data.Write(data)
}

func nativeProvider(ctx context.Context, source string, input providerInput) (model.Graph, error) {
	data, err := json.Marshal(input)
	if err != nil || len(data) > graph.MaxBytes {
		return model.Graph{}, errNativeRead
	}
	cmd := nativeReadCommand(ctx, source)
	if cmd == nil {
		return model.Graph{}, errNativeRead
	}
	cmd.Stdin = bytes.NewReader(data)
	var output providerOutput
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		return model.Graph{}, errNativeRead
	}
	if source == "unraid-api" && bytes.Equal(bytes.TrimSpace(output.data.Bytes()), []byte("null")) {
		return model.Graph{}, nil
	}
	return graph.Decode(&output.data)
}

// Each operation fixes the adapter, its network eligibility, and its input
// shape. The worker exposes no pathname, URL, command name, or command flags
// supplied by the caller. Storage paths identify metadata probes only.
func hostReadProvider(args []string) error {
	if len(args) != 1 || os.Geteuid() != 0 || os.Getpid() != 1 {
		return errNativeRead
	}
	source := args[0]
	stream := nativeEventStream(source)
	var socket, storage bool
	switch source {
	case "docker", "libvirt", "docker-engine", "unraid-api", "docker-refresh", "libvirt-refresh":
		socket = true
	case "storage":
		storage = true
	case "docker-templates", "operator-dependencies":
	default:
		if stream == nil {
			return errNativeRead
		}
		socket = true
	}
	if err := confineNativeReader(socket, storage); err != nil {
		return err
	}
	ctx := context.Background() // The supervising command owns the deadline.
	if stream != nil {
		stream.Stdout = os.Stdout
		if err := stream.Run(); err != nil {
			return errNativeRead
		}
		return nil
	}
	input, err := readProviderInput(source, os.Stdin)
	if err != nil {
		return err
	}
	var g model.Graph
	switch source {
	case "docker":
		g, err = collector.CollectUnraidDocker(ctx)
	case "libvirt":
		g, err = collector.CollectLibvirt(ctx)
	case "storage":
		if input.PathRecheck != "" {
			g, err = collector.CollectStorageWithPathRecheck(ctx, input.Paths, input.PathRecheck)
		} else {
			g, err = collector.CollectStorage(ctx, input.Paths)
		}
	case "docker-templates":
		g, err = collector.CollectDockerTemplates(ctx, *input.Graph)
	case "docker-engine":
		g, err = collector.CollectDockerEngine(ctx, *input.Graph)
	case "operator-dependencies":
		g, err = collector.CollectOperatorDependencies(ctx, *input.Graph)
	case "unraid-api":
		g, err = collector.CollectUnraidGraphQL(ctx, *input.Graph)
	case "docker-refresh":
		g, err = collector.RefreshUnraidDocker(ctx, *input.Graph, input.Targets)
	case "libvirt-refresh":
		g, err = collector.RefreshLibvirtDomains(ctx, *input.Graph, input.Targets)
	}
	if err != nil {
		return errNativeRead
	}
	if source == "unraid-api" && g.SchemaVersion == "" {
		return json.NewEncoder(os.Stdout).Encode(nil)
	}
	return writeNativeGraph(os.Stdout, g)
}

func writeNativeGraph(out io.Writer, g model.Graph) error {
	raw, err := graph.MarshalNormalized(g)
	if err != nil {
		return err
	}
	_, err = out.Write(raw)
	return err
}

func readProviderInput(source string, input io.Reader) (providerInput, error) {
	var request providerInput
	raw, err := io.ReadAll(io.LimitReader(input, graph.MaxBytes+1))
	if err != nil || len(raw) > graph.MaxBytes || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return request, errNativeRead
	}
	if err := strictjson.Check(raw, "attributes"); err != nil {
		return request, errNativeRead
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
		return request, errNativeRead
	}
	wantsGraph := source != "docker" && source != "libvirt" && source != "storage"
	wantsTargets := source == "docker-refresh" || source == "libvirt-refresh"
	if wantsGraph != (request.Graph != nil) || !wantsTargets && len(request.Targets) > 0 ||
		len(request.Targets) > maxActivityTargets || source != "storage" && len(request.Paths) > 0 {
		return request, errNativeRead
	}
	if request.PathRecheck != "" && (source != "storage" || !validPathRecheckID(request.PathRecheck)) {
		return request, errNativeRead
	}
	return request, nil
}

func nativeEventStream(source string) *exec.Cmd {
	if source == "docker-events" {
		cmd := exec.Command("/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "events",
			"--filter", "type=container", "--filter", "type=network", "--format",
			`[{{json .Type}},{{json .Action}},{{json .ID}},{{json .Actor.Attributes.container}}]`)
		cmd.Env = []string{"LANG=C", "PATH=/usr/bin:/bin", "DOCKER_CONFIG=/run/impactguard/docker-cli", "HOME=/"}
		return cmd
	}
	var event string
	switch source {
	case "libvirt-events":
		event = "lifecycle"
	case "libvirt-device-added-events":
		event = "device-added"
	case "libvirt-device-removed-events":
		event = "device-removed"
	default:
		return nil
	}
	cmd := exec.Command("/usr/bin/stdbuf", "-oL", "/usr/bin/virsh", "--readonly", "--connect", "qemu:///system", "event", "--event", event, "--loop")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	return cmd
}
