package collector

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	libvirtURI       = "qemu:///system"
	libvirtMaxResult = 1 << 20
	libvirtMaxVMs    = 256
)

var libvirtUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

type virshRunner func(context.Context, ...string) ([]byte, error)

// CollectLibvirt opens a local read-only connection and reads domain metadata.
// It does not open VM disk paths, ask libvirt for security data, or retain XML.
func CollectLibvirt(ctx context.Context) (model.Graph, error) {
	return collectLibvirt(ctx, runVirsh)
}

func runVirsh(ctx context.Context, args ...string) ([]byte, error) {
	perCommand, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(perCommand, "/usr/bin/virsh", append([]string{"--readonly", "--connect", libvirtURI}, args...)...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.WaitDelay = 200 * time.Millisecond
	var out boundedVMOutput
	cmd.Stdout, cmd.Stderr = &out, io.Discard
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type boundedVMOutput struct{ bytes.Buffer }

func (b *boundedVMOutput) Write(p []byte) (int, error) {
	if len(p) > libvirtMaxResult-b.Len() {
		return 0, errors.New("VM metadata exceeds size limit")
	}
	return b.Buffer.Write(p)
}

func (b *boundedVMOutput) ReadFrom(r io.Reader) (int64, error) {
	n, err := b.Buffer.ReadFrom(io.LimitReader(r, int64(libvirtMaxResult-b.Len()+1)))
	if err == nil && b.Len() > libvirtMaxResult {
		err = errors.New("VM metadata exceeds size limit")
	}
	return n, err
}

func collectLibvirt(ctx context.Context, run virshRunner) (model.Graph, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	g := model.Graph{SchemaVersion: "1.0", CollectedAt: now, Origin: "libvirt"}
	coverage := model.Coverage{Source: "libvirt", Status: "complete", Detail: "Local active and inactive VM definitions were enumerated."}
	raw, err := run(ctx, "list", "--all", "--uuid")
	if err != nil || len(raw) > libvirtMaxResult {
		coverage.Status, coverage.Detail = "unavailable", "The local read-only libvirt inventory could not be read."
		g.Coverage = []model.Coverage{coverage}
		g.Normalize()
		return g, g.Validate()
	}

	nodes := map[string]model.Node{}
	seen := map[string]bool{}
	missed, unresolved := false, false
	for i, id := range strings.Fields(string(raw)) {
		if i >= libvirtMaxVMs || ctx.Err() != nil {
			missed = true
			break
		}
		id = strings.ToLower(id)
		if !libvirtUUID.MatchString(id) || seen[id] {
			missed = true
			continue
		}
		seen[id] = true
		xmlData, err := run(ctx, "dumpxml", id)
		if err != nil {
			missed = true
			continue
		}
		domain, err := parseLibvirtXML(xmlData)
		if err != nil || strings.ToLower(strings.TrimSpace(domain.UUID)) != id || !validPathPart(domain.Name) {
			missed = true
			continue
		}
		vm := model.Node{ID: model.StableID("vm", id), Kind: "vm", Name: domain.Name, Attributes: map[string]string{}}
		state, err := run(ctx, "dominfo", id)
		if err == nil && len(state) <= libvirtMaxResult {
			readVMState(vm.Attributes, state)
		}
		if vm.Attributes["state"] == "" {
			missed = true
		}
		nodes[vm.ID] = vm
		scope := "saved"
		if domain.RuntimeID != "" {
			scope = "current"
		}
		when := time.Now().UTC().Format(time.RFC3339Nano)
		if addVMDependencies(&g, vm.ID, domain, scope, when, nodes) {
			unresolved = true
		}
	}
	if missed {
		coverage.Status, coverage.Detail = "partial", "Some VM definitions or status fields were unavailable or could not be validated."
	}
	g.Coverage = append(g.Coverage, coverage)
	if unresolved {
		g.Coverage = append(g.Coverage, model.Coverage{
			Source: "libvirt-dependencies", Status: "partial", Detail: "Some VM disk backing or network types cannot be resolved from the supported metadata.",
		})
	}
	for _, n := range nodes {
		g.Nodes = append(g.Nodes, n)
	}
	g.Normalize()
	return g, g.Validate()
}

type virshDomain struct {
	XMLName    xml.Name `xml:"domain"`
	RuntimeID  string   `xml:"id,attr"`
	Name       string   `xml:"name"`
	UUID       string   `xml:"uuid"`
	Disks      []vmDisk `xml:"devices>disk"`
	Interfaces []vmNIC  `xml:"devices>interface"`
}

type vmDisk struct {
	Type   string `xml:"type,attr"`
	Device string `xml:"device,attr"`
	Source *struct {
		File string `xml:"file,attr"`
		Dev  string `xml:"dev,attr"`
	} `xml:"source"`
	Target struct {
		Dev string `xml:"dev,attr"`
	} `xml:"target"`
	Backing *vmDisk `xml:"backingStore"`
}

type vmNIC struct {
	Type   string `xml:"type,attr"`
	Source struct {
		Bridge  string `xml:"bridge,attr"`
		Network string `xml:"network,attr"`
	} `xml:"source"`
	BackendDomain *struct{} `xml:"backenddomain"`
}

func parseLibvirtXML(raw []byte) (virshDomain, error) {
	var d virshDomain
	if len(raw) == 0 || len(raw) > libvirtMaxResult || bytes.Contains(raw, []byte("<!DOCTYPE")) {
		return d, errors.New("invalid VM metadata")
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&d); err != nil || d.XMLName.Space != "" {
		return virshDomain{}, errors.New("invalid VM definition")
	}
	for {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return d, nil
		}
		text, ok := token.(xml.CharData)
		if err != nil || !ok || len(bytes.TrimSpace(text)) != 0 {
			return virshDomain{}, errors.New("unexpected data after VM definition")
		}
	}
}

func readVMState(attrs map[string]string, raw []byte) {
	for _, line := range strings.Split(string(raw), "\n") {
		key, val, _ := strings.Cut(line, ":")
		val = strings.TrimSpace(val)
		switch key {
		case "State":
			switch val {
			case "running", "idle", "paused", "in shutdown", "shut off", "crashed", "pmsuspended", "blocked":
				attrs["state"] = val
			}
		case "Autostart":
			switch val {
			case "enable", "disable":
				attrs["autostart"] = val
			}
		}
	}
}

func addVMDependencies(g *model.Graph, vmID string, domain virshDomain, scope, when string, nodes map[string]model.Node) (unresolved bool) {
	add := func(target model.Node, relation, detail string) {
		nodes[target.ID] = target
		g.Edges = append(g.Edges, model.Edge{
			From: vmID, To: target.ID, Relation: relation, Confidence: "observed",
			Evidence: []model.Evidence{{Source: "libvirt domain XML", Detail: detail + " in the " + scope + " definition.", ObservedAt: when}},
		})
	}
	for i := range domain.Disks {
		disk := &domain.Disks[i]
		if disk.Device != "disk" && disk.Device != "cdrom" && disk.Device != "floppy" {
			unresolved = true
			continue
		}
		for level, layer := 0, disk; layer != nil; level, layer = level+1, layer.Backing {
			if level >= 64 {
				unresolved = true
				break
			}
			if layer.Source == nil {
				if level == 0 && disk.Device == "disk" {
					unresolved = true
				}
				continue
			}
			name, location := vmLocalDisk(layer)
			if location == "" {
				unresolved = true
				continue
			}
			layerDescription := "Local " + location + " disk source"
			if level > 0 {
				layerDescription = "Local " + location + " backing image"
			}
			if unraidStorageName.MatchString(disk.Target.Dev) {
				layerDescription += " for " + disk.Target.Dev
			}
			mountKind := "bind"
			if location == "block" {
				mountKind = "block"
			}
			add(model.Node{
				ID: model.StableID("mount", mountKind, name), Kind: "storage_path", Name: name,
				Attributes: map[string]string{"mount_type": mountKind},
			}, "disk_on", layerDescription)
		}
	}
	for _, nic := range domain.Interfaces {
		var name, detail string
		switch nic.Type {
		case "bridge":
			name, detail = nic.Source.Bridge, "Configured host bridge"
		case "network":
			name, detail = nic.Source.Network, "Configured libvirt virtual network"
		case "user", "null":
			continue
		}
		if !validPathPart(name) || nic.BackendDomain != nil {
			unresolved = true
			continue
		}
		add(model.Node{
			ID: model.StableID("network", "libvirt", nic.Type, name), Kind: "network", Name: name,
			Attributes: map[string]string{"network_type": nic.Type, "manager": "libvirt"},
		}, "attached_to", detail)
	}
	return unresolved
}

func vmLocalDisk(disk *vmDisk) (string, string) {
	if disk.Type == "file" && cleanHostPath(disk.Source.File) && disk.Source.File != "/" {
		return disk.Source.File, "file"
	}
	if disk.Type == "block" && cleanHostPath(disk.Source.Dev) && strings.HasPrefix(disk.Source.Dev, "/dev/") {
		return disk.Source.Dev, "block"
	}
	return "", ""
}
