package mcpserver

import "slices"

// portable returns a copy of schema with every type union, a type keyword whose value is a list,
// spelled as an anyOf of single types instead. The two say the same thing, but a client that maps a
// tool's schema onto a dialect with one type per schema, such as the OpenAPI subset Gemini's
// function declarations take, rejects the list or drops the constraint, and the MCP Inspector warns
// about it. The API's OpenAPI document keeps its unions: OpenAPI 3.1 readers take them, and the
// rewrite is the MCP server's concern alone.
//
// A keyword that constrains one type only, format on a string among them, moves into that type's
// branch, so the constraint still holds where it applied. Everything else stays beside the anyOf.
func portable(schema map[string]any) map[string]any {
	return portableValue(schema).(map[string]any)
}

// The keywords whose value is a map of subschemas. Every other keyword that holds a subschema holds
// one schema or a list of them, which portableValue walks as it finds them.
var subschemaMaps = []string{"properties", "patternProperties", "dependentSchemas", "dependencies", "$defs", "definitions"}

var subschemaKeywords = []string{"allOf", "anyOf", "oneOf", "prefixItems", "items", "contains", "not", "propertyNames",
	"if", "then", "else", "additionalProperties", "unevaluatedProperties", "additionalItems", "unevaluatedItems", "contentSchema"}

// The keywords that constrain one type only, by the type they constrain.
var typeKeywords = map[string][]string{
	"string":  {"minLength", "maxLength", "pattern", "format", "contentMediaType", "contentEncoding", "contentSchema"},
	"number":  {"multipleOf", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum"},
	"integer": {"multipleOf", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum"},
	"array": {"items", "prefixItems", "contains", "minContains", "maxContains", "minItems", "maxItems", "uniqueItems",
		"additionalItems", "unevaluatedItems"},
	"object": {"properties", "patternProperties", "additionalProperties", "unevaluatedProperties", "required",
		"minProperties", "maxProperties", "propertyNames", "dependentRequired", "dependentSchemas", "dependencies"},
}

// portableValue is portable for any value found where a subschema may be: a schema object, a list
// of them, or a bare boolean, which it returns as it is.
func portableValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			switch {
			case slices.Contains(subschemaMaps, k):
				children, ok := val.(map[string]any)
				if !ok {
					out[k] = val
					continue
				}
				kept := make(map[string]any, len(children))
				for name, child := range children {
					kept[name] = portableValue(child)
				}
				out[k] = kept
			case slices.Contains(subschemaKeywords, k):
				out[k] = portableValue(val)
			default:
				out[k] = val
			}
		}
		if types, ok := typeList(out["type"]); ok {
			splitTypes(out, types)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = portableValue(x[i])
		}
		return out
	default:
		return v
	}
}

// typeList is the types a list-valued type keyword names. The API's schemas hold them as []string,
// and a schema that went through JSON holds them as []any.
func typeList(v any) ([]string, bool) {
	switch x := v.(type) {
	case []string:
		return x, true
	case []any:
		types := make([]string, 0, len(x))
		for _, e := range x {
			t, ok := e.(string)
			if !ok {
				return nil, false
			}
			types = append(types, t)
		}
		return types, true
	default:
		return nil, false
	}
}

// splitTypes rewrites schema's type union in place: one type becomes that type, and more become an
// anyOf with one branch per type, each carrying the keywords that constrain its type. A schema that
// has an anyOf already keeps it, and the new one joins its allOf, which requires both.
func splitTypes(schema map[string]any, types []string) {
	if len(types) == 1 {
		schema["type"] = types[0]
		return
	}
	branches := make([]any, 0, len(types))
	for _, t := range types {
		branch := map[string]any{"type": t}
		for _, k := range typeKeywords[t] {
			if v, ok := schema[k]; ok {
				branch[k] = v
			}
		}
		branches = append(branches, branch)
	}
	delete(schema, "type")
	for _, t := range types {
		for _, k := range typeKeywords[t] {
			delete(schema, k)
		}
	}
	if _, ok := schema["anyOf"]; !ok {
		schema["anyOf"] = branches
		return
	}
	all, ok := schema["allOf"].([]any)
	if !ok && schema["allOf"] != nil {
		panic("mcpserver: a schema's allOf is not a list")
	}
	schema["allOf"] = append(slices.Clone(all), map[string]any{"anyOf": branches})
}
