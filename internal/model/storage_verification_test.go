package model

import (
	"slices"
	"strings"
	"testing"
)

func TestStorageFileVerificationRoundTrip(t *testing.T) {
	original := StorageFileVerification{
		ObservedAt: "2026-12-08T16:25:30.123Z", Verified: 10, MultipleLocations: 2, Unverified: 3,
		Pools: []StoragePoolFileCount{{"pool:b", 2}, {"pool:a", 3}},
	}
	value, ok := DecodeStorageFileVerification(original.Encode())
	expected := []StoragePoolFileCount{{"pool:a", 3}, {"pool:b", 2}}
	if !ok || value.ObservedAt != original.ObservedAt || value.Verified != 10 || value.MultipleLocations != 2 ||
		value.Unverified != 3 || value.Complete || !slices.Equal(value.Pools, expected) {
		t.Fatalf("verification round trip changed observations: %+v, %t", value, ok)
	}
	if original.Pools[0].PoolID != "pool:b" {
		t.Fatal("encoding changed the input order")
	}
	empty := StorageFileVerification{ObservedAt: original.ObservedAt}
	if value, ok := DecodeStorageFileVerification(empty.Encode()); !ok || value.Complete || value.Verified != 0 {
		t.Fatalf("empty incomplete verification was dropped: %+v, %t", value, ok)
	}
}

func TestDecodeStorageFileVerificationRejectsMalformedObservations(t *testing.T) {
	timestamp := `"observed_at":"2026-12-08T16:25:30Z"`
	for _, raw := range []string{
		"",
		`{"observed_at":"now","verified":10}`,
		`{"observed_at":"0001-01-01T00:00:00Z","verified":10}`,
		`{` + timestamp + `,"verified":-1}`,
		`{` + timestamp + `,"unverified":65537}`,
		`{` + timestamp + `,"verified":65535,"multiple_locations":2}`,
		`{` + timestamp + `,"verified":2,"pools":[{"pool_id":"pool:x","files":3}]}`,
		`{` + timestamp + `,"verified":2,"pools":[{"pool_id":"pool:x","files":0}]}`,
		`{` + timestamp + `,"verified":2,"pools":[{"pool_id":"","files":1}]}`,
		`{` + timestamp + `,"verified":2,"pools":[{"pool_id":"pool:x","files":1},{"pool_id":"pool:x","files":1}]}`,
		`{` + timestamp + `,"verified":2,"\u0076erified":1}`,
		`{` + timestamp + `,"Verified":2}`,
		`{` + timestamp + `,"verified":2,"pools":[{"pool_id":"pool:x","files":1,"fileſ":2}]}`,
		`{` + timestamp + `,"verified":2,"pools":null}`,
		`{` + timestamp + `,"file_names":["example"]}`,
		`{` + timestamp + `} {}`,
		strings.Repeat(" ", maxStorageVerificationBytes+1),
	} {
		if value, ok := DecodeStorageFileVerification(raw); ok {
			t.Errorf("invalid verification was accepted: %+v", value)
		}
	}
	invalid := StorageFileVerification{ObservedAt: "2026-12-08T16:25:30Z", Verified: -1}
	if invalid.Encode() != "" {
		t.Fatal("encoded an invalid verification")
	}
}
