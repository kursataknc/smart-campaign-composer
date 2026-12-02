package segment

import (
	"bytes"
	"encoding/json"
)

// Marshal validates n and encodes it canonically: struct field order, no HTML
// escaping, no trailing newline. The result is what Phase 4 stores and shows
// instead of the model's raw text. For every node that passes Validate,
// Parse(Marshal(n)) equals n.
func Marshal(n Node) ([]byte, error) {
	if err := Validate(n); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(n); err != nil {
		return nil, invalid("encode: %s", echo(err.Error()))
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// normalize makes decoded trees canonical: an empty "where" list means the
// same as an absent one, and encoding/json drops empty slices on output
// (omitempty), so it is stored as nil to keep Parse(Marshal(n)) == n.
func normalize(n *Node) {
	for i := range n.And {
		normalize(&n.And[i])
	}
	for i := range n.Or {
		normalize(&n.Or[i])
	}
	if n.Not != nil {
		normalize(n.Not)
	}
	for _, r := range []*Relation{n.Exists, n.NotExists} {
		if r != nil && len(r.Where) == 0 {
			r.Where = nil
		}
	}
}
