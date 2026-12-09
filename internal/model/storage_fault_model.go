package model

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
)

const (
	StoragePoolFaultModelAttribute = "storage_pool_fault_model"
	PoolFaultModelVersion          = 1
	maxPoolFaultModelBytes         = 32 << 10
	maxPoolFaultModelMembers       = 256
)

// PoolFaultModel describes current data availability under combinations of
// lost pool members. It contains graph identities and no native device paths.
type PoolFaultModel struct {
	Version    int              `json:"version"`
	ObservedAt string           `json:"observed_at"`
	Groups     []PoolFaultGroup `json:"groups"`
}

type PoolFaultGroup struct {
	Members         []string `json:"members"`
	ToleratedLosses int      `json:"tolerated_losses"`
	// Exact means exceeding the limit loses this group. Otherwise the limit
	// is a lower bound and a larger loss may depend on chunk placement.
	Exact bool `json:"exact"`
}

func (m PoolFaultModel) Encode() string {
	if !m.valid() {
		return ""
	}
	m.Groups = slices.Clone(m.Groups)
	for i := range m.Groups {
		m.Groups[i].Members = slices.Clone(m.Groups[i].Members)
		slices.Sort(m.Groups[i].Members)
	}
	slices.SortFunc(m.Groups, func(a, b PoolFaultGroup) int {
		return strings.Compare(a.Members[0], b.Members[0])
	})
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > maxPoolFaultModelBytes {
		return ""
	}
	return string(raw)
}

func DecodePoolFaultModel(raw string) (PoolFaultModel, bool) {
	if len(raw) == 0 || len(raw) > maxPoolFaultModelBytes || strictjson.Check([]byte(raw), "") != nil {
		return PoolFaultModel{}, false
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var m PoolFaultModel
	if err := decoder.Decode(&m); err != nil || !m.valid() {
		return PoolFaultModel{}, false
	}
	return m, true
}

func (m PoolFaultModel) valid() bool {
	at, err := time.Parse(time.RFC3339, m.ObservedAt)
	if m.Version != PoolFaultModelVersion || err != nil || at.IsZero() || len(m.Groups) == 0 || len(m.Groups) > maxPoolFaultModelMembers {
		return false
	}
	seen := make(map[string]bool)
	for _, group := range m.Groups {
		if group.ToleratedLosses < 0 || group.ToleratedLosses >= len(group.Members) || len(group.Members) > maxPoolFaultModelMembers-len(seen) {
			return false
		}
		for _, id := range group.Members {
			if strings.TrimSpace(id) == "" || len(id) > 256 || seen[id] {
				return false
			}
			seen[id] = true
		}
	}
	return true
}
