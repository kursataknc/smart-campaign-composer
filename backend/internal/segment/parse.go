package segment

import (
	"bytes"
	"encoding/json"
	"io"
)

// Parse decodes one JSON rule. It rejects, in order: input over MaxInputBytes
// (before reading it), non-object roots, bracket nesting beyond maxTokenDepth
// and duplicate keys (one cheap token walk, before any struct decode), trailing
// data, unknown keys and mistyped values.
func Parse(data []byte) (Node, error) {
	if len(data) > MaxInputBytes {
		return Node{}, invalid("input is %d bytes, size limit is %d", len(data), MaxInputBytes)
	}
	if err := walkTokens(data); err != nil {
		return Node{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var n Node
	if err := dec.Decode(&n); err != nil {
		return Node{}, invalid("decode: %s", echo(err.Error()))
	}
	normalize(&n)
	return n, nil
}

// knownKeys is every JSON key the DSL uses, spelled exactly.
var knownKeys = map[string]bool{
	"and": true, "or": true, "not": true, "field": true, "op": true, "value": true,
	"exists": true, "not_exists": true, "relation": true, "within_days": true, "where": true,
}

type frame struct {
	obj       bool
	expectKey bool
	keys      map[string]struct{}
}

// walkTokens checks structure only: root is an object, nesting is bounded,
// no object repeats a key, nothing follows the root value.
func walkTokens(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var stack []*frame
	for first := true; ; first = false {
		tok, err := dec.Token()
		if err == io.EOF {
			if len(stack) != 0 || first {
				return invalid("unexpected end of JSON")
			}
			return nil
		}
		if err != nil {
			return invalid("syntax: %s", echo(err.Error()))
		}
		if first {
			if d, ok := tok.(json.Delim); !ok || d != '{' {
				return invalid("the rule must be a JSON object")
			}
		} else if len(stack) == 0 {
			return invalid("unexpected data after the rule")
		}

		var top *frame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		closing := false
		if d, ok := tok.(json.Delim); ok && (d == '}' || d == ']') {
			closing = true
		}
		if !closing && top != nil && top.obj && top.expectKey {
			key, ok := tok.(string)
			if !ok {
				return invalid("object key expected")
			}
			// encoding/json matches struct keys case-insensitively and folds
			// some Unicode (ſ, K), so "Value" would silently override "value".
			// Only the exact spellings are allowed.
			if !knownKeys[key] {
				return invalid("unknown key %s", echo(key))
			}
			if _, dup := top.keys[key]; dup {
				return invalid("duplicate key %s", echo(key))
			}
			top.keys[key] = struct{}{}
			top.expectKey = false
			continue
		}

		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				if len(stack) >= maxTokenDepth {
					return invalid("nesting is too deep (limit %d brackets)", maxTokenDepth)
				}
				stack = append(stack, &frame{obj: d == '{', expectKey: d == '{', keys: map[string]struct{}{}})
				continue
			default: // '}' or ']'
				stack = stack[:len(stack)-1]
			}
		}
		// A value (scalar or a just-closed container) finished in its parent.
		if len(stack) > 0 {
			if p := stack[len(stack)-1]; p.obj {
				p.expectKey = true
			}
		}
	}
}
