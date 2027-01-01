package httpkind

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/fill"
)

func isViewer(name string) bool { return strings.HasPrefix(name, "viewer_") }

// Scan holds every {{name}} of a call to its declared parameters: the path's placeholders, each a
// whole segment that takes any parameter, and those of its query and body under the filler's rules.
// A visitor parameter that is a list fills a query or a body value, never a path segment.
func Scan(def connector.HTTPDef, params []connector.Param) (fill.Uses, error) {
	path, err := ParseCallPath(def.Path)
	if err != nil {
		return fill.Uses{}, fmt.Errorf("path %s: %v", def.Path, err)
	}
	declared := map[string]bool{}
	for _, p := range params {
		declared[p.Name] = true
	}
	var uses fill.Uses
	add := func(list *[]string, name string) {
		if !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}
	for _, name := range path.Placeholders() {
		switch {
		case isViewer(name):
			if !slices.Contains(connector.ViewerParamNames(), name) {
				return fill.Uses{}, fmt.Errorf("path %s uses {{%s}}, which this server does not fill; the visitor parameters are %s",
					def.Path, name, strings.Join(connector.ViewerParamNames(), ", "))
			}
			if connector.ViewerParamIsList(name) {
				return fill.Uses{}, fmt.Errorf("path %s uses {{%s}}, which is a list: a list fills a query or a body value, not a path segment", def.Path, name)
			}
			add(&uses.Viewer, name)
		case !declared[name]:
			return fill.Uses{}, fmt.Errorf("path %s uses {{%s}}, which is not a declared parameter", def.Path, name)
		default:
			add(&uses.Whole, name)
		}
	}
	if err := listsInQuery(def.Query); err != nil {
		return fill.Uses{}, err
	}
	// In a fixed order, so the same file is refused with the same words every time.
	for _, part := range []struct {
		what string
		raw  json.RawMessage
	}{{"query", def.Query}, {"body", def.Body}} {
		what, raw := part.what, part.raw
		if raw == nil {
			continue
		}
		u, err := fill.Scan(raw, params, what)
		if err != nil {
			return fill.Uses{}, fmt.Errorf("%s: %v", what, err)
		}
		for _, n := range u.Whole {
			add(&uses.Whole, n)
		}
		for _, n := range u.InText {
			add(&uses.InText, n)
		}
		for _, n := range u.Viewer {
			add(&uses.Viewer, n)
		}
	}
	for _, p := range params {
		if !slices.Contains(uses.Whole, p.Name) && !slices.Contains(uses.InText, p.Name) {
			uses.Unused = append(uses.Unused, p.Name)
		}
	}
	sort.Strings(uses.Whole)
	sort.Strings(uses.InText)
	sort.Strings(uses.Viewer)
	sort.Strings(uses.Unused)
	return uses, nil
}

// listsInQuery refuses a list-valued visitor parameter inside a list of a query value: a query
// value is one value or one flat list, and a list in a list has no way to be sent.
func listsInQuery(query json.RawMessage) error {
	if query == nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(query, &m); err != nil {
		return nil // fill.Scan says what is wrong with it
	}
	for name, v := range m {
		items, _ := v.([]any)
		for _, item := range items {
			s, _ := item.(string)
			if m := placeholderSeg.FindStringSubmatch(s); m != nil && connector.ViewerParamIsList(m[1]) {
				return fmt.Errorf("query value %s holds {{%s}}, which is a list, inside a list: give it as the whole value", name, m[1])
			}
		}
	}
	return nil
}

// emptyListsInQuery refuses to send a call whose query value is a list-valued parameter with
// nothing in it: the parameter would be left out, and an API that filters by it would answer with
// everyone's rows.
func emptyListsInQuery(query json.RawMessage, values map[string]any) error {
	if query == nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(query, &m); err != nil {
		return nil
	}
	for _, v := range m {
		s, _ := v.(string)
		match := placeholderSeg.FindStringSubmatch(s)
		if match == nil {
			continue
		}
		if list, ok := values[match[1]].([]string); ok && len(list) == 0 {
			return &connector.ParamError{Name: match[1], Msg: "is an empty list, and a query parameter cannot be sent as one: the call is not made"}
		}
	}
	return nil
}

// canon is a mapping in canonical JSON, keys sorted and numbers as written; nil stays nil.
func canon(raw json.RawMessage, what string) json.RawMessage {
	if raw == nil {
		return nil
	}
	if root, err := fill.Decode(raw, what); err == nil {
		if b, err := json.Marshal(root); err == nil {
			return b
		}
	}
	return raw
}

