package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const (
	dockerTemplateSource     = "docker-templates"
	maxDockerTemplateSize    = 256 << 10
	maxDockerTemplateEntries = 256
)

var dockerConfigName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

type dockerBindConfig struct {
	Source, Destination string
	ReadOnly            bool
}

type dockerTemplate struct {
	name, network, file                        string
	networks                                   []string
	binds                                      []dockerBindConfig
	ports                                      map[string][]dockerBinding
	invalidPaths, invalidPorts, invalidNetwork bool
}

type dockerTemplateXML struct {
	XMLName        xml.Name              `xml:"Container"`
	Version        string                `xml:"version,attr"`
	Names          []string              `xml:"Name"`
	Networks       []string              `xml:"Network"`
	ExtraNetworks  []string              `xml:"ExtraNetworks"`
	LegacyNetworks []string              `xml:"Networking>Mode"`
	Config         []dockerTemplateField `xml:"Config"`
	LegacyVolumes  []struct {
		Host      string `xml:"HostDir"`
		Container string `xml:"ContainerDir"`
		Mode      string `xml:"Mode"`
	} `xml:"Data>Volume"`
	LegacyPorts []struct {
		Host      string `xml:"HostPort"`
		Container string `xml:"ContainerPort"`
		Protocol  string `xml:"Protocol"`
	} `xml:"Networking>Publish>Port"`
}

type dockerTemplateField struct {
	Type    string `xml:"Type,attr"`
	Target  string `xml:"Target,attr"`
	Default string `xml:"Default,attr"`
	Mode    string `xml:"Mode,attr"`
	Mask    string `xml:"Mask,attr"`
	Value   string `xml:",chardata"`
}

// WebGUI's xml_encode adds XML entities before writing the data through
// SimpleXML. Decode the additional entities after encoding/xml reads them.
var unraidTemplateEntities = strings.NewReplacer(
	"&lt;", "<", "&gt;", ">", "&apos;", "'", "&quot;", "\"", "&amp;", "&",
)

