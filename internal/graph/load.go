package graph

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/alexphillips-dev/ImpactGuard/internal/model"
)

const MaxBytes = 10 << 20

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
	if !utf8.Valid(raw) {
		return errors.New("document must be UTF-8")
	}
	tokens := json.NewDecoder(bytes.NewReader(raw))
	tokens.UseNumber()
	if err := checkValue(tokens, 0, false); err != nil {
		return err
	}
	if _, err := tokens.Token(); err != io.EOF {
		return errors.New("unexpected data after document")
	}
	return nil
}

// The graph schema has no nullable fields and uses shallow nested objects.
// Read keys before typed decoding so duplicate JSON keys cannot hide evidence.
func checkValue(d *json.Decoder, depth int, freeKeys bool) error {
	if depth > 16 {
		return errors.New("graph nesting exceeds 16 levels")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch token {
	case nil:
		return errors.New("null is not allowed in a graph")
	case json.Delim('{'):
		keys := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return errors.New("invalid object key")
			}
			if !freeKeys && name != strings.ToLower(name) {
				return fmt.Errorf("graph field names are lowercase (byte %d)", d.InputOffset())
			}
			if keys[name] {
				return fmt.Errorf("duplicate object key at byte %d", d.InputOffset())
			}
			keys[name] = true
			if err := checkValue(d, depth+1, name == "attributes"); err != nil {
				return err
			}
		}
		_, err := d.Token()
		return err
	case json.Delim('['):
		for d.More() {
			if err := checkValue(d, depth+1, false); err != nil {
				return err
			}
		}
		_, err := d.Token()
		return err
	default:
		return nil
	}
}

func FromFile(path string) (model.Graph, error) {
	f, err := os.Open(path)
	if err != nil {
		return model.Graph{}, err
	}
	defer f.Close()
	return Decode(f)
}
