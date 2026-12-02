package segment

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func mustParse(t *testing.T, js string) Node {
	t.Helper()
	n, err := Parse([]byte(js))
	if err != nil {
		t.Fatalf("Parse(%.80s): %v", js, err)
	}
	return n
}

func notChain(depth int) string { // depth counts the leaf: depth 1 is a bare condition
	leaf := `{"field":"city","op":"eq","value":"a"}`
	return strings.Repeat(`{"not":`, depth-1) + leaf + strings.Repeat(`}`, depth-1)
}

func andOf(count int) string {
	parts := make([]string, count)
	for i := range parts {
		parts[i] = `{"field":"city","op":"eq","value":"a"}`
	}
	return `{"and":[` + strings.Join(parts, ",") + `]}`
}

func inList(count int) string {
	parts := make([]string, count)
	for i := range parts {
		parts[i] = fmt.Sprintf("%q", fmt.Sprintf("c%d", i))
	}
	return `{"field":"city","op":"in","value":[` + strings.Join(parts, ",") + `]}`
}

func whereOf(count int) string {
	parts := make([]string, count)
	for i := range parts {
		parts[i] = `{"field":"category","op":"eq","value":"home"}`
	}
	return `{"exists":{"relation":"cart_events","within_days":7,"where":[` + strings.Join(parts, ",") + `]}}`
}

func TestValidate_accepts(t *testing.T) {
	cases := map[string]string{
		"sample brief":       sampleRule,
		"or and not nesting": `{"or":[{"not":{"field":"city","op":"eq","value":"Ankara"}},{"and":[{"field":"language","op":"neq","value":"en"},{"field":"city","op":"in","value":["Izmir","Bursa"]}]}]}`,
		"orders total gte":   `{"exists":{"relation":"orders","within_days":90,"where":[{"field":"total","op":"gte","value":100}]}}`,
		"total zero":         `{"not_exists":{"relation":"orders","within_days":1,"where":[{"field":"total","op":"lte","value":0}]}}`,
		"category in":        `{"exists":{"relation":"cart_events","within_days":365,"where":[{"field":"category","op":"in","value":["home","toys"]},{"field":"event_type","op":"neq","value":"removed"}]}}`,
		"max depth 6":        notChain(6),
		"exactly 40 nodes":   andOf(39),
		"20 in values":       inList(20),
		"5 where entries":    whereOf(5),
		"64 rune string":     `{"field":"city","op":"eq","value":"` + strings.Repeat("ş", 64) + `"}`,
	}
	for name, js := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Validate(mustParse(t, js)); err != nil {
				t.Fatalf("Validate rejected a valid rule: %v", err)
			}
		})
	}
}

