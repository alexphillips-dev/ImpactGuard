package model

import (
	"testing"
	"time"
)

func TestDockerTemplateIssueMetadataRequiresClosedReasonsAndFilename(t *testing.T) {
	g := Graph{SchemaVersion: "1.0", CollectedAt: time.Now().UTC().Format(time.RFC3339), Origin: "fixture"}
	issues := DockerTemplateIssues{{File: "my-Créative-config.xml", Reasons: []string{DockerTemplateXMLInvalid}}}
	g.Coverage = []Coverage{{Source: "docker-templates", Status: "partial", TemplateIssues: &issues}}
	if err := g.Validate(); err != nil {
		t.Fatalf("safe template finding rejected: %v", err)
	}
	report := ReportCoverage(g.Coverage)
	if report[0].TemplateIssues != nil || report[0].Status != "partial" || g.Coverage[0].TemplateIssues == nil {
		t.Fatal("report leaked private findings or changed the graph coverage")
	}
	for _, filename := range []string{"my-../other.xml", "my-direction\u202E.xml", "my-control\u0001.xml"} {
		issues[0].File = filename
		if err := g.Validate(); err == nil {
			t.Fatalf("unsafe template filename accepted: %q", filename)
		}
	}
	issues[0].File = ""
	issues[0].Reasons = []string{"private-unknown-value"}
	if err := g.Validate(); err == nil {
		t.Fatal("an unknown reason was accepted")
	}
	issues[0].Reasons = []string{DockerTemplateXMLInvalid, DockerTemplateXMLInvalid}
	if err := g.Validate(); err == nil {
		t.Fatal("a duplicate reason for one template was accepted")
	}
	issues[0].Reasons = []string{DockerTemplateScanLimit}
	g.Coverage[0].Source = "docker"
	if err := g.Validate(); err == nil {
		t.Fatal("a different source was able to introduce template findings")
	}
}
