package model

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
)

const (
	StorageFileVerificationAttribute = "storage_file_verification"
	// PoolMembershipObservedAtAttribute marks a complete data-member census
	// verified against the native filesystem and the Unraid slot inventory.
	PoolMembershipObservedAtAttribute = "storage_pool_membership_observed_at"
	NativePoolTopologyEvidenceSource  = "Native filesystem topology"

	maxStorageVerificationBytes = 32 << 10
	maxStorageVerificationFiles = 65536
	maxStorageVerificationPools = 64
)

// StorageFileVerification records bounded, name-free counts for an ordinary
// Unraid user-share path. Verified includes unique locations on array disks.
// Pools breaks out the subset verified on pools. Complete describes the walk,
// while MultipleLocations and Unverified describe the entries it could not place.
type StorageFileVerification struct {
	ObservedAt        string                 `json:"observed_at"`
	Verified          int                    `json:"verified"`
	MultipleLocations int                    `json:"multiple_locations"`
	Unverified        int                    `json:"unverified"`
	Complete          bool                   `json:"complete"`
	Pools             []StoragePoolFileCount `json:"pools,omitempty"`
}

type StoragePoolFileCount struct {
	PoolID string `json:"pool_id"`
	Files  int    `json:"files"`
}

// Encode uses a node attribute so older versions can still read the graph.
func (v StorageFileVerification) Encode() string {
	if !v.valid() {
		return ""
	}
	v.Pools = slices.Clone(v.Pools)
	slices.SortFunc(v.Pools, func(a, b StoragePoolFileCount) int { return strings.Compare(a.PoolID, b.PoolID) })
	encoded, err := json.Marshal(v)
	if err != nil || len(encoded) > maxStorageVerificationBytes {
		return ""
	}
	return string(encoded)
}

func DecodeStorageFileVerification(encoded string) (StorageFileVerification, bool) {
	if len(encoded) == 0 || len(encoded) > maxStorageVerificationBytes || strictjson.Check([]byte(encoded), "") != nil {
		return StorageFileVerification{}, false
	}
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var value StorageFileVerification
	if err := decoder.Decode(&value); err != nil || !value.valid() {
		return StorageFileVerification{}, false
	}
	return value, true
}

func (v StorageFileVerification) valid() bool {
	observedAt, err := time.Parse(time.RFC3339, v.ObservedAt)
	if err != nil || observedAt.IsZero() || len(v.Pools) > maxStorageVerificationPools {
		return false
	}
	remaining := maxStorageVerificationFiles
	for _, count := range []int{v.Verified, v.MultipleLocations, v.Unverified} {
		if count < 0 || count > remaining {
			return false
		}
		remaining -= count
	}
	poolIDs := make(map[string]bool, len(v.Pools))
	unassigned := v.Verified
	for _, pool := range v.Pools {
		if strings.TrimSpace(pool.PoolID) == "" || len(pool.PoolID) > 256 || poolIDs[pool.PoolID] ||
			pool.Files <= 0 || pool.Files > unassigned {
			return false
		}
		poolIDs[pool.PoolID] = true
		unassigned -= pool.Files
	}
	return true
}