func parseDockerTemplate(raw []byte) (dockerTemplate, error) {
	invalid := errors.New("invalid saved Docker template")
	if len(raw) == 0 || len(raw) > maxDockerTemplateSize || bytes.Contains(raw, []byte("<!DOCTYPE")) {
		return dockerTemplate{}, invalid
	}
	var doc dockerTemplateXML
	dec := xml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&doc); err != nil || doc.XMLName.Space != "" || len(doc.Names) != 1 ||
		len(doc.Networks) > 1 || len(doc.ExtraNetworks) > 1 || len(doc.LegacyNetworks) > 1 ||
		(doc.Version != "" && doc.Version != "1" && doc.Version != "2") {
		return dockerTemplate{}, invalid
	}
	for {
		token, err := dec.Token()
		if err == io.EOF {
			break
		}
		if _, ok := token.(xml.Comment); ok && err == nil {
			continue
		}
		if whitespace, ok := token.(xml.CharData); err != nil || !ok || strings.TrimSpace(string(whitespace)) != "" {
			return dockerTemplate{}, invalid
		}
	}
	t := dockerTemplate{name: strings.TrimSpace(unraidTemplateEntities.Replace(doc.Names[0]))}
	if !dockerConfigName.MatchString(t.name) {
		return dockerTemplate{}, invalid
	}
	if len(doc.Networks) == 1 {
		t.network = strings.TrimSpace(unraidTemplateEntities.Replace(doc.Networks[0]))
	}
	if t.network == "" && len(doc.LegacyNetworks) == 1 {
		t.network = strings.TrimSpace(unraidTemplateEntities.Replace(doc.LegacyNetworks[0]))
	}
	if ref, container := strings.CutPrefix(t.network, "container:"); container {
		t.invalidNetwork = !dockerConfigName.MatchString(ref)
	} else {
		// Unraid passes custom names through to Docker verbatim.
		t.invalidNetwork = !dockerConfigName.MatchString(t.network)
		if !t.invalidNetwork && t.network != "none" {
			t.networks = append(t.networks, t.network)
		}
	}
	if len(doc.ExtraNetworks) == 1 {
		input := unraidTemplateEntities.Replace(doc.ExtraNetworks[0])
		for _, name := range strings.Fields(strings.ReplaceAll(input, ",", " ")) {
			if !dockerConfigName.MatchString(name) || len(t.networks) >= maxDockerTemplateEntries {
				t.invalidNetwork = true
				continue
			}
			if name != "none" && name != "host" && name != "bridge" {
				t.networks = append(t.networks, name)
			}
		}
	}
	if t.invalidNetwork && t.network != "" && !dockerConfigName.MatchString(t.network) {
		t.network = ""
	}
	slices.Sort(t.networks)
	t.networks = slices.Compact(t.networks)

	if doc.Version != "2" {
		for _, v := range doc.LegacyVolumes {
			doc.Config = append(doc.Config, dockerTemplateField{Type: "Path", Value: v.Host, Target: v.Container, Mode: v.Mode})
		}
		for _, p := range doc.LegacyPorts {
			doc.Config = append(doc.Config, dockerTemplateField{Type: "Port", Value: p.Host, Target: p.Container, Mode: p.Protocol})
		}
	}
	if len(doc.Config) > maxDockerTemplateEntries {
		return dockerTemplate{}, invalid
	}
	mountDestinations := map[string]bool{}
	for _, f := range doc.Config {
		kind := strings.ToLower(unraidTemplateEntities.Replace(f.Type))
		if kind != "path" && kind != "port" {
			continue
		}
		if strings.EqualFold(f.Mask, "true") {
			if kind == "path" {
				t.invalidPaths = true
			} else {
				t.invalidPorts = true
			}
			continue
		}
		value := unraidTemplateEntities.Replace(f.Value)
		if value == "" {
			value = unraidTemplateEntities.Replace(f.Default)
		}
		target := unraidTemplateEntities.Replace(f.Target)
		mode := strings.ToLower(unraidTemplateEntities.Replace(f.Mode))
		if target == "" || strings.TrimSpace(value) == "" {
			continue
		}
		if kind == "path" {
			value, target = normalizeDockerBindPath(value), normalizeDockerBindPath(target)
			if !cleanHostPath(value) || !cleanHostPath(target) || mountDestinations[target] {
				t.invalidPaths = true
				continue
			}
			mountDestinations[target] = true
			readOnly := mode == "ro" || mode == "ro,slave" || mode == "ro,shared"
			t.binds = append(t.binds, dockerBindConfig{Source: value, Destination: target, ReadOnly: readOnly})
		} else {
			if mode != "udp" {
				mode = "tcp" // Docker Manager defaults unsupported v2 port modes to TCP.
			}
			containerPort, targetOK := normalizeDockerPort(target)
			hostIP, hostPort := "", value
			if ip, port, err := net.SplitHostPort(value); err == nil && net.ParseIP(ip) != nil {
				hostIP, hostPort = net.ParseIP(ip).String(), port
			}
			hostPort, hostOK := normalizeDockerPort(hostPort)
			if !hostOK || !targetOK {
				t.invalidPorts = true
				continue
			}
			if t.ports == nil {
				t.ports = map[string][]dockerBinding{}
			}
			key := containerPort + "/" + mode
			t.ports[key] = append(t.ports[key], dockerBinding{HostIP: hostIP, HostPort: hostPort})
		}
	}
	return t, nil
}

func normalizeDockerBindPath(value string) string {
	// Docker drops a trailing separator when it records mount paths.
	if strings.HasPrefix(value, "/") && value != "/" {
		return strings.TrimRight(value, "/")
	}
	return value
}

func normalizeDockerPort(port string) (string, bool) {
	n, err := strconv.ParseUint(port, 10, 16)
	return strconv.FormatUint(n, 10), err == nil && n != 0
}

func dockerTemplateIssue(file string, reasons ...string) model.DockerTemplateIssue {
	if !model.ValidDockerTemplateIssueFile(file) {
		file = ""
	}
	return model.DockerTemplateIssue{File: file, Reasons: reasons}
}

