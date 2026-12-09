package graph

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const validEmpty = `{"schema_version":"1.0","collected_at":"2026-10-15T08:00:00Z","origin":"test","nodes":[],"edges":[]}`

func TestDecodeRejectsMalformedInput(t *testing.T) {
	for _, tc := range []struct{ name, data, want string }{
		{"duplicate", strings.Replace(validEmpty, `"origin":"test"`, `"origin":"test","origin":"other"`, 1), "duplicate object key"},
		{"case alias", strings.Replace(validEmpty, `"origin":"test"`, `"Origin":"test"`, 1), "lowercase"},
		{"Unicode field alias", strings.Replace(validEmpty, `"schema_version":"1.0"`, `"schema_version":"1.0","\u017fchema_version":"1.0"`, 1), "lowercase ASCII"},
		{"Unicode field alias alone", strings.Replace(validEmpty, `"schema_version"`, `"\u017fchema_version"`, 1), "lowercase ASCII"},
		{"unknown", strings.Replace(validEmpty, `"nodes":[]`, `"nodes":[],"extra":true`, 1), "unknown field"},
		{"timestamp", strings.Replace(validEmpty, "2026-10-15T08:00:00Z", "yesterday", 1), "timestamp"},
		{"schema", strings.Replace(validEmpty, "1.0", "2.0", 1), "schema_version"},
		{"null", strings.Replace(validEmpty, `"nodes":[]`, `"nodes":null`, 1), "null is not allowed"},
		{"missing array", strings.Replace(validEmpty, `"nodes":[],`, "", 1), "arrays are required"},
		{"extra document", validEmpty + " {}", "unexpected data"},
		{"oversize", validEmpty + strings.Repeat(" ", MaxBytes), "exceeds 10 MiB"},
		{"invalid UTF-8", validEmpty + "\xff", "UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(tc.data)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestDecodePreservesUnicodeIdentities(t *testing.T) {
	for _, tc := range []struct{ name, escaped, decoded string }{
		{"paired surrogates", `vm-\uD83d\ude00`, "vm-😀"},
		{"literal Unicode", "vm-😀", "vm-😀"},
		{"escaped backslash", `vm-\\ud800`, `vm-\ud800`},
		{"replacement character", `vm-\ufffd`, "vm-�"},
		{"unpaired high", `vm-\ud800`, ""},
		{"unpaired low", `vm-\udfff`, ""},
		{"high followed by non-surrogate", `vm-\ud800\u0041`, ""},
		{"high followed by high", `vm-\ud800\udbff`, ""},
		{"high followed by escaped backslash", `vm-\ud800\\udc00`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			document := strings.Replace(validEmpty, `"nodes":[]`,
				`"nodes":[{"id":"`+tc.escaped+`","name":"Fixture","kind":"vm"}]`, 1)
			g, err := Decode(strings.NewReader(document))
			if tc.decoded == "" {
				if err == nil || !strings.Contains(err.Error(), "unpaired Unicode surrogate") {
					t.Fatalf("expected a surrogate error, got %v", err)
				}
			} else if err != nil || len(g.Nodes) != 1 || g.Nodes[0].ID != tc.decoded {
				t.Fatalf("ID did not survive decoding: %+v, %v", g.Nodes, err)
			}
		})
	}
}

func TestFromFileRejectsOversizedNormalizedGraph(t *testing.T) {
	for _, tc := range []struct {
		name, character string
		tooLarge        bool
	}{
		{name: "normalized control", character: "a"},
		{name: "escaped label expands past the limit", character: "<", tooLarge: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			label := strings.Repeat(tc.character, 1_800_000)
			raw := strings.Replace(validEmpty, `"nodes":[]`,
				`"nodes":[{"id":"fixture","name":"`+label+`","kind":"service"}]`, 1)
			if len(raw) > MaxBytes {
				t.Fatal("fixture must fit the input byte limit")
			}
			path := filepath.Join(t.TempDir(), "graph.json")
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			g, err := FromFile(path)
			if tc.tooLarge {
				if !errors.Is(err, ErrNormalizedTooLarge) || len(g.Nodes) != 0 {
					t.Fatalf("import accepted a graph too large for the API: %v", err)
				}
			} else if err != nil || len(g.Nodes) != 1 || g.Nodes[0].Name != label {
				t.Fatalf("import rejected the size control: %v", err)
			}
		})
	}
}

