package graph

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
	"github.com/alexphillips-dev/ImpactGuard/internal/strictjson"
)

const MaxBytes = 10 << 20

var ErrNormalizedTooLarge = errors.New("normalized graph exceeds 10 MiB")

// MarshalNormalized applies the same representation and size limit used by
// the API and snapshot history. The caller must validate and normalize g.
func MarshalNormalized(g model.Graph) ([]byte, error) {
	encoded, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	if len(encoded) > MaxBytes {
		return nil, ErrNormalizedTooLarge
	}
	return encoded, nil
}

func Decode(r io.Reader) (model.Graph, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return model.Graph{}, fmt.Errorf("read graph: %w", err)
	}
	if len(raw) > MaxBytes {
		return model.Graph{}, errors.New("graph exceeds 10 MiB")
	}
	if err := CheckDocument(raw); err != nil {
		return model.Graph{}, fmt.Errorf("decode graph: %w", err)
	}
	var g model.Graph
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&g); err != nil {
		return model.Graph{}, fmt.Errorf("decode graph: %w", err)
	}
	if g.Nodes == nil || g.Edges == nil {
		return model.Graph{}, errors.New("nodes and edges arrays are required")
	}
	if err := g.Validate(); err != nil {
		return model.Graph{}, err
	}
	g.Normalize()
	return g, nil
}

// CheckDocument rejects ambiguous JSON before typed decoding.
func CheckDocument(raw []byte) error {
	return strictjson.Check(raw, "attributes")
}

func FromFile(path string) (model.Graph, error) {
	f, err := os.Open(path)
	if err != nil {
		return model.Graph{}, err
	}
	defer f.Close()
	g, err := Decode(f)
	if err != nil {
		return model.Graph{}, err
	}
	if _, err := MarshalNormalized(g); err != nil {
		return model.Graph{}, err
	}
	return g, nil
}