func collectDockerTemplates(ctx context.Context, docker model.Graph, templates []dockerTemplate,
	issues model.DockerTemplateIssues, unavailable bool,
) (model.Graph, error) {
	when := time.Now().UTC().Format(time.RFC3339Nano)
	coverage := model.Coverage{Source: dockerTemplateSource, Status: "complete", Detail: "Saved Unraid Docker paths, published port settings, and network assignments."}
	g := model.Graph{SchemaVersion: "1.0", CollectedAt: when, Origin: dockerTemplateSource}
	nodes := map[string]model.Node{}
	installedByName := map[string][]model.Node{}
	dockerComplete, dockerFresh := false, false
	for _, source := range docker.Coverage {
		if source.Source == "docker" && !source.Stale {
			dockerComplete = source.Status == "complete"
			dockerFresh = dockerComplete || source.Status == "partial"
		}
	}
	allInstalled := map[string]model.Node{}
	if dockerFresh {
		for _, node := range docker.Nodes {
			allInstalled[node.ID] = node
			if node.Kind == "container" {
				name := strings.ToLower(node.Name)
				installedByName[name] = append(installedByName[name], node)
			}
		}
	}
	connections := map[string][]string{}
	namespaceNames := map[string]string{}
	for _, edge := range docker.Edges {
		target := allInstalled[edge.To]
		switch {
		case target.Kind == "network" && target.Name != "none" && (edge.Relation == "configured_for" || edge.Relation == "attached_to"):
			connections[edge.From] = append(connections[edge.From], target.Name)
		case target.Kind == "container" && edge.Relation == "shares_network_namespace":
			namespaceNames[edge.From] = target.Name
		}
	}
	templatesByName := map[string]int{}
	for _, t := range templates {
		templatesByName[strings.ToLower(t.name)]++
	}
	for _, t := range templates {
		if err := ctx.Err(); err != nil {
			return model.Graph{}, err
		}
		id := model.StableID("docker-template", t.name)
		attrs := map[string]string{}
		nodes[id] = model.Node{ID: id, Kind: "docker_template", Name: t.name, Attributes: attrs}
		var reasons []string
		if t.invalidPaths {
			reasons = append(reasons, model.DockerTemplatePathsInvalid)
		}
		if t.invalidPorts {
			reasons = append(reasons, model.DockerTemplatePortsInvalid)
		}
		if t.invalidNetwork {
			reasons = append(reasons, model.DockerTemplateNetworkInvalid)
		}
		duplicate := templatesByName[strings.ToLower(t.name)] > 1
		if duplicate {
			reasons = append(reasons, model.DockerTemplateDuplicateName)
		}
		if len(reasons) > 0 {
			issues = append(issues, dockerTemplateIssue(t.file, reasons...))
		}
		candidates := installedByName[strings.ToLower(t.name)]
		switch {
		case duplicate:
			attrs["template_status"] = "ambiguous"
			continue
		case len(candidates) > 1 || len(candidates) == 1 && candidates[0].Name != t.name:
			attrs["template_status"] = "ambiguous"
		case len(candidates) == 1:
			installed := candidates[0]
			status, differences := compareDockerTemplate(t, installed, connections[installed.ID], namespaceNames[installed.ID])
			attrs["template_status"] = status
			if len(differences) != 0 {
				attrs["template_differences"] = strings.Join(differences, ",")
			}
		case dockerComplete:
			attrs["template_status"] = "saved_only"
		default:
			attrs["template_status"] = "unverified"
		}
		if t.network != "" {
			attrs["network_mode"] = t.network
		}
		if len(t.ports) > 0 {
			raw, _ := json.Marshal(t.ports)
			attrs["ports_configured"] = string(raw)
		}
		add := func(target model.Node, detail string) {
			nodes[target.ID] = target
			g.Edges = append(g.Edges, model.Edge{
				From: id, To: target.ID, Relation: "configured_for", Confidence: "observed",
				Evidence: []model.Evidence{{Source: "Unraid Docker template", Detail: detail, ObservedAt: when}},
			})
		}
		for _, bind := range t.binds {
			add(model.Node{
				ID: model.StableID("mount", "bind", bind.Source), Kind: "storage_path", Name: bind.Source,
				Attributes: map[string]string{"mount_type": "bind"},
			}, fmt.Sprintf("Saved bind mount %s (read only: %t)", bind.Destination, bind.ReadOnly))
		}
		for _, name := range t.networks {
			add(model.Node{
				ID: model.StableID("docker-template-network", name), Kind: "network", Name: name,
				Attributes: map[string]string{"namespace": "docker-template"},
			}, "Saved Docker network assignment.")
		}
	}
	for _, n := range nodes {
		g.Nodes = append(g.Nodes, n)
	}
	switch {
	case unavailable:
		coverage.Status, coverage.Detail = "unavailable", "Saved Docker templates could not be read."
	case len(issues) > 0:
		coverage.Status, coverage.Detail = "partial", "Some saved Docker templates or settings could not be verified."
		coverage.TemplateIssues = &issues
	}
	g.Coverage = []model.Coverage{coverage}
	g.Normalize()
	return g, g.Validate()
}