func TestValidate_rejects(t *testing.T) {
	cases := map[string]string{
		"unknown field":                 `{"field":"email","op":"eq","value":"a"}`,
		"field is SQL":                  `{"field":"city; DROP TABLE users","op":"eq","value":"a"}`,
		"field with quote":              `{"field":"city'--","op":"eq","value":"a"}`,
		"op not allowed gt":             `{"field":"city","op":"gt","value":"a"}`,
		"op like":                       `{"field":"city","op":"like","value":"%"}`,
		"op is SQL":                     `{"field":"city","op":"= 'a' OR 1=1 --","value":"a"}`,
		"relation users":                `{"exists":{"relation":"users","within_days":3}}`,
		"relation consents":             `{"exists":{"relation":"channel_consents","within_days":3}}`,
		"relation pg_user":              `{"exists":{"relation":"pg_user","within_days":3}}`,
		"relation empty":                `{"exists":{"relation":"","within_days":3}}`,
		"total at top level":            `{"field":"total","op":"gt","value":1}`,
		"city inside where":             `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"city","op":"eq","value":"a"}]}}`,
		"user_id in where":              `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"user_id","op":"eq","value":1}]}}`,
		"orders field on cart":          `{"exists":{"relation":"cart_events","within_days":3,"where":[{"field":"total","op":"gt","value":1}]}}`,
		"two kinds and+not":             `{"and":[{"field":"city","op":"eq","value":"a"}],"not":{"field":"city","op":"eq","value":"b"}}`,
		"cond plus exists":              `{"field":"city","op":"eq","value":"a","exists":{"relation":"orders","within_days":3}}`,
		"exists plus not_exists":        `{"exists":{"relation":"orders","within_days":3},"not_exists":{"relation":"orders","within_days":3}}`,
		"empty node":                    `{}`,
		"empty and":                     `{"and":[]}`,
		"empty or":                      `{"or":[]}`,
		"null not":                      `{"not":null}`,
		"null value":                    `{"field":"city","op":"eq","value":null}`,
		"missing value":                 `{"field":"city","op":"eq"}`,
		"missing op":                    `{"field":"city","value":"a"}`,
		"missing field":                 `{"op":"eq","value":"a"}`,
		"in with string":                `{"field":"city","op":"in","value":"Istanbul"}`,
		"eq with list":                  `{"field":"city","op":"eq","value":["a"]}`,
		"eq with number":                `{"field":"city","op":"eq","value":5}`,
		"eq with bool":                  `{"field":"city","op":"eq","value":true}`,
		"eq with object using DSL keys": `{"field":"city","op":"eq","value":{"and":1}}`,
		"in with number element":        `{"field":"city","op":"in","value":["a",1]}`,
		"in with nested list":           `{"field":"city","op":"in","value":[["a"]]}`,
		"in empty":                      inList(0),
		"in 21 values":                  inList(21),
		"total as string":               `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":"5"}]}}`,
		"total too large":               `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"gt","value":10000000000}]}}`,
		"total in op":                   `{"exists":{"relation":"orders","within_days":3,"where":[{"field":"total","op":"in","value":[1]}]}}`,
		"event_type outside enum":       `{"exists":{"relation":"cart_events","within_days":3,"where":[{"field":"event_type","op":"eq","value":"bought"}]}}`,
		"event_type in not allowed":     `{"exists":{"relation":"cart_events","within_days":3,"where":[{"field":"event_type","op":"in","value":["added"]}]}}`,
		"within_days 0":                 `{"exists":{"relation":"orders","within_days":0}}`,
		"within_days missing":           `{"exists":{"relation":"orders"}}`,
		"within_days -1":                `{"exists":{"relation":"orders","within_days":-1}}`,
		"within_days 366":               `{"exists":{"relation":"orders","within_days":366}}`,
		"within_days huge":              `{"exists":{"relation":"orders","within_days":4611686018427387904}}`,
		"string 65 runes":               `{"field":"city","op":"eq","value":"` + strings.Repeat("ş", 65) + `"}`,
		"string with NUL":               `{"field":"city","op":"eq","value":"a\u0000b"}`,
		"in element with NUL":           `{"field":"city","op":"in","value":["a\u0000"]}`,
		"depth 7":                       notChain(7),
		"41 nodes":                      andOf(40),
		"6 where entries":               whereOf(6),
		"where inside not_exists 6":     strings.Replace(whereOf(6), `"exists"`, `"not_exists"`, 1),
	}
	for name, js := range cases {
		t.Run(name, func(t *testing.T) {
			err := Validate(mustParse(t, js))
			if err == nil {
				t.Fatal("Validate accepted an invalid rule")
			}
			if !errors.Is(err, ErrInvalidSegment) {
				t.Fatalf("error %v does not wrap ErrInvalidSegment", err)
			}
		})
	}
}

func TestValidate_nodeCountIncludesWhereAndRelationBlocks(t *testing.T) {
	// and(1) + 8 relation blocks (8) + 5 where entries each (40) = 49 nodes.
	rel := `{"exists":{"relation":"cart_events","within_days":7,"where":[` +
		strings.TrimSuffix(strings.Repeat(`{"field":"category","op":"eq","value":"home"},`, 5), ",") + `]}}`
	js := `{"and":[` + strings.TrimSuffix(strings.Repeat(rel+",", 8), ",") + `]}`
	if err := Validate(mustParse(t, js)); err == nil {
		t.Fatal("49 nodes accepted")
	}
}

func TestValidate_collectsAllErrors(t *testing.T) {
	js := `{"and":[
	  {"field":"email","op":"eq","value":"a"},
	  {"field":"city","op":"gt","value":"a"},
	  {"exists":{"relation":"orders","within_days":0}}]}`
	err := Validate(mustParse(t, js))
	if err == nil {
		t.Fatal("want errors")
	}
	for _, path := range []string{"and[0].field", "and[1].op", "and[2].exists.within_days"} {
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error does not mention %q:\n%v", path, err)
		}
	}
}

func TestValidate_errorEchoIsBounded(t *testing.T) {
	n := Node{Cond: Cond{Field: strings.Repeat("x", 10000), Op: "eq", Value: "a"}}
	err := Validate(n)
	if err == nil {
		t.Fatal("want error")
	}
	if got := len([]rune(err.Error())); got > 300 {
		t.Fatalf("error is %d runes; untrusted names must be echoed bounded", got)
	}
}

func TestValidate_hugeTreeStopsEarly(t *testing.T) {
	// A hand-built tree (not via Parse) far beyond the limits must be rejected
	// without walking all of it into a giant error list.
	n := Node{And: make([]Node, 200000)}
	for i := range n.And {
		n.And[i] = Node{Cond: Cond{Field: "city", Op: "eq", Value: "a"}}
	}
	err := Validate(n)
	if err == nil {
		t.Fatal("want error")
	}
	if got := len(err.Error()); got > 4096 {
		t.Fatalf("error message is %d bytes for an oversized tree", got)
	}
}
