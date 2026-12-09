package collector

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	libvirtURI       = "qemu:///system"
	libvirtConfig    = "/boot/config/domain.cfg"
	libvirtMaxConfig = 64 << 10
	libvirtMaxStderr = 8 << 10
	libvirtMaxResult = 1 << 20
	libvirtMaxVMs    = 256
)

var (
	libvirtUUID        = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
	libvirtSetting     = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*"((?:[^"\\\r\n]|\\.)*)"$`)
	libvirtSocketError = regexp.MustCompile(`(?m)^error: Failed to connect socket to '/[^'\r\n]+': (No such file or directory|Connection refused|Permission denied|Operation not permitted)\r?$`)
)

type virshRunner func(context.Context, ...string) ([]byte, error)

type vmDiscoveryFailure string

const (
	vmManagerDisabled    vmDiscoveryFailure = "vm_manager_disabled"
	vmServiceUnreachable vmDiscoveryFailure = "vm_service_unreachable"
	vmDiscoveryTimeout   vmDiscoveryFailure = "vm_discovery_timeout"
	vmDiscoveryFailed    vmDiscoveryFailure = "vm_discovery_failed"
	vmInventoryTooLarge  vmDiscoveryFailure = "vm_inventory_too_large"
	vmClientUnavailable  vmDiscoveryFailure = "vm_client_unavailable"
	vmAccessDenied       vmDiscoveryFailure = "vm_access_denied"
	vmNoDomains                             = "vm_no_domains"
)

func (reason vmDiscoveryFailure) Error() string { return string(reason) }

// CollectLibvirt checks the VM Manager setting and reads local domain metadata
// over a read-only connection. It does not open VM disk paths, ask libvirt for
// security data, or retain XML.
func CollectLibvirt(ctx context.Context) (model.Graph, error) {
	return collectLibvirt(ctx, runVirsh, libvirtManagerDisabled(ctx, libvirtConfig))
}

// The Unraid 7.2.9, 7.3.6 and 7.4.1 VM Settings page writes SERVICE as
// "enable" or "disable" in domain.cfg. Missing or unrecognized settings
// leave the state unknown, so the collector still attempts discovery.
func libvirtManagerDisabled(ctx context.Context, name string) bool {
	if ctx.Err() != nil {
		return false
	}
	file, err := openPinnedRegularFile(name)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() > libvirtMaxConfig {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(file, libvirtMaxConfig+1))
	if err != nil || len(raw) > libvirtMaxConfig {
		return false
	}

	var service string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		parts := libvirtSetting.FindStringSubmatch(line)
		if parts == nil {
			return false
		}
		if parts[1] == "SERVICE" {
			if service != "" || (parts[2] != "enable" && parts[2] != "disable") {
				return false
			}
			service = parts[2]
		}
	}
	return service == "disable"
}

