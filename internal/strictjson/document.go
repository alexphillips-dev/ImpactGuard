// Package strictjson checks bounded JSON before typed decoding.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"
)

// Check rejects unpaired Unicode surrogates, duplicate keys, nulls, and field names that could be folded
// by encoding/json to a different spelling of a typed field. The typed decoder
// still decides which fields and types the document supports. Set freeField to
// the name of an open key map (such as node attributes), or use an empty name.
func Check(raw []byte, freeField string) error {
	if !utf8.Valid(raw) {
		return errors.New("document must be UTF-8")
	}
	if err := checkUnicodeEscapes(raw); err != nil {
		return err
	}
	tokens := json.NewDecoder(bytes.NewReader(raw))
	tokens.UseNumber()
	if err := checkValue(tokens, 0, freeField, false); err != nil {
		return err
	}
	if _, err := tokens.Token(); err != io.EOF {
		return errors.New("unexpected data after document")
	}
	return nil
}

func checkUnicodeEscapes(raw []byte) error {
	// encoding/json silently replaces unpaired surrogates with U+FFFD.
	// Skip escaped backslashes so only actual Unicode escapes are checked.
	for {
		i := bytes.IndexByte(raw, '\\')
		if i < 0 || i+1 == len(raw) {
			return nil
		}
		raw = raw[i+1:]
		if raw[0] != 'u' {
			raw = raw[1:]
			continue
		}
		if len(raw) < 5 {
			return errors.New("invalid Unicode escape")
		}
		unit, err := strconv.ParseUint(string(raw[1:5]), 16, 16)
		if err != nil {
			return errors.New("invalid Unicode escape")
		}
		raw = raw[5:]
		if unit >= 0xdc00 && unit <= 0xdfff {
			return errors.New("unpaired Unicode surrogate")
		}
		if unit >= 0xd800 && unit <= 0xdbff {
			if len(raw) < 6 || raw[0] != '\\' || raw[1] != 'u' {
				return errors.New("unpaired Unicode surrogate")
			}
			next, err := strconv.ParseUint(string(raw[2:6]), 16, 16)
			if err != nil || next < 0xdc00 || next > 0xdfff {
				return errors.New("unpaired Unicode surrogate")
			}
			raw = raw[6:]
		}
	}
}

func checkValue(d *json.Decoder, depth int, freeField string, freeKeys bool) error {
	if depth > 16 {
		return errors.New("document nesting exceeds 16 levels")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch token {
	case nil:
		return errors.New("null is not allowed in the document")
	case json.Delim('{'):
		keys := map[string]struct{}{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || (!freeKeys && !fieldName(name)) {
				return fmt.Errorf("object field names must use lowercase ASCII at byte %d", d.InputOffset())
			}
			if _, duplicate := keys[name]; duplicate {
				return fmt.Errorf("duplicate object key at byte %d", d.InputOffset())
			}
			keys[name] = struct{}{}
			if err := checkValue(d, depth+1, freeField, freeField != "" && name == freeField); err != nil {
				return err
			}
		}
		_, err := d.Token()
		return err
	case json.Delim('['):
		for d.More() {
			if err := checkValue(d, depth+1, freeField, false); err != nil {
				return err
			}
		}
		_, err := d.Token()
		return err
	default:
		return nil
	}
}

func fieldName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c != '_' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}
