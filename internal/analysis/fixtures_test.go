package analysis

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
)

func TestGoldenFixtures(t *testing.T) {
	type testCase struct {
		File     string `json:"file"`
		Node     string `json:"node"`
		Scenario string `json:"scenario"`
		Observed int    `json:"observed_count"`
		Inferred int    `json:"inferred_count"`
	}
	base := filepath.Join("..", "..", "fixtures", "cases")
	raw, err := os.ReadFile(filepath.Join(base, "expected-cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []testCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.File+"/"+tc.Node, func(t *testing.T) {
			g, err := graph.FromFile(filepath.Join(base, tc.File))
			if err != nil {
				t.Fatal(err)
			}
			rep, err := Analyze(g, tc.Node, tc.Scenario)
			if err != nil {
				t.Fatal(err)
			}
			if rep.ObservedCount != tc.Observed || rep.InferredCount != tc.Inferred {
				t.Fatalf("got %d observed, %d inferred; expected %d/%d", rep.ObservedCount, rep.InferredCount, tc.Observed, tc.Inferred)
			}
		})
	}
}