// Hash keys a call's approval: the source, the method, the path, the query and body in canonical
// form, what narrows the answer, and the declared parameters, each length-prefixed so no two inputs
// share a boundary. Changing any of them makes another call.
func Hash(sourceID string, def connector.HTTPDef, params []connector.Param) string {
	sorted := append([]connector.Param(nil), params...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	ps, _ := json.Marshal(sorted)
	fields := []byte("[]")
	if len(def.Fields) > 0 {
		fields, _ = json.Marshal(def.Fields)
	}
	h := sha256.New()
	for _, part := range [][]byte{[]byte("http"), []byte(sourceID), []byte(def.Method), []byte(def.Path), canon(def.Query, "query"), canon(def.Body, "body"),
		[]byte(def.Pick), fields, ps} {
		h.Write([]byte(strconv.Itoa(len(part)) + ":"))
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Request is a call with its placeholders filled: ready to send under its source's base address. Path
// is escaped; Body is nil for a call that sends none.
type Request struct {
	Method string
	Path   string
	Query  url.Values
	Body   []byte
}

// FillRequest replaces every placeholder of a call with its value. A value for a path segment is
// escaped as one segment, and refused when it is empty, a dot segment, or holds a slash or a
// backslash: some APIs decode an escaped slash and then read the path again, which would carry the
// call outside what its grant admits.
func FillRequest(def connector.HTTPDef, params []connector.Param, values map[string]any) (Request, error) {
	path, err := ParseCallPath(def.Path)
	if err != nil {
		return Request{}, err
	}
	declared := map[string]connector.Param{}
	for _, p := range params {
		declared[p.Name] = p
	}
	req := Request{Method: def.Method, Query: url.Values{}}
	var b strings.Builder
	if len(path.segs) == 0 {
		b.WriteString("/")
	}
	for _, s := range path.segs {
		b.WriteString("/")
		if s.param == "" {
			b.WriteString(s.lit)
			continue
		}
		val, ok := values[s.param]
		if !ok || val == nil {
			return Request{}, fmt.Errorf("no value for {{%s}}", s.param)
		}
		// The rules Scan held the call to at publish are held here too, for themselves.
		p, isDeclared := declared[s.param]
		switch {
		case isDeclared:
			if !fill.Typed(p, val) {
				return Request{}, fmt.Errorf("the value for {{%s}} is not of its type, %s", s.param, p.Type)
			}
		case !isViewer(s.param):
			return Request{}, fmt.Errorf("{{%s}} is not a declared parameter", s.param)
		}
		var text string
		switch x := val.(type) {
		case string, int64, float64, bool, time.Time:
			text = fill.Text(x)
		default:
			return Request{}, &connector.ParamError{Name: s.param, Msg: "is not one value, and a path segment takes one"}
		}
		switch {
		case text == "":
			return Request{}, &connector.ParamError{Name: s.param, Msg: "is empty, and it fills a path segment"}
		case text == "." || text == "..":
			return Request{}, &connector.ParamError{Name: s.param, Msg: "may not be . or .. where it fills a path segment"}
		case strings.ContainsAny(text, `/\`):
			return Request{}, &connector.ParamError{Name: s.param, Msg: `may not hold / or \ where it fills a path segment`}
		}
		if why := danger(text); why != "" {
			return Request{}, &connector.ParamError{Name: s.param, Msg: "cannot fill a path segment: " + why}
		}
		b.WriteString(url.PathEscape(text))
		if b.Len() > MaxAddressBytes {
			return Request{}, &connector.ParamError{Name: s.param, Msg: tooLong}
		}
	}
	req.Path = b.String()
	size := len(req.Path)
	if size > MaxAddressBytes {
		// Long as it was written, with no value of a visitor's in it.
		return Request{}, errors.New("the call's path is longer than 16 KiB")
	}
	if def.Query != nil {
		if err := emptyListsInQuery(def.Query, values); err != nil {
			return Request{}, err
		}
		filled, err := fill.Fill(def.Query, params, values, "query")
		if err != nil {
			return Request{}, err
		}
		root, err := fill.Decode(filled, "query")
		if err != nil {
			return Request{}, err
		}
		m, _ := root.(map[string]any)
		for name, v := range m {
			switch x := v.(type) {
			case nil:
			case []any:
				for _, item := range x {
					if item == nil {
						continue
					}
					text, err := queryText(item)
					if err != nil {
						return Request{}, fmt.Errorf("query value %s: %v", name, err)
					}
					if size += len(url.QueryEscape(name)) + len(url.QueryEscape(text)) + 2; size > MaxAddressBytes {
						return Request{}, &connector.ParamError{Name: name, Msg: tooLong}
					}
					req.Query.Add(name, text)
				}
			default:
				text, err := queryText(x)
				if err != nil {
					return Request{}, fmt.Errorf("query value %s: %v", name, err)
				}
				if size += len(url.QueryEscape(name)) + len(url.QueryEscape(text)) + 2; size > MaxAddressBytes {
					return Request{}, &connector.ParamError{Name: name, Msg: tooLong}
				}
				req.Query.Add(name, text)
			}
		}
	}
	if def.Body != nil {
		filled, err := fill.Fill(def.Body, params, values, "body")
		if err != nil {
			return Request{}, err
		}
		req.Body = filled
	}
	return req, nil
}

// MaxAddressBytes is the most a call's path and query string may come to once filled: a name sent
// once for each item of a list, or a placeholder used many times in a path, is held to what a
// server takes as an address.
const MaxAddressBytes = 16 << 10

const tooLong = "makes the call's path and query string longer than 16 KiB"

// queryText is a filled query value as the URL carries it. Only one value has such a form.
func queryText(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case json.Number:
		return x.String(), nil
	case bool:
		return strconv.FormatBool(x), nil
	}
	return "", errors.New("is not one value, and the URL carries one value or one flat list")
}
