package collector

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const savedDockerExample = `<?xml version="1.0"?>
<Container version="2">
  <Name>example</Name>
  <Network>bridge</Network>
  <ExtraNetworks> lan, lab lan </ExtraNetworks>
  <Config Type="Path" Target="/config/" Mode="ro,slave" Default="/mnt/user/unused">/mnt/user/App &amp;amp; data/</Config>
  <Config Type="Path" Target="/downloads" Mode="rw" Default="/mnt/user/downloads"/>
  <Config Type="Port" Target="8000" Mode="udp">18000</Config>
  <Config Type="Port" Target="8001" Mode="tcp">127.0.0.1:18001</Config>
  <Config Type="Variable" Target="PASSWORD">private-template-password</Config>
  <Repository>private-template-repository</Repository>
  <ExtraParams>private-template-extra-params</ExtraParams>
</Container>`

func TestSavedDockerTemplateReconciliation(t *testing.T) {
	saved, err := parseDockerTemplate([]byte(savedDockerExample))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved.networks, []string{"bridge", "lab", "lan"}) ||
		!slices.Equal(saved.binds, []dockerBindConfig{
			{Source: "/mnt/user/App & data", Destination: "/config", ReadOnly: true},
			{Source: "/mnt/user/downloads", Destination: "/downloads"},
		}) {
		t.Fatalf("incorrect structured configuration: %+v", saved)
	}
	runtime := exampleDockerTemplateRuntime(t, saved)
	g, err := collectDockerTemplates(context.Background(), runtime, []dockerTemplate{saved}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	templateID := model.StableID("docker-template", "example")
	attrs := templateAttributes(g, templateID)
	if attrs["template_status"] != "matches" || attrs["template_differences"] != "" || attrs["ports_configured"] == "" ||
		len(g.Edges) != 5 || g.Coverage[0].Status != "complete" {
		t.Fatalf("incorrect saved graph: %+v", g)
	}
	for _, edge := range g.Edges {
		if edge.From != templateID || edge.Relation != "configured_for" || edge.Confidence != "observed" ||
			edge.Evidence[0].Source != "Unraid Docker template" || edge.Evidence[0].ObservedAt == "" {
			t.Fatalf("saved evidence must retain its scope: %+v", edge)
		}
	}
	raw, err := json.Marshal(g)
	if err != nil || strings.Contains(string(raw), "private-template-") || strings.Contains(string(raw), "/mnt/user/unused") {
		t.Fatalf("irrelevant XML was retained: %v, %s", err, raw)
	}

	saved.binds[0].ReadOnly = false
	saved.networks = []string{"bridge", "lab", "missing-network"}
	saved.ports["8000/udp"] = []dockerBinding{{HostPort: "19000"}}
	g, err = collectDockerTemplates(context.Background(), runtime, []dockerTemplate{saved}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	attrs = templateAttributes(g, templateID)
	if attrs["template_status"] != "different" || attrs["template_differences"] != "paths,network,ports" {
		t.Fatalf("incorrect discrepancy: %+v", attrs)
	}
}

func TestSavedDockerTemplateComparesDockerInspectionFacts(t *testing.T) {
	const savedXML = `<Container version="2"><Name>example</Name><Network>bridge</Network>
	<Config Type="Path" Target="/config" Mode="ro">/mnt/user/appdata/example</Config></Container>`
	saved, err := parseDockerTemplate([]byte(savedXML))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	runtime, err := collectDocker(context.Background(), func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch args[1] {
		case "ls":
			return []byte(id), nil
		case "inspect":
			return []byte(`{"Id":"` + id + `","Name":"/example","NetworkMode":"default","State":"exited","Mounts":[{"Type":"bind","Source":"/mnt/user/appdata/example","Destination":"/config","RW":false},{"Type":"volume","Source":"/var/lib/docker/example","Destination":"/data","RW":true}]}`), nil
		default:
			return nil, errors.New("unexpected Docker read")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	g, err := collectDockerTemplates(context.Background(), runtime, []dockerTemplate{saved}, nil, false)
	id = model.StableID("docker-template", "example")
	if attrs := templateAttributes(g, id); err != nil || attrs["template_status"] != "matches" {
		t.Fatalf("installed bind configuration was not reconciled: %+v, %v", attrs, err)
	}
}

func TestSavedDockerTemplateResolvesVerifiedEngineNetworkIDs(t *testing.T) {
	const name = "MediaLAN"
	containerID := strings.Repeat("a", 64)
	networkID := strings.Repeat("b", 64)
	otherID := networkID[:12] + strings.Repeat("c", 52)
	endpointID := strings.Repeat("d", 64)
	for _, tc := range []struct {
		name, saved, installed, secondNetwork, status, difference string
		listingUnavailable, connectedNetworkMissing               bool
	}{
		{"exact name", name, name, "", "matches", "", false, false},
		{"exact ID", name, networkID, "OtherLAN", "matches", "", false, false},
		{"unique ID prefix", name, networkID[:12], "", "matches", "", false, false},
		{"saved ID prefix", networkID[:12], name, "", "matches", "", false, false},
		{"ambiguous ID prefix", name, networkID[:12], "OtherLAN", "installed", "", false, false},
		{"duplicate network name", name, networkID, name, "installed", "", false, false},
		{"different network", "OtherLAN", networkID, "OtherLAN", "different", "network", false, false},
		{"case-sensitive name", "medialan", networkID, "", "different", "network", false, false},
		{"exact ID without listing", name, networkID, "", "matches", "", true, false},
		{"exact name without listing", name, name, "", "matches", "", true, false},
		{"case-sensitive name without listing", "medialan", name, "", "different", "network", true, false},
		{"ID prefix without listing", name, networkID[:12], "", "installed", "", true, false},
		{"one-character ID prefix without listing", name, networkID[:1], "", "installed", "", true, false},
		{"saved ID prefix without listing", networkID[:12], name, "", "installed", "", true, false},
		{"connected ID missing from listing", name, networkID[:12], "OtherLAN", "installed", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			template, err := parseDockerTemplate([]byte(`<Container version="2"><Name>example</Name><Network>` + tc.saved + `</Network></Container>`))
			if err != nil {
				t.Fatal(err)
			}
			docker, err := collectDockerWithNetworks(context.Background(), func(_ context.Context, _ string, args ...string) ([]byte, error) {
				switch args[0] + " " + args[1] {
				case "network ls":
					if tc.listingUnavailable {
						return nil, errors.New("network census unavailable")
					}
					if tc.connectedNetworkMissing {
						return []byte(`{"ID":"` + otherID + `","Name":"` + tc.secondNetwork + `"}`), nil
					}
					rows := `{"ID":"` + networkID + `","Name":"` + name + `"}`
					if tc.secondNetwork != "" {
						rows += "\n" + `{"ID":"` + otherID + `","Name":"` + tc.secondNetwork + `"}`
					}
					return []byte(rows), nil
				case "container ls":
					return []byte(containerID), nil
				case "container inspect":
					return []byte(`{"Id":"` + containerID + `","Name":"/example","NetworkMode":"` + tc.installed +
						`","Running":true,"Networks":{"` + name + `":{"NetworkID":"` + networkID + `","EndpointID":"` + endpointID + `"}}}`), nil
				default:
					return nil, errors.New("unexpected Docker read")
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(docker.Edges, func(edge model.Edge) bool {
				return edge.To == "docker-network:"+networkID && edge.Relation == "attached_to"
			}) {
				t.Fatalf("fixture did not produce the active Engine attachment: %+v", docker)
			}
			graph, err := collectDockerTemplates(context.Background(), docker, []dockerTemplate{template}, nil, false)
			attrs := templateAttributes(graph, model.StableID("docker-template", "example"))
			if err != nil || attrs["template_status"] != tc.status || attrs["template_differences"] != tc.difference {
				t.Fatalf("reconciliation reported %+v, %v", attrs, err)
			}
		})
	}
}

func TestSavedDockerTemplatePreservesCustomNetworkIdentity(t *testing.T) {
	for _, tc := range []struct{ saved, status, difference string }{
		{"MediaLAN", "matches", ""},
		{"medialan", "different", "network"},
		{"Bridge", "different", "network"},
	} {
		t.Run(tc.saved, func(t *testing.T) {
			template, err := parseDockerTemplate([]byte(`<Container version="2"><Name>demo</Name><Network>` + tc.saved + `</Network></Container>`))
			if err != nil {
				t.Fatal(err)
			}
			installed := model.Node{ID: "container:demo", Kind: "container", Name: "demo",
				Attributes: map[string]string{"network_mode": "MediaLAN", "docker_bind_mounts": "[]"}}
			docker := model.Graph{Nodes: []model.Node{installed}, Coverage: []model.Coverage{{Source: "docker", Status: "complete"}}}
			graph, err := collectDockerTemplates(context.Background(), docker, []dockerTemplate{template}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			attrs := templateAttributes(graph, model.StableID("docker-template", "demo"))
			if attrs["network_mode"] != tc.saved || attrs["template_status"] != tc.status || attrs["template_differences"] != tc.difference ||
				len(graph.Edges) != 1 || graph.Edges[0].To != model.StableID("docker-template-network", tc.saved) {
				t.Fatalf("template network identity or comparison drifted: %+v", graph)
			}
		})
	}
}

func TestSavedDockerTemplateDistinguishesUnavailableFromAbsent(t *testing.T) {
	saved, err := parseDockerTemplate([]byte(savedDockerExample))
	if err != nil {
		t.Fatal(err)
	}
	id := model.StableID("docker-template", "example")
	for _, test := range []struct {
		name, status, expected string
		stale, installed       bool
	}{
		{name: "fresh complete without match", status: "complete", expected: "saved_only"},
		{name: "fresh partial without match", status: "partial", expected: "unverified"},
		{name: "fresh partial exact match", status: "partial", expected: "matches", installed: true},
		{name: "retained Docker notes", status: "complete", expected: "unverified", stale: true, installed: true},
		{name: "daemon unavailable", status: "unavailable", expected: "unverified"},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := exampleDockerTemplateRuntime(t, saved)
			runtime.Coverage[0].Status, runtime.Coverage[0].Stale = test.status, test.stale
			if !test.installed {
				runtime.Nodes, runtime.Edges = nil, nil
			}
			g, err := collectDockerTemplates(context.Background(), runtime, []dockerTemplate{saved}, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			if attr := templateAttributes(g, id); attr["template_status"] != test.expected || len(g.Edges) != 5 {
				t.Fatalf("saved template lost or overstated: %+v", g)
			}
		})
	}
}

func TestSavedDockerTemplateAvoidsAmbiguousIdentity(t *testing.T) {
	saved, err := parseDockerTemplate([]byte(savedDockerExample))
	if err != nil {
		t.Fatal(err)
	}
	id := model.StableID("docker-template", "example")
	g, err := collectDockerTemplates(context.Background(), model.Graph{}, []dockerTemplate{saved, saved}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if attrs := templateAttributes(g, id); attrs["template_status"] != "ambiguous" || len(g.Edges) != 0 || g.Coverage[0].Status != "partial" {
		t.Fatalf("ambiguous templates were treated as authoritative: %+v", g)
	}
	runtime := exampleDockerTemplateRuntime(t, saved)
	runtime.Nodes[0].Name = "Example"
	g, err = collectDockerTemplates(context.Background(), runtime, []dockerTemplate{saved}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if attrs := templateAttributes(g, id); attrs["template_status"] != "ambiguous" {
		t.Fatalf("case-only match treated as exact: %+v", g)
	}
}

func TestSavedDockerTemplateLegacyAndUnsafeXML(t *testing.T) {
	template, err := parseDockerTemplate([]byte(`<Container><Name>legacy</Name><Networking>
	  <Mode>bridge</Mode><Publish><Port><HostPort>81</HostPort><ContainerPort>80</ContainerPort><Protocol>tcp</Protocol></Port></Publish>
	</Networking><Data><Volume><HostDir>/mnt/user/legacy</HostDir><ContainerDir>/data</ContainerDir><Mode>ro</Mode></Volume></Data>
	</Container>`))
	if err != nil || template.network != "bridge" || len(template.binds) != 1 ||
		!template.binds[0].ReadOnly || template.ports["80/tcp"][0].HostPort != "81" {
		t.Fatalf("legacy fields not inferred: %+v, %v", template, err)
	}
	for _, raw := range []string{
		`<!DOCTYPE Container SYSTEM "file:///synthetic"><Container><Name>one</Name></Container>`,
		`<Container><Name>one</Name><Name>two</Name></Container>`,
		`<Container><Name>one</Name></Container><Container><Name>two</Name></Container>`,
		`<Container version="3"><Name>one</Name></Container>`,
	} {
		if _, err := parseDockerTemplate([]byte(raw)); err == nil {
			t.Fatalf("accepted ambiguous or unsafe syntax: %s", raw)
		}
	}
}

func TestSavedDockerTemplateMaskedPathAndCustomPortLimit(t *testing.T) {
	template, err := parseDockerTemplate([]byte(`<Container version="2"><Name>test</Name><Network>custom</Network>
	  <Config Type="Path" Target="/data" Mask="true">/mnt/user/private-template-masked</Config>
	  <Config Type="Path" Target="/bad">/mnt/user/../private-template-malformed</Config>
	  <Config Type="Port" Target="8000" Mode="udp">18000</Config>
	</Container>`))
	if err != nil {
		t.Fatal(err)
	}
	runtime := model.Node{Attributes: map[string]string{"network_mode": "custom", "docker_bind_mounts": "[]"}}
	connections := map[string]model.Node{"network:custom": {ID: "network:custom", Kind: "network", Name: "custom"}}
	if status, differences := compareDockerTemplate(template, runtime, connections, "", dockerTemplateNetworkIndex{}); status != "installed" || len(differences) != 0 {
		t.Fatalf("unverified custom-network port mapping reported as drift: %s %v", status, differences)
	}
	g, err := collectDockerTemplates(context.Background(), model.Graph{}, []dockerTemplate{template}, nil, false)
	if err != nil || !template.invalidPaths || len(g.Edges) != 1 || g.Coverage[0].Status != "partial" {
		t.Fatalf("unsafe path treated as usable: %+v, %v", g, err)
	}
	raw, _ := json.Marshal(g)
	if strings.Contains(string(raw), "private-template-") {
		t.Fatal("invalid or masked template path leaked")
	}
}

func exampleDockerTemplateRuntime(t *testing.T, template dockerTemplate) model.Graph {
	t.Helper()
	mounts, _ := json.Marshal(template.binds)
	ports, _ := json.Marshal(template.ports)
	g := model.Graph{Coverage: []model.Coverage{{Source: "docker", Status: "complete"}}}
	g.Nodes = []model.Node{{ID: "container", Name: "example", Kind: "container", Attributes: map[string]string{
		"network_mode": "default", "docker_bind_mounts": string(mounts), "ports_configured": string(ports),
	}}}
	for _, network := range template.networks {
		g.Nodes = append(g.Nodes, model.Node{ID: network, Name: network, Kind: "network"})
		g.Edges = append(g.Edges, model.Edge{From: "container", To: network, Relation: "attached_to"})
	}
	return g
}

func templateAttributes(g model.Graph, id string) map[string]string {
	for _, n := range g.Nodes {
		if n.ID == id {
			return n.Attributes
		}
	}
	return nil
}
