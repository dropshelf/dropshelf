// Package naming holds the rule of decision 0002 (design 2026-10-02 section 7): what dropshelf hosts
// is a drop, so a public name, a route, an operation, a schema or property, an MCP tool or resource,
// a configuration key, says drop and never "site". The exceptions are on Allowed.
package naming

import (
	"sort"
	"strings"
)

// Allowed are the public names that may say "site". None does: the upload tool that did is gone
// (design 2026-11-11 section 4.1), and the tools that replace it name no type.
var Allowed = map[string]bool{}

// unrelated are words that contain "site" and never name a drop type: the cookie attribute and the
// security vocabulary decision 0002 tells the rename to leave alone, and a person's web address.
var unrelated = []string{"samesite", "same-site", "cross-site", "website"}

// Offenders is every name that contains "site" in any case, outside the words in unrelated, and is
// not on Allowed, sorted.
func Offenders(names []string) []string {
	var out []string
	for _, n := range names {
		lower := strings.ToLower(n)
		for _, w := range unrelated {
			lower = strings.ReplaceAll(lower, w, "")
		}
		if strings.Contains(lower, "site") && !Allowed[n] {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// PropertyNames is every property name in a JSON Schema, at every depth: under properties, items
// and additionalProperties, and inside allOf, oneOf and anyOf. Enum values, descriptions and
// examples are prose or data, not names, and are not collected.
func PropertyNames(schema any) []string {
	m, ok := schema.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	if props, ok := m["properties"].(map[string]any); ok {
		for k, v := range props {
			out = append(out, k)
			out = append(out, PropertyNames(v)...)
		}
	}
	for _, k := range []string{"items", "additionalProperties"} {
		out = append(out, PropertyNames(m[k])...)
	}
	for _, k := range []string{"allOf", "oneOf", "anyOf"} {
		list, _ := m[k].([]any)
		for _, x := range list {
			out = append(out, PropertyNames(x)...)
		}
	}
	return out
}
