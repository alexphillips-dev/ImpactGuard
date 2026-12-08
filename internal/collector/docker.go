package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	dockerInspectLimit   = 4 << 20
	dockerCaptureLimit   = 8 << 20
	dockerWorkers        = 6
	dockerContainerLimit = 500
)

var dockerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

// dockerInspectFormat selects values before Docker CLI writes any payload.
// Docker's unformatted inspect also includes environment and label values.
const dockerInspectFormat = `{"Id":{{json .Id}},"Name":{{json .Name}},"ImageRef":{{json .Config.Image}},"ImageID":{{json .Image}},"Status":{{json .State.Status}},"Running":{{json .State.Running}},"NetworkMode":{{json .HostConfig.NetworkMode}},"Mounts":[{{range $index,$mount := .Mounts}}{{if $index}},{{end}}{"Type":{{json $mount.Type}},"Source":{{json $mount.Source}},"Destination":{{json $mount.Destination}},"RW":{{json $mount.RW}}}{{end}}],"Networks":{ {{range $name,$net := .NetworkSettings.Networks}}{{json $name}}:{"NetworkID":{{json $net.NetworkID}},"EndpointID":{{json $net.EndpointID}}},{{end}}"":null},"ConfiguredPorts":{{json .HostConfig.PortBindings}},"LivePorts":{{json .NetworkSettings.Ports}}}`

type commandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

type boundedOutput struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		return 0, errors.New("collector output exceeds limit")
	}
	return b.buf.Write(p)
}

func runBounded(ctx context.Context, outputLimit int, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.WaitDelay = time.Second
	output := &boundedOutput{limit: outputLimit}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return output.buf.Bytes(), nil
}

func realRun(ctx context.Context, name string, args ...string) ([]byte, error) {
	return runBounded(ctx, dockerInspectLimit, nil, name, args...)
}

type dockerContainer struct {
	ID          string
	Name        string
	ImageRef    string
	ImageID     string
	Status      string
	Running     bool
	NetworkMode string
	Mounts      []struct {
		Type, Source, Destination string
		RW                        bool
	}
	Networks        map[string]*struct{ NetworkID, EndpointID string }
	ConfiguredPorts map[string][]dockerBinding
	LivePorts       map[string][]dockerBinding
}

type dockerBinding struct{ HostIP, HostPort string }

// CollectDocker reads the operator-selected Docker CLI context for development.
func CollectDocker(ctx context.Context) (model.Graph, error) {
	return collectDocker(ctx, realRun)
}

// CollectUnraidDocker pins the local socket and excludes inherited Docker CLI
// configuration, contexts and credentials from the privileged helper.
func CollectUnraidDocker(ctx context.Context) (model.Graph, error) {
	return collectDocker(ctx, func(ctx context.Context, _ string, args ...string) ([]byte, error) {
		const socket = "unix:///var/run/docker.sock"
		env := []string{"LANG=C", "PATH=/usr/bin:/bin", "DOCKER_CONFIG=/run/impactguard/docker-cli", "HOME=/"}
		return runBounded(ctx, dockerInspectLimit, env, "/usr/bin/docker", append([]string{"--host", socket}, args...)...)
	})
}

