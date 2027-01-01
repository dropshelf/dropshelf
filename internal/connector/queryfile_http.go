package connector

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// HTTPDef is a call: one request under its source's base address. Query and Body are the file's
// mappings as canonical JSON, keys sorted; nil when the file has none. Pick and Fields narrow the
// answer: Pick is a dotted path into it, and Fields the keys kept of what is found there.
type HTTPDef struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Query  json.RawMessage `json:"query,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	Pick   string          `json:"pick,omitempty"`
	Fields []string        `json:"fields,omitempty"`
}

// The two methods a call may use. A POST is sent only where a grant says posting there reads.
const (
	MethodGet  = "GET"
	MethodPost = "POST"
)

// callKeys are the keys only a call takes, as the file wrote them. fields is shared with a
// collection query, so it is not here.
func (q queryYAML) callKeys() []string {
	var keys []string
	add := func(on bool, name string) {
		if on {
			keys = append(keys, name)
		}
	}
	add(present(&q.Method), "method")
	add(present(&q.Query), "query")
	add(present(&q.Body), "body")
	add(present(&q.Pick), "pick")
	return keys
}

// call reads a call's own keys.
func (q queryYAML) call() (*HTTPDef, error) {
	path, ok := text(&q.Path)
	if !ok || path == "" {
		return nil, errors.New("path is a path under the source's base address, such as /items")
	}
	d := &HTTPDef{Method: MethodGet, Path: path}
	if present(&q.Method) {
		switch m, _ := text(&q.Method); m {
		case MethodGet, MethodPost:
			d.Method = m
		default:
			return nil, fmt.Errorf("method is GET or POST, not %s", m)
		}
	}
	if present(&q.Query) && !nullNode(&q.Query) {
		if q.Query.Kind != yaml.MappingNode {
			return nil, errors.New("query must be a mapping of names to values")
		}
		v, err := mappingJSON(&q.Query, "query")
		if err != nil {
			return nil, err
		}
		var m map[string]any
		if err := json.Unmarshal(v, &m); err != nil {
			return nil, err
		}
		for name, val := range m {
			if !queryValue(val) {
				return nil, fmt.Errorf("query value %s must be a scalar or a list of scalars", name)
			}
			if emptyValue(val) {
				return nil, fmt.Errorf("query value %s may not be empty (null): leave the name out, or give it a value", name)
			}
		}
		d.Query = v
	}
	if present(&q.Body) && !nullNode(&q.Body) {
		if d.Method != MethodPost {
			return nil, errors.New("a body is sent with POST; this call is a GET")
		}
		if q.Body.Kind != yaml.MappingNode {
			return nil, errors.New("body must be a mapping")
		}
		v, err := mappingJSON(&q.Body, "body")
		if err != nil {
			return nil, err
		}
		d.Body = v
	}
	if present(&q.Pick) {
		pick, ok := text(&q.Pick)
		if !ok || strings.TrimSpace(pick) == "" {
			return nil, errors.New("pick is keys and list indexes joined by dots, such as data.items")
		}
		d.Pick = strings.TrimSpace(pick)
	}
	if present(&q.Fields) && !nullNode(&q.Fields) {
		if q.Fields.Kind != yaml.SequenceNode {
			return nil, errors.New("fields must be a list of keys")
		}
		for _, n := range q.Fields.Content {
			if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" || n.Value == "" || n.Anchor != "" {
				return nil, errors.New("fields must be a list of keys, each a string")
			}
			d.Fields = append(d.Fields, n.Value)
		}
	}
	return d, nil
}

// mappingJSON is a mapping of the file as canonical JSON, held to the limits a tool call's args
// are held to. what names it in an error.
func mappingJSON(n *yaml.Node, what string) (json.RawMessage, error) {
	b, err := argsJSON(n)
	if err != nil {
		// argsJSON speaks of args; a call's mappings are named as the file names them.
		msg := strings.ReplaceAll(strings.ReplaceAll(err.Error(), "in args", "in "+what), "args may nest", what+" may nest")
		return nil, fmt.Errorf("%s: %s", what, strings.TrimPrefix(msg, "are "))
	}
	return b, nil
}

// text is a key's value when it is one string; ok is false for a null, a list or a mapping.
func text(n *yaml.Node) (string, bool) {
	if n.Kind != yaml.ScalarNode || nullNode(n) {
		return "", false
	}
	return n.Value, true
}

// emptyValue is a query value that is null, or a list with a null in it.
func emptyValue(v any) bool {
	if v == nil {
		return true
	}
	if list, ok := v.([]any); ok {
		for _, item := range list {
			if item == nil {
				return true
			}
		}
	}
	return false
}

// queryValue is whether a query value is one the URL can carry: a scalar, or a list of scalars.
func queryValue(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		return false
	case []any:
		for _, item := range x {
			switch item.(type) {
			case map[string]any, []any:
				return false
			}
		}
	}
	return true
}

// MaxFields is the most keys a call's fields may name. The list is matched against every item of
// an answer.
const MaxFields = 200

// CheckCall holds a call to what a call may be, wherever it came from: a queries file, or a member
// trying one. The method is GET or POST; a body goes with POST; a query is a mapping of names to
// one value or one flat list, none of them empty; a body is a mapping; neither is larger than a
// tool call's args may be.
func CheckCall(d HTTPDef) error {
	if d.Method != MethodGet && d.Method != MethodPost {
		return fmt.Errorf("method is GET or POST, not %s", d.Method)
	}
	if d.Body != nil && d.Method != MethodPost {
		return errors.New("a body is sent with POST; this call is a GET")
	}
	if len(d.Fields) > MaxFields {
		return fmt.Errorf("fields names %d keys; a call keeps at most %d", len(d.Fields), MaxFields)
	}
	for what, raw := range map[string]json.RawMessage{"query": d.Query, "body": d.Body} {
		if raw == nil {
			continue
		}
		if len(raw) > MaxArgsBytes {
			return fmt.Errorf("%s is %d bytes as JSON; it may be at most 64 KiB", what, len(raw))
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil || m == nil {
			return fmt.Errorf("%s must be a mapping", what)
		}
		if what != "query" {
			continue
		}
		for name, val := range m {
			if !queryValue(val) {
				return fmt.Errorf("query value %s must be a scalar or a list of scalars", name)
			}
			if emptyValue(val) {
				return fmt.Errorf("query value %s may not be empty (null): leave the name out, or give it a value", name)
			}
		}
	}
	return nil
}
