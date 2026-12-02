package segment

import "sort"

// JSONSchema returns the DSL as a JSON Schema (draft 2020-12) for the Phase 4
// LLM tool definition. It is generated from the allowlist table, so adding a
// field or relation there changes the schema too. It is a hint to the model,
// not the authority: it cannot express the depth and node limits or which
// operator belongs to which field, so Parse and Validate still decide.
func JSONSchema() map[string]any {
	node := map[string]any{"$ref": "#/$defs/node"}
	items := func(max int) map[string]any {
		return map[string]any{"type": "array", "minItems": 1, "maxItems": max, "items": node}
	}

	fieldNames := sortedKeys(userFields)
	relNames := sortedKeys(relations)
	relFieldSet := map[string]struct{}{}
	opSet := map[string]struct{}{}
	for _, f := range userFields {
		for _, o := range f.Ops {
			opSet[o] = struct{}{}
		}
	}
	for _, r := range relations {
		for name, f := range r.Fields {
			relFieldSet[name] = struct{}{}
			for _, o := range f.Ops {
				opSet[o] = struct{}{}
			}
		}
	}
	ops := sortedKeys(opSet)

	value := map[string]any{"oneOf": []any{
		map[string]any{"type": "string", "maxLength": MaxStringRunes},
		map[string]any{"type": "number", "minimum": -MaxNumber, "maximum": MaxNumber},
		map[string]any{"type": "array", "minItems": 1, "maxItems": MaxInValues,
			"items": map[string]any{"type": "string", "maxLength": MaxStringRunes}},
	}}

	nodeDef := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"description":          "Exactly one of: and, or, not, a condition (field+op+value), exists, not_exists.",
		"properties": map[string]any{
			"and":        items(MaxNodes),
			"or":         items(MaxNodes),
			"not":        node,
			"field":      map[string]any{"type": "string", "enum": stringsToAny(fieldNames)},
			"op":         map[string]any{"type": "string", "enum": stringsToAny(ops)},
			"value":      value,
			"exists":     map[string]any{"$ref": "#/$defs/relation"},
			"not_exists": map[string]any{"$ref": "#/$defs/relation"},
		},
	}
	relationDef := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"relation", "within_days"},
		"description":          "True when the user has a matching row in the last within_days days.",
		"properties": map[string]any{
			"relation":    map[string]any{"type": "string", "enum": stringsToAny(relNames)},
			"within_days": map[string]any{"type": "integer", "minimum": 1, "maximum": MaxWithinDays},
			"where": map[string]any{"type": "array", "maxItems": MaxWhere,
				"items": map[string]any{"$ref": "#/$defs/cond"}},
		},
	}
	condDef := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"field", "op", "value"},
		"properties": map[string]any{
			"field": map[string]any{"type": "string", "enum": stringsToAny(sortedKeys(relFieldSet))},
			"op":    map[string]any{"type": "string", "enum": stringsToAny(ops)},
			"value": value,
		},
	}

	// The root is the node schema itself (a tool input schema must be an
	// object); nested nodes reference the same definition through $defs.
	root := map[string]any{}
	for k, v := range nodeDef {
		root[k] = v
	}
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	root["$defs"] = map[string]any{
		"node":     nodeDef,
		"relation": relationDef,
		"cond":     condDef,
	}
	return root
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func stringsToAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}
