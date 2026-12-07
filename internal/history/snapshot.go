// Package history stores boot-local inventory captures and compares their configuration.
package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"

	"github.com/alexphillips-dev/ImpactGuard/internal/graph"
	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

var ErrTooLarge = errors.New("history capture exceeds the size limit")

// Canonical returns an owned, validated graph and its normalized JSON representation.
func Canonical(g model.Graph) (model.Graph, []byte, error) {
	if err := g.Validate(); err != nil {
		return model.Graph{}, nil, err
	}
	g.Nodes = append([]model.Node(nil), g.Nodes...)
	for i := range g.Nodes {
		g.Nodes[i].Attributes = maps.Clone(g.Nodes[i].Attributes)
	}
	g.Coverage = append([]model.Coverage{}, g.Coverage...)
	g.Warnings = append([]string(nil), g.Warnings...)
	g.Normalize()
	encoded, err := json.Marshal(g)
	if err != nil {
		return model.Graph{}, nil, err
	}
	if len(encoded) > graph.MaxBytes {
		return model.Graph{}, nil, ErrTooLarge
	}
	return g, encoded, nil
}

// ID is the identity of the exact normalized JSON, without a response newline.
func ID(canonical []byte) string {
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:])
}
