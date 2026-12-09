package diagnostics

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

func TestSupportBundleCountsDockerTemplateFindingsWithoutFiles(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	g, native := diagnosticFixture("templates", now)
	issues := model.DockerTemplateIssues{
		{File: "my-private-name-one.xml", Reasons: []string{model.DockerTemplateXMLInvalid, "private-category"}},
		{File: "my-private-name-two.xml", Reasons: []string{model.DockerTemplateXMLInvalid, model.DockerTemplatePathsInvalid}},
		{Reasons: []string{model.DockerTemplateScanLimit}},
	}
	g.Coverage = []model.Coverage{
		{Source: "docker", Status: "complete", TemplateIssues: &issues},
		{Source: "docker-templates", Status: "partial", TemplateIssues: &issues},
	}
	bundle := Build(g, &native, 4096, now)
	want := map[string]int{model.DockerTemplateXMLInvalid: 2, model.DockerTemplatePathsInvalid: 1, model.DockerTemplateScanLimit: 1}
	if len(bundle.Coverage) != 2 || len(bundle.Coverage[0].SourceFindings) != 0 || !reflect.DeepEqual(bundle.Coverage[1].SourceFindings, want) {
		t.Fatalf("source finding counts wrong: %+v", bundle.Coverage)
	}
	data := diagnosticJSON(t, bundle)
	if bytes.Contains(data, []byte("private-")) || bytes.Contains(data, []byte("template_issues")) {
		t.Fatal("sanitized bundle exposed a template name or an unrecognized category")
	}
}