func collectDocker(ctx context.Context, run commandRunner) (model.Graph, error) {
	capture := time.Now().UTC().Format(time.RFC3339)
	g := model.Graph{SchemaVersion: "1.0", CollectedAt: capture, Origin: "docker-cli",
		Coverage: []model.Coverage{{Source: "docker", Status: "complete", Detail: "Container runtime, mounts, and observed network assignments; Unraid templates are outside this source."}}}
	timed, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := run(timed, "docker", "container", "ls", "--all", "--quiet", "--no-trunc")
	if err != nil {
		return g, errors.New("Docker inventory unavailable; check daemon state and local permissions")
	}
	ids := strings.Fields(string(out))
	unique := make(map[string]bool, len(ids))
	valid := make([]string, 0, min(len(ids), dockerContainerLimit))
	omitted := 0
	for _, id := range ids {
		if unique[id] {
			continue
		}
		unique[id] = true
		if !dockerID.MatchString(id) || len(valid) >= dockerContainerLimit {
			omitted++
			continue
		}
		valid = append(valid, id)
	}

	inspected := make([]dockerContainer, len(valid))
	jobs := make(chan int, len(valid))
	for i := range valid {
		jobs <- i
	}
	close(jobs)
	var workers sync.WaitGroup
	var capturedBytes atomic.Int64
	for range min(dockerWorkers, len(valid)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				if timed.Err() != nil {
					return
				}
				id := valid[i]
				raw, err := run(timed, "docker", "container", "inspect", "--format", dockerInspectFormat, id)
				if err != nil || len(raw) > dockerInspectLimit || capturedBytes.Add(int64(len(raw))) > dockerCaptureLimit {
					continue
				}
				var c dockerContainer
				if err := json.Unmarshal(raw, &c); err == nil && c.ID == id && strings.Trim(c.Name, "/ ") != "" {
					inspected[i] = c
				}
			}
		}()
	}
	workers.Wait()

	nodes := map[string]model.Node{}
	containerNames := make(map[string]string, len(inspected))
	addEdge := func(from, to, relation, detail string) {
		g.Edges = append(g.Edges, model.Edge{From: from, To: to, Relation: relation, Confidence: "observed",
			Evidence: []model.Evidence{{Source: "docker inspect", Detail: detail, ObservedAt: capture}}})
	}
	for _, c := range inspected {
		if c.ID == "" {
			omitted++
			continue
		}
		id := "container:" + c.ID
		attrs := map[string]string{
			"image": c.ImageRef, "image_id": c.ImageID, "state": c.Status, "network_mode": c.NetworkMode,
		}
		for field, ports := range map[string]map[string][]dockerBinding{"ports_configured": c.ConfiguredPorts, "ports_live": c.LivePorts} {
			if len(ports) != 0 {
				raw, _ := json.Marshal(ports)
				attrs[field] = string(raw)
			}
		}
		name := strings.TrimPrefix(c.Name, "/")
		nodes[id] = model.Node{ID: id, Kind: "container", Name: name, Attributes: attrs}
		if _, exists := containerNames[name]; exists {
			containerNames[name] = "" // A rename during inspect made the name ambiguous.
		} else {
			containerNames[name] = id
		}

		binds := make([]dockerBindConfig, 0, len(c.Mounts))
		for _, m := range c.Mounts {
			switch m.Type {
			case "bind", "volume":
			default:
				continue
			}
			if strings.TrimSpace(m.Source) == "" {
				continue
			}
			if m.Type == "bind" {
				binds = append(binds, dockerBindConfig{Source: m.Source, Destination: m.Destination, ReadOnly: !m.RW})
			}
			target := model.StableID("mount", m.Type, m.Source)
			nodes[target] = model.Node{ID: target, Kind: "storage_path", Name: m.Source, Attributes: map[string]string{"mount_type": m.Type}}
			detail := fmt.Sprintf("%s mount %s from %s (writable: %t)", m.Type, m.Destination, m.Source, m.RW)
			addEdge(id, target, "mounts", detail)
		}
		mountConfig, _ := json.Marshal(binds)
		attrs["docker_bind_mounts"] = string(mountConfig)
		for name, net := range c.Networks {
			if name == "" || net == nil {
				continue
			}
			target := model.StableID("docker-network-name", name)
			if dockerID.MatchString(net.NetworkID) {
				target = "docker-network:" + net.NetworkID
			}
			if nodes[target].ID == "" || name < nodes[target].Name {
				nodes[target] = model.Node{ID: target, Kind: "network", Name: name, Attributes: map[string]string{"namespace": "docker"}}
			}
			relation, detail := "configured_for", "Stored Docker network assignment: "+name
			if c.Running && dockerID.MatchString(net.NetworkID) && dockerID.MatchString(net.EndpointID) {
				relation, detail = "attached_to", "Active Docker endpoint on "+name
			}
			addEdge(id, target, relation, detail)
		}
	}
	unresolved := false
	for _, c := range inspected {
		ref, explicit := strings.CutPrefix(c.NetworkMode, "container:")
		if c.ID == "" || !explicit {
			continue
		}
		from := "container:" + c.ID
		to := namespaceTarget(ref, inspected, nodes, containerNames, omitted == 0)
		if to == "" || from == to {
			unresolved = true
			continue
		}
		addEdge(from, to, "shares_network_namespace", "Docker explicitly uses the referenced container's network namespace")
	}
	for _, node := range nodes {
		g.Nodes = append(g.Nodes, node)
	}
	if omitted != 0 {
		g.Coverage[0].Status = "partial"
		g.Warnings = append(g.Warnings, fmt.Sprintf("%d Docker inventory entries could not be inspected within the capture limits.", omitted))
	}
	if unresolved {
		g.Coverage = append(g.Coverage, model.Coverage{
			Source: "docker-dependencies", Status: "partial",
			Detail: "Some explicit Docker network namespace references could not be resolved from the captured inventory.",
		})
	}
	g.Normalize()
	return g, g.Validate()
}

// Match Moby's lookup order. A short ID is trustworthy only when the
// inventory can establish uniqueness across all containers.
func namespaceTarget(ref string, inspected []dockerContainer, nodes map[string]model.Node, names map[string]string, complete bool) string {
	if ref == "" {
		return ""
	}
	if id := "container:" + ref; nodes[id].Kind == "container" {
		return id
	}
	if id, exists := names[strings.TrimPrefix(ref, "/")]; exists {
		return id
	}
	if !complete {
		return ""
	}
	var match string
	for _, c := range inspected {
		if strings.HasPrefix(c.ID, ref) {
			if match != "" {
				return ""
			}
			match = "container:" + c.ID
		}
	}
	return match
}