func compareDockerTemplate(t dockerTemplate, installed model.Node, networks []string, namespaceName string) (string, []string) {
	var differences []string
	var binds []dockerBindConfig
	pathsKnown := !t.invalidPaths && json.Unmarshal([]byte(installed.Attributes["docker_bind_mounts"]), &binds) == nil
	if pathsKnown && !equalDockerBinds(t.binds, binds) {
		differences = append(differences, "paths")
	}
	installedMode := installed.Attributes["network_mode"]
	if installedMode == "default" {
		installedMode = "bridge"
	}
	networkKnown := !t.invalidNetwork && installedMode != ""
	if ref, isNamespace := strings.CutPrefix(t.network, "container:"); networkKnown && isNamespace && namespaceName == ref {
		installedMode = t.network
	}
	if _, installedNamespace := strings.CutPrefix(installedMode, "container:"); installedNamespace && namespaceName == "" && installedMode != t.network {
		networkKnown = false
	}
	if dockerConfigName.MatchString(installedMode) && installedMode != "none" {
		// The configured primary network remains known without an endpoint.
		networks = append(slices.Clone(networks), installedMode)
	}
	if networkKnown && (installedMode != t.network || !equalNetworkNames(t.networks, networks)) {
		differences = append(differences, "network")
	}
	portsRaw := installed.Attributes["ports_configured"]
	baseNetwork := t.network == "host" || t.network == "none" || strings.HasPrefix(t.network, "container:")
	portMappingKnown := networkKnown && installedMode == t.network && !t.invalidPorts &&
		(t.network == "bridge" || portsRaw != "" || len(t.ports) == 0)
	portsKnown := baseNetwork || portMappingKnown
	if portMappingKnown && !baseNetwork {
		var actual map[string][]dockerBinding
		if portsRaw != "" && json.Unmarshal([]byte(portsRaw), &actual) != nil {
			portsKnown = false
		} else if !equalDockerPorts(t.ports, actual) {
			differences = append(differences, "ports")
		}
	}
	if len(differences) != 0 {
		return "different", differences
	}
	if pathsKnown && networkKnown && portsKnown {
		return "matches", nil
	}
	return "installed", nil
}

func equalDockerBinds(a, b []dockerBindConfig) bool {
	if len(a) != len(b) {
		return false
	}
	bindings := map[dockerBindConfig]int{}
	for _, bind := range a {
		bindings[bind]++
	}
	for _, bind := range b {
		if bindings[bind] == 0 {
			return false
		}
		bindings[bind]--
	}
	return true
}

func equalNetworkNames(a, b []string) bool {
	other := slices.Clone(b)
	slices.Sort(other)
	return slices.Equal(a, slices.Compact(other))
}

func equalDockerPorts(a, b map[string][]dockerBinding) bool {
	if len(a) != len(b) {
		return false
	}
	for target, expected := range a {
		actual := b[target]
		if len(expected) != len(actual) {
			return false
		}
		bindings := map[dockerBinding]int{}
		for _, bind := range expected {
			bindings[bind]++
		}
		for _, bind := range actual {
			if bindings[bind] == 0 {
				return false
			}
			bindings[bind]--
		}
	}
	return true
}
