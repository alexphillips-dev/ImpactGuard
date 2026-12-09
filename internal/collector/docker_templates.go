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
	missingNetworks := map[string]model.Node{}
	networkIndex := dockerTemplateNetworkIndex{ids: map[string]string{}, names: map[string]string{}}
	if dockerFresh {
		for _, node := range docker.Nodes {
			allInstalled[node.ID] = node
			if node.Kind == "container" {
				name := strings.ToLower(node.Name)
				installedByName[name] = append(installedByName[name], node)
			}
			if node.Kind == "network" && node.Attributes["namespace"] == "docker" &&
				node.Attributes[model.DockerNetworkInventoryAttribute] == "present" {
				if id, ok := strings.CutPrefix(node.ID, "docker-network:"); ok && dockerNetworkID.MatchString(id) {
					networkIndex.ids[id] = node.Name
					if _, duplicate := networkIndex.names[node.Name]; duplicate {
						networkIndex.names[node.Name] = ""
					} else {
						networkIndex.names[node.Name] = id
					}
				}
			}
			if node.Kind == "network" && node.Attributes["namespace"] == "docker" &&
				node.Attributes[model.DockerNetworkInventoryAttribute] == "missing" {
				missingNetworks[node.ID] = node
			}
		}
	}
	connections := map[string]map[string]model.Node{}
	namespaceNames := map[string]string{}
	inspectAttachments := map[string]bool{}
	for _, edge := range docker.Edges {
		target := allInstalled[edge.To]
		switch {
		case target.Kind == "network" && target.Name != "none" && (edge.Relation == "configured_for" || edge.Relation == "attached_to"):
			if connections[edge.From] == nil {
				connections[edge.From] = map[string]model.Node{}
			}
			connections[edge.From][target.ID] = target
			if dockerComplete && edge.Relation == "attached_to" && edge.Confidence == "observed" &&
				allInstalled[edge.From].Kind == "container" && target.Attributes["namespace"] == "docker" &&
				target.Attributes[model.DockerNetworkInventoryAttribute] != "missing" &&
				slices.ContainsFunc(edge.Evidence, func(e model.Evidence) bool { return e.Source == "docker inspect" }) {
				inspectAttachments[target.ID] = true
			}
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
			status, differences := compareDockerTemplate(t, installed, connections[installed.ID], namespaceNames[installed.ID], networkIndex)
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
			attrs := map[string]string{"namespace": "docker-template"}
			resolved, _ := networkIndex.listedReference(name, missingNetworks)
			if resolved == "" && len(networkIndex.ids) == 0 && dockerNetworkID.MatchString(name) && inspectAttachments["docker-network:"+name] {
				// A live attachment identifies that exact network object even
				// when listing failed. It cannot establish a unique prefix.
				resolved = name
			}
			if resolved != "" && strings.HasPrefix(resolved, name) {
				attrs[model.DockerTemplateNetworkTargetAttribute] = "docker-network:" + resolved
			}
			add(model.Node{
				ID: model.StableID("docker-template-network", name), Kind: "network", Name: name,
				Attributes: attrs,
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

type dockerTemplateNetworkIndex struct {
	ids   map[string]string
	names map[string]string
}

// Docker tries an exact ID, an exact name, then a unique ID prefix. Only
// a valid Engine-wide network listing can establish absence or uniqueness.
func (index dockerTemplateNetworkIndex) listedReference(ref string, recorded map[string]model.Node) (string, bool) {
	switch ref {
	case "bridge", "host", "none":
		return index.names[ref], true
	}
	if _, exact := index.ids[ref]; exact {
		return ref, true
	}
	if id, exists := index.names[ref]; exists {
		return id, id != ""
	}
	for id, node := range recorded {
		if node.Attributes[model.DockerNetworkInventoryAttribute] == "missing" && strings.HasPrefix(id, "docker-network:"+ref) {
			return "", false
		}
	}
	var match string
	for id := range index.ids {
		if strings.HasPrefix(id, ref) {
			if match != "" {
				return "", false
			}
			match = id
		}
	}
	return match, true
}

func (index dockerTemplateNetworkIndex) canonical(ref string, connections map[string]model.Node) (string, bool) {
	switch ref {
	case "bridge", "host", "none":
		return ref, true
	}
	if ref == "" || strings.HasPrefix(ref, "container:") {
		return ref, true
	}
	if id, known := index.listedReference(ref, connections); !known {
		return ref, false
	} else if id != "" {
		name := index.ids[id]
		return name, index.names[name] != ""
	}
	// Container inspection can identify an exact network ID but cannot
	// establish whether an ID prefix or an unobserved exact name wins.
	var exactName string
	linkedNameCount := 0
	linkedPrefix := false
	for _, node := range connections {
		if node.Name == ref {
			linkedNameCount++
		}
		if id, ok := strings.CutPrefix(node.ID, "docker-network:"); ok && dockerNetworkID.MatchString(id) {
			if id == ref && node.Attributes[model.DockerNetworkInventoryAttribute] != "missing" {
				exactName = node.Name
			}
			linkedPrefix = linkedPrefix || strings.HasPrefix(id, ref)
		}
	}
	if exactName != "" {
		return exactName, true
	}
	if linkedNameCount != 0 {
		return ref, linkedNameCount == 1
	}
	return ref, !linkedPrefix && (len(index.ids) > 0 || !dockerNetworkID.MatchString(ref))
}

func compareDockerTemplate(t dockerTemplate, installed model.Node, connections map[string]model.Node, namespaceName string,
	index dockerTemplateNetworkIndex,
) (string, []string) {
	var differences []string
	var binds []dockerBindConfig
	pathsKnown := !t.invalidPaths && json.Unmarshal([]byte(installed.Attributes["docker_bind_mounts"]), &binds) == nil
	if pathsKnown && !equalDockerBinds(t.binds, binds) {
		differences = append(differences, "paths")
	}
	installedRef := installed.Attributes["network_mode"]
	if installedRef == "default" {
		installedRef = "bridge"
	}
	installedMode, installedKnown := index.canonical(installedRef, connections)
	savedMode, savedKnown := index.canonical(t.network, connections)
	networkKnown := !t.invalidNetwork && installedMode != "" && installedKnown && savedKnown
	if ref, isNamespace := strings.CutPrefix(savedMode, "container:"); networkKnown && isNamespace && namespaceName == ref {
		installedMode = savedMode
	}
	if _, installedNamespace := strings.CutPrefix(installedMode, "container:"); installedNamespace && namespaceName == "" && installedMode != savedMode {
		networkKnown = false
	}
	networks := make([]string, 0, len(connections)+1)
	for _, node := range connections {
		networks = append(networks, node.Name)
	}
	if dockerConfigName.MatchString(installedMode) && installedMode != "none" {
		// The configured primary network remains known without an endpoint.
		networks = append(networks, installedMode)
	}
	savedNetworks := make([]string, 0, len(t.networks))
	for _, network := range t.networks {
		name, known := index.canonical(network, connections)
		networkKnown = networkKnown && known
		savedNetworks = append(savedNetworks, name)
	}
	slices.Sort(savedNetworks)
	if networkKnown && (installedMode != savedMode || !equalNetworkNames(slices.Compact(savedNetworks), networks)) {
		differences = append(differences, "network")
	}
	portsRaw := installed.Attributes["ports_configured"]
	baseNetwork := savedMode == "host" || savedMode == "none" || strings.HasPrefix(savedMode, "container:")
	portMappingKnown := networkKnown && installedMode == savedMode && !t.invalidPorts &&
		(savedMode == "bridge" || portsRaw != "" || len(t.ports) == 0)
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
