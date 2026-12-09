package model

import (
	"strings"
	"testing"
)

func TestPoolFaultModelEncodesWithCanonicalMemberOrder(t *testing.T) {
	model := PoolFaultModel{Version: PoolFaultModelVersion, ObservedAt: "2026-12-09T14:00:00Z", Groups: []PoolFaultGroup{
		{Members: []string{"slot-c"}, Exact: true},
		{Members: []string{"slot-b", "slot-a"}, ToleratedLosses: 1, Exact: true},
	}}
	raw := model.Encode()
	decoded, ok := DecodePoolFaultModel(raw)
	if !ok || decoded.Groups[0].Members[0] != "slot-a" || decoded.Groups[1].Members[0] != "slot-c" ||
		model.Groups[0].Members[0] != "slot-c" || model.Groups[1].Members[0] != "slot-b" {
		t.Fatalf("canonical encoding changed the source or lost the group order: %s", raw)
	}
	for _, malformed := range []string{
		strings.Replace(raw, `"version":1`, `"version":2`, 1),
		strings.Replace(raw, `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(raw, `"slot-c"`, `"slot-a"`, 1),
		strings.Replace(raw, `"tolerated_losses":1`, `"tolerated_losses":2`, 1),
		raw + `{}`,
	} {
		if _, ok := DecodePoolFaultModel(malformed); ok {
			t.Fatalf("accepted malformed fault model: %s", malformed)
		}
	}
}
