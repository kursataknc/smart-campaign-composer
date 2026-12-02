package segment

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Rules that must survive Parse -> Marshal -> Parse unchanged, so the rule we
// store and show is exactly the rule that was validated.
var roundTripInputs = map[string]string{
	"dotted city":         `{"field":"city","op":"eq","value":"İstanbul"}`,
	"empty string":        `{"field":"city","op":"eq","value":""}`,
	"html chars in":       `{"field":"city","op":"in","value":["a<b&c","x>y"]}`,
	"zero number":         `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":0}]}}`,
	"max number":          `{"exists":{"relation":"orders","within_days":365,"where":[{"field":"total","op":"lte","value":1e9}]}}`,
	"empty where":         `{"exists":{"relation":"orders","within_days":3,"where":[]}}`,
	"empty where nest":    `{"and":[{"not_exists":{"relation":"orders","within_days":30,"where":[]}},{"field":"city","op":"eq","value":"Ankara"}]}`,
	"where entry":         `{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"event_type","op":"eq","value":"added"}]}}`,
	"not_exists no where": `{"not_exists":{"relation":"orders","within_days":30}}`,
	"nested boolean":      `{"or":[{"not":{"field":"language","op":"eq","value":"tr"}},{"and":[{"field":"city","op":"neq","value":"Izmir"}]}]}`,
	"sample brief": `{"and":[{"field":"city","op":"eq","value":"Istanbul"},` +
		`{"exists":{"relation":"cart_events","within_days":30,"where":[{"field":"event_type","op":"eq","value":"added"}]}},` +
		`{"not_exists":{"relation":"orders","within_days":30}}]}`,
}

func TestRoundTrip_ParseMarshalParse(t *testing.T) {
	for name, in := range roundTripInputs {
		t.Run(name, func(t *testing.T) {
			n, err := Parse([]byte(in))
			if err != nil {
				t.Fatalf("Parse(input): %v", err)
			}
			b, err := Marshal(n)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			n2, err := Parse(b)
			if err != nil {
				t.Fatalf("Parse(Marshal(n)) = %v; marshaled %s", err, b)
			}
			if !reflect.DeepEqual(n, n2) {
				t.Fatalf("round trip changed the rule\n got  %#v\n want %#v\n json %s", n2, n, b)
			}
			b2, err := Marshal(n2)
			if err != nil || string(b2) != string(b) {
				t.Fatalf("encoding is not stable: %s vs %s (err %v)", b, b2, err)
			}
		})
	}
}

func TestMarshal_RejectsInvalidNode(t *testing.T) {
	deep := Node{Field: "city", Op: "eq", Value: "x"}
	for i := 0; i < MaxDepth+1; i++ {
		d := deep
		deep = Node{Not: &d}
	}
	for name, n := range map[string]Node{
		"empty and":     {And: []Node{}},
		"empty node":    {},
		"unknown field": {Field: "password", Op: "eq", Value: "x"},
		"too deep":      deep,
	} {
		t.Run(name, func(t *testing.T) {
			b, err := Marshal(n)
			if !errors.Is(err, ErrInvalidSegment) {
				t.Fatalf("Marshal = %q, %v; want ErrInvalidSegment", b, err)
			}
			if len(b) != 0 {
				t.Fatalf("Marshal returned output %q alongside the error", b)
			}
		})
	}
}

func TestMarshal_NoHTMLEscapeAndNoNewline(t *testing.T) {
	n := Node{Field: "city", Op: "eq", Value: "a<b&c>d"}
	b, err := Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "a<b&c>d") || strings.Contains(string(b), `\u00`) {
		t.Fatalf("html escaped: %s", b)
	}
	if strings.HasSuffix(string(b), "\n") {
		t.Fatalf("trailing newline: %q", b)
	}
}
