package segment

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

const sampleRule = `{"and": [
  {"field": "city", "op": "eq", "value": "Istanbul"},
  {"exists": {"relation": "cart_events", "within_days": 30,
              "where": [{"field": "event_type", "op": "eq", "value": "added"}]}},
  {"not_exists": {"relation": "orders", "within_days": 30}}
]}`

func sampleNode() Node {
	return Node{And: []Node{
		{Cond: Cond{Field: "city", Op: "eq", Value: "Istanbul"}},
		{Exists: &Relation{Relation: "cart_events", WithinDays: 30,
			Where: []Cond{{Field: "event_type", Op: "eq", Value: "added"}}}},
		{NotExists: &Relation{Relation: "orders", WithinDays: 30}},
	}}
}

func TestParse_valid(t *testing.T) {
	got, err := Parse([]byte(sampleRule))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !reflect.DeepEqual(got, sampleNode()) {
		t.Fatalf("Parse = %#v, want %#v", got, sampleNode())
	}
}

func TestParse_rejects(t *testing.T) {
	cases := []struct{ name, in string }{
		{"unknown key", `{"and":[],"bogus":1}`},
		{"unknown key in relation", `{"exists":{"relation":"orders","within_days":3,"bogus":1}}`},
		{"unknown key in where", `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":1,"x":1}]}}`},
		{"trailing value", `{"field":"city","op":"eq","value":"a"} {}`},
		{"trailing garbage", `{"field":"city","op":"eq","value":"a"} xyz`},
		{"duplicate key", `{"field":"city","field":"language","op":"eq","value":"a"}`},
		{"empty input", ``},
		{"whitespace only", "  \n"},
		{"array root", `[]`},
		{"string root", `"x"`},
		{"null root", `null`},
		{"number root", `1`},
		{"object value with arbitrary keys", `{"field":"city","op":"eq","value":{"a":1}}`},
		{"huge exponent", `{"field":"total","op":"gt","value":1e999}`},
		{"truncated", `{"and":[`},
		{"over size", `{"field":"city","op":"eq","value":"` + strings.Repeat("a", MaxInputBytes) + `"}`},
		{"deep not chain", strings.Repeat(`{"not":`, 2000) + `{}` + strings.Repeat(`}`, 2000)},
		{"deep arrays", `{"and":` + strings.Repeat(`[`, 3000) + strings.Repeat(`]`, 3000) + `}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.in))
			if err == nil {
				t.Fatal("Parse accepted invalid input")
			}
			if !errors.Is(err, ErrInvalidSegment) {
				t.Fatalf("error %v does not wrap ErrInvalidSegment", err)
			}
		})
	}
}

func TestParse_oversizedInputsRejectedBeforeDecode(t *testing.T) {
	body := []byte(`{"and":[` + strings.Repeat(`{"field":"city","op":"eq","value":"a"},`, 300000) + `{}]}`)
	if len(body) < 10<<20 {
		t.Fatalf("test body only %d bytes", len(body))
	}
	start := time.Now()
	_, err := Parse(body)
	if err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("want a size-limit error, got %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("rejecting a 10 MB body took %v", d)
	}
}

func TestParse_deepChainRejectedByDepthNotSize(t *testing.T) {
	in := strings.Repeat(`{"not":`, 2000) + `{}` + strings.Repeat(`}`, 2000)
	if len(in) > MaxInputBytes {
		t.Fatalf("test input is %d bytes, must fit the size limit to exercise the depth check", len(in))
	}
	_, err := Parse([]byte(in))
	if err == nil || !strings.Contains(err.Error(), "deep") {
		t.Fatalf("want a nesting-depth error, got %v", err)
	}
}

func TestParse_errorEchoIsBounded(t *testing.T) {
	_, err := Parse([]byte(`{"` + strings.Repeat("k", 5000) + `":1}`))
	if err == nil {
		t.Fatal("want error")
	}
	if n := len([]rune(err.Error())); n > 300 {
		t.Fatalf("error message is %d runes; untrusted input must be echoed in bounded form", n)
	}
}

// encoding/json matches struct keys case-insensitively, so without an exact
// key check "Value" would override "value" and the executed rule would differ
// from the JSON a human approved.
func TestParse_rejectsCaseVariantKeys(t *testing.T) {
	cases := map[string]string{
		"duplicate by case":   `{"field":"city","op":"eq","value":"a","Value":"b"}`,
		"AND next to and":     `{"and":[{"field":"city","op":"eq","value":"a"}],"AND":[{"field":"city","op":"eq","value":"b"}]}`,
		"all caps keys":       `{"Field":"city","OP":"eq","VALUE":"x"}`,
		"long s folds to s":   `{"exiſts":{"relation":"orders","within_days":3}}`,
		"within_days variant": `{"exists":{"relation":"orders","within_days":3,"Within_Days":300}}`,
		"kelvin sign folds":   `{"not_exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":1,"VALUE":2}]}}`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(in)); !errors.Is(err, ErrInvalidSegment) {
				t.Fatalf("Parse accepted a case-variant key: err = %v", err)
			}
		})
	}
}
