package api

import (
	"slices"
	"strings"
)

// ResolvedSchema returns one component schema from the OpenAPI document with every $ref inlined,
// so a consumer that cannot resolve references, an MCP tool's outputSchema among them, gets a
// self-contained JSON Schema. The drop representation is the one the MCP server publishes, and it
// comes from here rather than from a second definition, so a change to the representation changes
// both. A name that is not a component panics: it is a programming error, caught by the first test.
//
// Two components refer to each other: Drop.currentDeploy is a Deploy and Deploy.drop is a Drop. A
// fully inlined schema would be infinite, so the cycle is cut at the property that closes it: a
// property whose schema names a component already being inlined above it is left out, and out of
// required with it. Under a Drop, the current deploy has no drop, which the API never fills there
// anyway; under a Deploy, the drop has no currentDeploy.
func ResolvedSchema(name string) map[string]any {
	// The schemas do not depend on the session cookie's name, which only the security scheme uses.
	schemas := components("session")["schemas"].(object)
	s, ok := schemas[name]
	if !ok {
		panic("api: no component schema named " + name)
	}
	out, cyclic := inline(s, schemas, []string{name})
	if cyclic {
		panic("api: component schema " + name + " refers to itself outside a property")
	}
	return out.(map[string]any)
}

const schemaRefPrefix = "#/components/schemas/"

// inline copies v with every $ref replaced by the component it names. inlining is the stack of
// component names being inlined around v. cyclic reports that v names one of them, which the
// nearest enclosing properties map answers by dropping that property.
func inline(v any, schemas object, inlining []string) (out any, cyclic bool) {
	switch x := v.(type) {
	case object:
		if ref, ok := x["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, schemaRefPrefix)
			if slices.Contains(inlining, name) {
				return nil, true
			}
			target, ok := schemas[name]
			if !ok {
				panic("api: $ref to unknown component schema " + name)
			}
			return inline(target, schemas, append(slices.Clip(inlining), name))
		}
		o := make(map[string]any, len(x))
		var dropped []string
		for k, val := range x {
			if k == "properties" {
				props, ok := val.(object)
				if !ok {
					panic("api: properties is not an object")
				}
				kept := make(map[string]any, len(props))
				for pk, pv := range props {
					pout, pcyclic := inline(pv, schemas, inlining)
					if pcyclic {
						dropped = append(dropped, pk)
						continue
					}
					kept[pk] = pout
				}
				o[k] = kept
				continue
			}
			vout, vcyclic := inline(val, schemas, inlining)
			if vcyclic {
				return nil, true
			}
			o[k] = vout
		}
		if req, ok := o["required"].([]string); ok && len(dropped) > 0 {
			o["required"] = slices.DeleteFunc(slices.Clone(req), func(r string) bool { return slices.Contains(dropped, r) })
		}
		return o, false
	case []object:
		return inlineAll(x, schemas, inlining)
	case []any:
		return inlineAll(x, schemas, inlining)
	default:
		return v, false
	}
}

func inlineAll[T any](xs []T, schemas object, inlining []string) (any, bool) {
	out := make([]any, len(xs))
	for i := range xs {
		v, cyclic := inline(xs[i], schemas, inlining)
		if cyclic {
			return nil, true
		}
		out[i] = v
	}
	return out, false
}
