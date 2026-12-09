package collector

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestSavedDockerTemplateFileReaderRejectsLinksAndSpecialFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "templates-user")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-example.xml"), []byte(savedDockerExample), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.xml")
	if err := os.WriteFile(outside, []byte(strings.Replace(savedDockerExample, "example", "outside", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "my-link.xml")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "my-fifo.xml"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-large.xml"), make([]byte, maxDockerTemplateSize+1), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-invalid.xml"), []byte("<Container>private-xml-content"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := collectDockerTemplatesAt(context.Background(), model.Graph{}, dir)
	if err != nil || got.Coverage[0].Status != "partial" || len(got.Edges) != 5 || got.Coverage[0].TemplateIssues == nil {
		t.Fatalf("unsafe directory entries affected usable templates: %+v, %v", got, err)
	}
	want := model.DockerTemplateIssues{
		{File: "my-fifo.xml", Reasons: []string{model.DockerTemplateEntryType}},
		{File: "my-invalid.xml", Reasons: []string{model.DockerTemplateXMLInvalid}},
		{File: "my-large.xml", Reasons: []string{model.DockerTemplateTooLarge}},
		{File: "my-link.xml", Reasons: []string{model.DockerTemplateEntryType}},
	}
	if !reflect.DeepEqual(*got.Coverage[0].TemplateIssues, want) {
		t.Fatalf("wrong template file findings: %+v", *got.Coverage[0].TemplateIssues)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]string{alias: "unavailable", filepath.Join(root, "absent"): "complete"} {
		got, err := collectDockerTemplatesAt(context.Background(), model.Graph{}, name)
		if err != nil || got.Coverage[0].Status != status || len(got.Nodes) != 0 {
			t.Fatalf("untrusted directory was opened or missing directory misclassified: %+v, %v", got, err)
		}
	}
}

func TestSavedDockerTemplateFindingsIdentifySettingCategoriesAndDuplicateFiles(t *testing.T) {
	dir := t.TempDir()
	invalidSettings := `<Container version="2"><Name>settings</Name><Network>invalid network</Network>
	  <Config Type="Path" Target="/target/">relative</Config>
	  <Config Type="Port" Target="1234">invalid-port</Config></Container>`
	for name, data := range map[string]string{
		"my-first.xml":    "<Container><Name>duplicate</Name><Network>none</Network></Container>",
		"my-second.xml":   "<Container><Name>Duplicate</Name><Network>none</Network></Container>",
		"my-settings.xml": invalidSettings,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	g, err := collectDockerTemplatesAt(context.Background(), model.Graph{}, dir)
	if err != nil || len(g.Coverage) != 1 || g.Coverage[0].TemplateIssues == nil || len(g.Edges) != 0 {
		t.Fatalf("template findings missing or invalid settings became relationships: %+v, %v", g, err)
	}
	want := model.DockerTemplateIssues{
		{File: "my-first.xml", Reasons: []string{model.DockerTemplateDuplicateName}},
		{File: "my-second.xml", Reasons: []string{model.DockerTemplateDuplicateName}},
		{File: "my-settings.xml", Reasons: []string{model.DockerTemplatePathsInvalid, model.DockerTemplatePortsInvalid, model.DockerTemplateNetworkInvalid}},
	}
	if !reflect.DeepEqual(*g.Coverage[0].TemplateIssues, want) {
		t.Fatalf("wrong recorded template categories: %+v", *g.Coverage[0].TemplateIssues)
	}
}
