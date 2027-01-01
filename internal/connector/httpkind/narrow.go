package httpkind

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// CheckPick holds a pick to its shape: keys and list indexes, joined by dots. The empty pick is the
// whole answer.
func CheckPick(path string) error {
	if path == "" {
		return nil
	}
	for _, step := range strings.Split(path, ".") {
		if step == "" || strings.ContainsAny(step, " \t{}") {
			return errors.New("pick is keys and list indexes joined by dots, such as data.items or results.0")
		}
	}
	return nil
}

// Pick follows a dotted path of keys and list indexes into an answer and returns what is there.
func Pick(v any, path string) (any, error) {
	if path == "" {
		return v, nil
	}
	at := ""
	for _, step := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			next, ok := x[step]
			if !ok {
				return nil, fmt.Errorf("pick: the answer has no key %q%s", step, under(at))
			}
			v = next
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(x) {
				return nil, fmt.Errorf("pick: %q is not an index of the list of %d%s", step, len(x), under(at))
			}
			v = x[i]
		default:
			return nil, fmt.Errorf("pick: there is nothing to look for %q in%s", step, under(at))
		}
		if at != "" {
			at += "."
		}
		at += step
	}
	return v, nil
}

func under(at string) string {
	if at == "" {
		return ""
	}
	return " under " + at
}

// Keep keeps only the named keys of an object, or of each object in a list. Anything else is
// returned as it is, and so is everything when no keys are named.
func Keep(v any, fields []string) any {
	if len(fields) == 0 {
		return v
	}
	// One object is walked by its own keys, so keeping costs what is kept: a long list of keys
	// over many small objects allocates nothing for the keys they do not have.
	want := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		want[f] = struct{}{}
	}
	one := func(m map[string]any) map[string]any {
		out := make(map[string]any, min(len(m), len(want)))
		for k, val := range m {
			if _, ok := want[k]; ok {
				out[k] = val
			}
		}
		return out
	}
	switch x := v.(type) {
	case map[string]any:
		return one(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			if m, ok := item.(map[string]any); ok {
				out[i] = one(m)
			} else {
				out[i] = item
			}
		}
		return out
	}
	return v
}
