package segment

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"testing"
)

func schemaDoc(t *testing.T) map[string]any {
	t.Helper()
	b, err := json.Marshal(JSONSchema())
	if err != nil {
		t.Fatalf("schema does not marshal: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func sub(t *testing.T, m map[string]any, path ...string) map[string]any {
	t.Helper()
	cur := m
	for _, p := range path {
		next, ok := cur[p].(map[string]any)
		if !ok {
			t.Fatalf("schema has no object at %v (stuck at %q)", path, p)
		}
		cur = next
	}
	return cur
}

func strs(t *testing.T, v any) []string {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("want a list, got %T", v)
	}
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.(string)
	}
	sort.Strings(out)
	return out
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestJSONSchema_marshals(t *testing.T) {
	doc := schemaDoc(t)
	if doc["type"] != "object" {
		t.Fatalf("top-level type = %v, want object (tool input schemas must be objects)", doc["type"])
	}
	if doc["$schema"] == nil {
		t.Fatal("missing $schema")
	}
}

func TestJSONSchema_enumsComeFromTable(t *testing.T) {
	doc := schemaDoc(t)
	node := sub(t, doc, "$defs", "rule", "properties")
	if got, want := strs(t, sub(t, node, "field")["enum"]), keysOf(userFields); !reflect.DeepEqual(got, want) {
		t.Errorf("node field enum = %v, want %v", got, want)
	}
	rel := sub(t, doc, "$defs", "relation", "properties")
	if got, want := strs(t, sub(t, rel, "relation")["enum"]), keysOf(relations); !reflect.DeepEqual(got, want) {
		t.Errorf("relation enum = %v, want %v", got, want)
	}

	relFields := map[string]bool{}
	ops := map[string]bool{}
	for _, f := range userFields {
		for _, o := range f.Ops {
			ops[o] = true
		}
	}
	for _, r := range relations {
		for name, f := range r.Fields {
			relFields[name] = true
			for _, o := range f.Ops {
				ops[o] = true
			}
		}
	}
	cond := sub(t, doc, "$defs", "cond", "properties")
	if got, want := strs(t, sub(t, cond, "field")["enum"]), keysOf(relFields); !reflect.DeepEqual(got, want) {
		t.Errorf("cond field enum = %v, want %v", got, want)
	}
	for _, p := range []map[string]any{sub(t, cond, "op"), sub(t, node, "op")} {
		if got, want := strs(t, p["enum"]), keysOf(ops); !reflect.DeepEqual(got, want) {
			t.Errorf("op enum = %v, want %v", got, want)
		}
	}
}

func TestJSONSchema_followsTable(t *testing.T) {
	userFields["zip"] = fieldSpec{Column: "zip", Type: typeString, Ops: opsString}
	t.Cleanup(func() { delete(userFields, "zip") })
	got := strs(t, sub(t, schemaDoc(t), "$defs", "rule", "properties", "field")["enum"])
	found := false
	for _, f := range got {
		found = found || f == "zip"
	}
	if !found {
		t.Fatalf("a field added to the table is missing from the schema: %v", got)
	}
}

func TestJSONSchema_limitsAreStated(t *testing.T) {
	doc := schemaDoc(t)
	wd := sub(t, doc, "$defs", "relation", "properties", "within_days")
	if wd["minimum"] != float64(1) || wd["maximum"] != float64(MaxWithinDays) {
		t.Errorf("within_days bounds = %v..%v", wd["minimum"], wd["maximum"])
	}
	where := sub(t, doc, "$defs", "relation", "properties", "where")
	if where["maxItems"] != float64(MaxWhere) {
		t.Errorf("where maxItems = %v, want %d", where["maxItems"], MaxWhere)
	}
	and := sub(t, doc, "$defs", "rule", "properties", "and")
	if and["minItems"] != float64(1) || and["maxItems"] != float64(MaxNodes) {
		t.Errorf("and items bounds = %v..%v", and["minItems"], and["maxItems"])
	}
}

func TestJSONSchema_closedObjects(t *testing.T) {
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			if x["type"] == "object" && x["additionalProperties"] != false {
				t.Errorf("%s: object schema is not closed (additionalProperties must be false)", path)
			}
			for k, c := range x {
				walk(path+"/"+k, c)
			}
		case []any:
			for i, c := range x {
				walk(path+"/"+string(rune('0'+i)), c)
			}
		}
	}
	walk("#", schemaDoc(t))
}

func TestJSONSchema_acceptsSampleKeys(t *testing.T) {
	doc := schemaDoc(t)
	var raw map[string]any
	if err := json.Unmarshal([]byte(sampleRule), &raw); err != nil {
		t.Fatal(err)
	}
	nodeProps := sub(t, doc, "$defs", "rule", "properties")
	relProps := sub(t, doc, "$defs", "relation", "properties")
	condProps := sub(t, doc, "$defs", "cond", "properties")
	check := func(where string, obj map[string]any, props map[string]any) {
		for k := range obj {
			if _, ok := props[k]; !ok {
				t.Errorf("%s key %q is not in the schema", where, k)
			}
		}
	}
	for _, e := range raw["and"].([]any) {
		m := e.(map[string]any)
		check("node", m, nodeProps)
		for _, kind := range []string{"exists", "not_exists"} {
			if r, ok := m[kind].(map[string]any); ok {
				check(kind, r, relProps)
				ws, _ := r["where"].([]any)
				for _, w := range ws {
					check("where", w.(map[string]any), condProps)
				}
			}
		}
	}
}

func TestJSONSchema_deterministic(t *testing.T) {
	a, _ := json.Marshal(JSONSchema())
	b, _ := json.Marshal(JSONSchema())
	if !bytes.Equal(a, b) {
		t.Fatal("schema bytes differ between calls")
	}
}

// A small model read the $defs name "node" as a field and wrapped its answer
// in {"node": ...} (live, claude-haiku-5-5). The definition is called "rule".
func TestJSONSchema_definitionIsNamedRule(t *testing.T) {
	doc := schemaDoc(t)
	defs := sub(t, doc, "$defs")
	if _, ok := defs["rule"]; !ok {
		t.Fatalf("$defs has no %q entry: %v", "rule", defs)
	}
	if _, ok := defs["node"]; ok {
		t.Fatal(`$defs must not contain "node": models read it as a wrapper key`)
	}
	if b, _ := json.Marshal(doc); bytes.Contains(b, []byte(`"#/$defs/node"`)) {
		t.Fatal(`a $ref still points at "#/$defs/node"`)
	}
}