func TestDecodeMergesEvidenceByConfidence(t *testing.T) {
	const sample = `{
	  "schema_version":"1.0","collected_at":"2026-10-15T09:00:00+01:00","origin":"mixed",
	  "nodes":[{"id":"path","kind":"storage_path","name":"/mnt/user/appdata"},{"id":"app","kind":"container","name":"demo","attributes":{"Legacy":"value","ſchema_version":"separate attribute","legacy":"different value"}}],
	  "edges":[
	    {"from":"app","to":"path","relation":"mounts","confidence":"observed","evidence":[{"source":"docker","detail":"bind","observed_at":"2026-10-15T08:00:00Z"}]},
	    {"from":"app","to":"path","relation":"mounts","confidence":"inferred","evidence":[{"source":"manual","detail":"unverified"}]},
	    {"from":"app","to":"path","relation":"mounts","confidence":"observed","evidence":[{"source":"docker","detail":"bind","observed_at":"2026-10-15T09:00:00+01:00"},{"source":"filesystem","detail":"path exists"}]}
	  ]}`
	g, err := Decode(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if g.CollectedAt != "2026-10-15T08:00:00Z" || len(g.Edges) != 2 || g.Edges[0].Confidence != "inferred" ||
		len(g.Edges[0].Evidence) != 1 || len(g.Edges[1].Evidence) != 2 || g.Nodes[0].Attributes["Legacy"] != "value" ||
		g.Nodes[0].Attributes["ſchema_version"] != "separate attribute" || g.Nodes[0].Attributes["legacy"] != "different value" {
		t.Fatalf("unexpected canonical data: %+v", g)
	}
	for _, tc := range []struct{ old, replacement, want string }{
		{`"to":"path"`, `"to":"missing"`, "unknown node"},
		{`"confidence":"observed"`, `"confidence":"verified"`, "invalid confidence"},
		{`[{"source":"manual","detail":"unverified"}]`, "[]", "requires evidence"},
		{`"observed_at":"2026-10-15T08:00:00Z"`, `"observed_at":"unknown"`, "observed_at"},
		{`"source":"docker"`, `"source":"docker","ſource":"fixture"`, "lowercase ASCII"},
		{`"Legacy":"value"`, `"Legacy":"value","\u004cegacy":"duplicate"`, "duplicate object key"},
	} {
		data := strings.Replace(sample, tc.old, tc.replacement, 1)
		if _, err := Decode(strings.NewReader(data)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %q, got %v", tc.want, err)
		}
	}
}

func TestDecodeLargeCyclicInventory(t *testing.T) {
	g := model.Graph{SchemaVersion: "1.0", CollectedAt: "2026-10-15T08:00:00Z", Origin: "generated"}
	for i := 0; i < 1200; i++ {
		id := fmt.Sprint(i)
		g.Nodes = append(g.Nodes, model.Node{ID: id, Kind: "service", Name: id})
		g.Edges = append(g.Edges, model.Edge{From: id, To: fmt.Sprint((i + 1) % 1200), Relation: "requires", Confidence: "observed", Evidence: []model.Evidence{{Source: "generated", Detail: "reference"}}})
	}
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(strings.NewReader(string(b)))
	if err != nil || len(decoded.Nodes) != 1200 || len(decoded.Edges) != 1200 {
		t.Fatalf("expected inventory and cycles to survive validation: %v", err)
	}
}

func TestDecodeRequiresAddressableComponentIDs(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		valid    bool
	}{
		{name: "internal spaces and Unicode", id: "service:Bibliothèque 日 & +", valid: true},
		{name: "exact byte limit", id: strings.Repeat("é", model.MaxComponentIDBytes/2), valid: true},
		{name: "exceeds byte limit", id: strings.Repeat("é", model.MaxComponentIDBytes/2) + "a"},
		{name: "only whitespace", id: " \u2003"},
		{name: "tab", id: "external\tresource"},
		{name: "C1 control", id: "external\u009fresource"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node, err := json.Marshal(model.Node{ID: tc.id, Name: "Fixture", Kind: "service"})
			if err != nil {
				t.Fatal(err)
			}
			document := strings.Replace(validEmpty, `"nodes":[]`, `"nodes":[`+string(node)+`]`, 1)
			decoded, err := Decode(strings.NewReader(document))
			if !tc.valid {
				if err == nil || !strings.Contains(err.Error(), "nodes[0] id") {
					t.Fatalf("expected invalid ID, got %v", err)
				}
			} else if err != nil || len(decoded.Nodes) != 1 || decoded.Nodes[0].ID != tc.id {
				t.Fatalf("ID did not survive decoding: %v", err)
			}
		})
	}
}