func runVirsh(ctx context.Context, args ...string) ([]byte, error) {
	perCommand, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(perCommand, "/usr/bin/virsh", append([]string{"--readonly", "--connect", libvirtURI}, args...)...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	cmd.WaitDelay = 200 * time.Millisecond
	var out boundedVMOutput
	var stderr virshStderr
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil || out.tooLarge {
		return nil, classifyVirshFailure(err, perCommand.Err(), out.tooLarge, stderr.sample)
	}
	return out.Bytes(), nil
}

// Retain a bounded sample for identifying a fixed socket error. Never include
// this buffer or the command error in a graph, log, or support export.
type virshStderr struct{ sample []byte }

func (w *virshStderr) Write(p []byte) (int, error) {
	w.sample = append(w.sample, p[:min(len(p), libvirtMaxStderr+1-len(w.sample))]...)
	return len(p), nil
}

func classifyVirshFailure(err, contextErr error, tooLarge bool, stderr []byte) vmDiscoveryFailure {
	switch {
	case tooLarge:
		return vmInventoryTooLarge
	case errors.Is(contextErr, context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.Is(err, exec.ErrWaitDelay):
		return vmDiscoveryTimeout
	case errors.Is(err, os.ErrNotExist):
		return vmClientUnavailable
	case errors.Is(err, os.ErrPermission):
		return vmAccessDenied
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) && len(stderr) <= libvirtMaxStderr {
		// libvirt reports the errno of a failed local socket connection in
		// src/rpc/virnetsocket.c. The generic hypervisor error is ambiguous.
		if match := libvirtSocketError.FindSubmatch(stderr); match != nil {
			if string(match[1]) == "Permission denied" || string(match[1]) == "Operation not permitted" {
				return vmAccessDenied
			}
			return vmServiceUnreachable
		}
	}
	return vmDiscoveryFailed
}

type boundedVMOutput struct {
	bytes.Buffer
	tooLarge bool
}

func (b *boundedVMOutput) Write(p []byte) (int, error) {
	if len(p) > libvirtMaxResult-b.Len() {
		b.tooLarge = true
		return 0, vmInventoryTooLarge
	}
	return b.Buffer.Write(p)
}

func (b *boundedVMOutput) ReadFrom(r io.Reader) (int64, error) {
	n, err := b.Buffer.ReadFrom(io.LimitReader(r, int64(libvirtMaxResult-b.Len()+1)))
	if b.Len() > libvirtMaxResult {
		b.tooLarge = true
		err = vmInventoryTooLarge
	}
	return n, err
}

func collectLibvirt(ctx context.Context, run virshRunner, managerDisabled bool) (model.Graph, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	g := model.Graph{SchemaVersion: "1.0", CollectedAt: now, Origin: "libvirt"}
	coverage := model.Coverage{Source: "libvirt", Status: "complete", Detail: "Local active and inactive VM definitions were enumerated."}
	var raw []byte
	var err error
	if managerDisabled {
		err = vmManagerDisabled
	} else {
		raw, err = run(ctx, "list", "--all", "--uuid")
		if len(raw) > libvirtMaxResult {
			err = vmInventoryTooLarge
		}
	}
	if err != nil {
		coverage.Status = "unavailable"
		reason := vmFailureReason(err, ctx.Err())
		coverage.Reason = string(reason)
		coverage.Detail = vmDiscoveryDetail(reason)
		g.Coverage = []model.Coverage{coverage}
		g.Normalize()
		return g, g.Validate()
	}

	nodes := map[string]model.Node{}
	seen := map[string]bool{}
	missed, unresolved, definitionsIncomplete := false, false, false
	markMissed := func(err error) {
		missed = true
		if err != nil && (coverage.Reason == "" || coverage.Reason == string(vmDiscoveryFailed)) {
			coverage.Reason = string(vmFailureReason(err, ctx.Err()))
		}
	}
	ids := strings.Fields(string(raw))
	if len(ids) == 0 {
		coverage.Reason, coverage.Detail = vmNoDomains, "Libvirt reported no active or inactive VM definitions."
	}
	for i, id := range ids {
		if i >= libvirtMaxVMs {
			markMissed(vmInventoryTooLarge)
			break
		}
		if err := ctx.Err(); err != nil {
			markMissed(err)
			break
		}
		id = strings.ToLower(id)
		if !libvirtUUID.MatchString(id) || seen[id] {
			markMissed(nil)
			continue
		}
		seen[id] = true
		domain, err := readVMDefinition(ctx, run, id, false)
		if err != nil {
			markMissed(err)
			continue
		}
		status, err := readVMDomainStatus(ctx, run, id)
		if status.attributes["state"] != "" && !vmDefinitionMatchesState(domain, status) && ctx.Err() == nil {
			// A guest can start or stop between dumpxml and dominfo. Retry
			// the pair once within the original bounded collection budget.
			if retryDomain, retryErr := readVMDefinition(ctx, run, id, false); retryErr == nil {
				if retryStatus, statusErr := readVMDomainStatus(ctx, run, id); statusErr == nil && retryStatus.attributes["state"] != "" {
					domain, status = retryDomain, retryStatus
				}
			}
		}
		vm := model.Node{ID: model.StableID("vm", id), Kind: "vm", Name: domain.Name, Attributes: status.attributes}
		if status.attributes["state"] == "" {
			markMissed(err)
		}
		nodes[vm.ID] = vm
		if !vmDefinitionMatchesState(domain, status) {
			definitionsIncomplete = true
			// A saved definition can remain valid across a transition.
			// Without a coherent live view, retain only its configured facts.
			if status.persistence == "yes" {
				saved := domain
				if domain.RuntimeID != "" {
					saved, err = readVMDefinition(ctx, run, id, true)
				}
				if err == nil && saved.Name == domain.Name {
					observedAt := time.Now().UTC().Format(time.RFC3339Nano)
					addVMDependencies(&g, vm.ID, saved, "saved", observedAt, false, true, nodes)
				}
			}
			continue
		}
		scope := "saved"
		current := domain.RuntimeID != ""
		if current {
			scope = "current"
		}
		when := time.Now().UTC().Format(time.RFC3339Nano)
		if addVMDependencies(&g, vm.ID, domain, scope, when, current, false, nodes) {
			unresolved = true
		}
		if current && status.persistence == "no" {
			vm.Attributes[model.VMSavedDefinitionAttribute] = "transient"
		}
		if current && status.persistence != "no" {
			// Running persistent guests can differ from their next-start
			// definition. The additional read uses the same bounded, local
			// read-only connection, without requesting security data.
			vm.Attributes[model.VMSavedDefinitionAttribute] = "partial"
			saved, savedErr := readVMDefinition(ctx, run, id, true)
			if savedErr != nil || saved.Name != domain.Name {
				definitionsIncomplete = true
				continue
			}
			observedAt := time.Now().UTC().Format(time.RFC3339Nano)
			if addVMDependencies(&g, vm.ID, saved, "saved", observedAt, false, true, nodes) {
				unresolved = true
			} else {
				vm.Attributes[model.VMSavedDefinitionAttribute] = "complete"
			}
		}
	}
	if missed {
		coverage.Status, coverage.Detail = "partial", "Some VM definitions or status fields were unavailable or could not be validated."
	}
	g.Coverage = append(g.Coverage, coverage)
	if unresolved || definitionsIncomplete {
		detail := "Some VM disk backing or network types cannot be resolved from the supported metadata."
		if definitionsIncomplete {
			detail = "Some VM definitions or status fields were unavailable or could not be validated."
		}
		g.Coverage = append(g.Coverage, model.Coverage{
			Source: "libvirt-dependencies", Status: "partial", Detail: detail,
		})
	}
	for _, n := range nodes {
		g.Nodes = append(g.Nodes, n)
	}
	g.Normalize()
	return g, g.Validate()
}

func readVMDefinition(ctx context.Context, run virshRunner, id string, inactive bool) (virshDomain, error) {
	args := []string{"dumpxml", id}
	if inactive {
		args = append(args, "--inactive")
	}
	raw, err := run(ctx, args...)
	if err != nil {
		return virshDomain{}, err
	}
	domain, err := parseLibvirtXML(raw)
	if err != nil || strings.ToLower(strings.TrimSpace(domain.UUID)) != id || !validPathPart(domain.Name) ||
		inactive && domain.RuntimeID != "" {
		return virshDomain{}, vmDiscoveryFailed
	}
	return domain, nil
}

type vmDomainStatus struct {
	attributes   map[string]string
	persistence  string
	runtimeID    string
	hasRuntimeID bool
}

func readVMDomainStatus(ctx context.Context, run virshRunner, id string) (vmDomainStatus, error) {
	state, err := run(ctx, "dominfo", id)
	if len(state) > libvirtMaxResult {
		err = vmInventoryTooLarge
	}
	if err != nil {
		return vmDomainStatus{attributes: make(map[string]string)}, err
	}
	return readVMState(state), nil
}

func vmDefinitionMatchesState(domain virshDomain, status vmDomainStatus) bool {
	state := status.attributes["state"]
	if state == "" {
		return false
	}
	inactive := state == "shut off" || state == "crashed"
	if domain.RuntimeID == "" {
		return inactive && (!status.hasRuntimeID || status.runtimeID == "-")
	}
	_, err := strconv.ParseUint(domain.RuntimeID, 10, 31)
	return err == nil && !inactive && (!status.hasRuntimeID || status.runtimeID == domain.RuntimeID)
}

func vmFailureReason(err, contextErr error) vmDiscoveryFailure {
	var reason vmDiscoveryFailure
	if errors.As(err, &reason) {
		return reason
	}
	return classifyVirshFailure(err, contextErr, false, nil)
}

func vmDiscoveryDetail(reason vmDiscoveryFailure) string {
	switch reason {
	case vmManagerDisabled:
		return "VM Manager is disabled in Unraid settings."
	case vmServiceUnreachable:
		return "The local libvirt service could not be reached."
	case vmDiscoveryTimeout:
		return "The local libvirt inventory timed out."
	case vmInventoryTooLarge:
		return "The local libvirt inventory exceeded the collection limit."
	case vmClientUnavailable:
		return "The local libvirt client is unavailable."
	case vmAccessDenied:
		return "Access to the local libvirt inventory was denied."
	default:
		return "The local read-only libvirt inventory could not be read."
	}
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

func readVMState(raw []byte) vmDomainStatus {
	status := vmDomainStatus{attributes: make(map[string]string)}
	seenPersistence, conflictingPersistence := false, false
	for _, line := range strings.Split(string(raw), "\n") {
		key, val, _ := strings.Cut(line, ":")
		val = strings.TrimSpace(val)
		switch key {
		case "Id":
			if status.hasRuntimeID {
				status.runtimeID = ""
			} else {
				status.runtimeID = val
				status.hasRuntimeID = true
			}
		case "State":
			switch val {
			case "running", "idle", "paused", "in shutdown", "shut off", "crashed", "pmsuspended", "blocked":
				status.attributes["state"] = val
			}
		case "Autostart":
			switch val {
			case "enable", "disable":
				status.attributes["autostart"] = val
			}
		case "Persistent":
			if seenPersistence || (val != "yes" && val != "no") {
				conflictingPersistence = true
			}
			seenPersistence = true
			status.persistence = val
		}
	}
	if conflictingPersistence {
		status.persistence = ""
	}
	return status
}

func addVMDependencies(g *model.Graph, vmID string, domain virshDomain, scope, when string, live, nextStart bool, nodes map[string]model.Node) (unresolved bool) {
	add := func(target model.Node, relation, detail string) {
		nodes[target.ID] = target
		g.Edges = append(g.Edges, model.Edge{
			From: vmID, To: target.ID, Relation: relation, Confidence: "observed",
			Evidence: []model.Evidence{{Source: model.LibvirtDefinitionSource, Detail: detail + " in the " + scope + " definition.", ObservedAt: when}},
		})
	}
	diskRelation := "disk_on"
	if nextStart {
		diskRelation = "configured_for"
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
			}, diskRelation, layerDescription)
		}
	}
	networkRelation := "configured_for"
	if live {
		networkRelation = "attached_to"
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
		}, networkRelation, detail)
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
