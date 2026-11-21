package mcpkind

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// MaxArgsBytes is the most a call's args may take, encoded.
const MaxArgsBytes = connector.MaxArgsBytes

// MaxFilledBytes is the most a call's args may take once its placeholders are filled. A number
// written out in full can be hundreds of characters, so filling can grow args well past what was
// declared.
const MaxFilledBytes = 4 * MaxArgsBytes

// inText reports whether a parameter of this type may fill a placeholder inside longer text. It is
// a list of the types whose values cannot leave their place, never a list of the ones that can: a
// type added later is refused until someone decides it is safe.
func inText(t connector.ParamType) bool {
	switch t {
	case connector.ParamEnum, connector.ParamInt, connector.ParamNumber, connector.ParamBool, connector.ParamDate, connector.ParamTimestamp:
		return true
	}
	return false
}

// typed reports whether v is a value of the type p declares, as the request parser produces it.
func typed(p connector.Param, v any) bool {
	switch p.Type {
	case connector.ParamString:
		_, ok := v.(string)
		return ok
	case connector.ParamEnum:
		s, ok := v.(string)
		return ok && slices.Contains(p.Values, s)
	case connector.ParamInt:
		_, ok := v.(int64)
		return ok
	case connector.ParamNumber:
		_, ok := v.(float64)
		return ok
	case connector.ParamBool:
		_, ok := v.(bool)
		return ok
	case connector.ParamDate:
		s, ok := v.(string)
		if !ok {
			return false
		}
		_, err := time.Parse("2006-01-02", s)
		return err == nil
	case connector.ParamTimestamp:
		_, ok := v.(time.Time)
		return ok
	}
	return false
}

// placeholder is {{name}}, exactly: no spaces, and a name as the queries file declares one.
var placeholder = regexp.MustCompile(`\{\{([a-z_][a-z0-9_]{0,63})\}\}`)

// Uses are the parameters a call's args name, by where each is used, each list sorted. Unused are
// declared parameters the args never name.
type Uses struct{ Whole, InText, Viewer, Unused []string }

func isViewer(name string) bool { return strings.HasPrefix(name, "viewer_") }

// Scan finds every {{name}} in the string values of args and holds it to the declared parameters.
// A string that is exactly one placeholder is a whole value and takes any parameter. A placeholder
// inside longer text takes only a parameter whose values cannot leave their place: an enum, a
// number, a bool, a date or a timestamp. A free string there is refused, because nothing dropshelf
// knows about the tool's language could keep a visitor's value inside its quotes. A visitor
// parameter is a whole value only.
func Scan(args json.RawMessage, params []connector.Param) (Uses, error) {
	if len(args) > MaxArgsBytes {
		return Uses{}, fmt.Errorf("args are %d bytes; they may be at most 64 KiB", len(args))
	}
	root, err := decode(args)
	if err != nil {
		return Uses{}, err
	}
	if _, ok := root.(map[string]any); !ok {
		return Uses{}, errors.New("args must be an object")
	}
	declared := map[string]connector.Param{}
	for _, p := range params {
		declared[p.Name] = p
	}
	served := map[string]bool{}
	for _, n := range connector.ViewerParamNames() {
		served[n] = true
	}
	whole, textUse, viewer := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var walk func(v any) error
	walk = func(v any) error {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				if strings.Contains(k, "{{") {
					return fmt.Errorf("key %q has a placeholder; a placeholder goes in a value, never a key", k)
				}
				if err := walk(c); err != nil {
					return err
				}
			}
		case []any:
			for _, c := range x {
				if err := walk(c); err != nil {
					return err
				}
			}
		case string:
			found := placeholder.FindAllStringSubmatch(x, -1)
			if strings.Count(x, "{{") != len(found) {
				return fmt.Errorf("%q has {{ that is not a placeholder; a placeholder is {{name}} with no spaces", clip(x))
			}
			isWhole := len(found) == 1 && found[0][0] == x
			for _, m := range found {
				name := m[1]
				if isViewer(name) {
					if !served[name] {
						return fmt.Errorf("{{%s}} is not a visitor parameter this server fills", name)
					}
					if !isWhole {
						return fmt.Errorf("{{%s}} is a visitor parameter; use it as a whole value, not inside text", name)
					}
					viewer[name] = true
					continue
				}
				p, ok := declared[name]
				if !ok {
					return fmt.Errorf("{{%s}} is not a parameter this query declares", name)
				}
				if isWhole {
					whole[name] = true
					continue
				}
				if p.Type == connector.ParamString {
					return fmt.Errorf("parameter %s is a free string; use it as a whole value or make it an enum, since a free string inside text could change what the call asks for", name)
				}
				if !inText(p.Type) {
					return fmt.Errorf("parameter %s is of type %s, which cannot be used inside text; use it as a whole value", name, p.Type)
				}
				textUse[name] = true
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return Uses{}, err
	}
	u := Uses{Whole: keys(whole), InText: keys(textUse), Viewer: keys(viewer)}
	for _, p := range params {
		if !whole[p.Name] && !textUse[p.Name] {
			u.Unused = append(u.Unused, p.Name)
		}
	}
	sort.Strings(u.Unused)
	return u, nil
}

// Fill returns args with every placeholder replaced by its value. A string that is exactly {{name}}
// becomes the value with its own JSON type; inside text a placeholder becomes the value's
// characters. Each string is read once, so a value is never searched for placeholders itself.
//
// Fill holds Scan's rules itself and does not rely on Scan having approved these args with these
// parameters: a name must be declared (or be a visitor parameter, as a whole value), a value must be
// of its parameter's type, and only a pinned type goes inside text.
func Fill(args json.RawMessage, params []connector.Param, values map[string]any) (json.RawMessage, error) {
	root, err := decode(args)
	if err != nil {
		return nil, err
	}
	declared := map[string]connector.Param{}
	for _, p := range params {
		declared[p.Name] = p
	}
	var bad error
	fail := func(format string, a ...any) {
		if bad == nil {
			bad = fmt.Errorf(format, a...)
		}
	}
	// value is name's value for one use, or false after recording why it cannot be used.
	value := func(name string, whole bool) (any, bool) {
		val, ok := values[name]
		if !ok {
			fail("no value for {{%s}}", name)
			return nil, false
		}
		if isViewer(name) {
			if !whole {
				fail("{{%s}} is a visitor parameter; it is a whole value only", name)
				return nil, false
			}
			return val, true
		}
		p, ok := declared[name]
		if !ok {
			fail("{{%s}} is not a parameter this query declares", name)
			return nil, false
		}
		if !typed(p, val) {
			fail("the value for {{%s}} is not of type %s", name, p.Type)
			return nil, false
		}
		if !whole && !inText(p.Type) {
			fail("parameter %s is a free string and cannot be used inside text", name)
			return nil, false
		}
		return val, true
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, c := range x {
				x[k] = walk(c)
			}
			return x
		case []any:
			for i, c := range x {
				x[i] = walk(c)
			}
			return x
		case string:
			if m := placeholder.FindStringSubmatch(x); m != nil && m[0] == x {
				val, ok := value(m[1], true)
				if !ok {
					return x
				}
				return jsonValue(val)
			}
			return placeholder.ReplaceAllStringFunc(x, func(s string) string {
				val, ok := value(placeholder.FindStringSubmatch(s)[1], false)
				if !ok {
					return s
				}
				return text(val)
			})
		}
		return v
	}
	out := walk(root)
	if bad != nil {
		return nil, bad
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxFilledBytes {
		return nil, fmt.Errorf("the filled args are too large: %d bytes, at most %d", len(b), MaxFilledBytes)
	}
	return b, nil
}

// jsonValue is a parameter's value as args carry it: a timestamp as RFC 3339 text, the rest as it is.
func jsonValue(v any) any {
	if t, ok := v.(time.Time); ok {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return v
}

// text is a pinned value's characters inside a longer string.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	}
	return fmt.Sprint(v)
}

// Hash keys a call's approval and a member's consent: the source, the tool, the args in canonical
// form and the declared parameters, each length-prefixed so no two inputs share a boundary.
func Hash(sourceID, tool string, args json.RawMessage, params []connector.Param) string {
	canon := args
	if root, err := decode(args); err == nil {
		if b, err := json.Marshal(root); err == nil {
			canon = b
		}
	}
	sorted := append([]connector.Param(nil), params...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	ps, _ := json.Marshal(sorted)
	h := sha256.New()
	for _, part := range [][]byte{[]byte("mcp"), []byte(sourceID), []byte(tool), canon, ps} {
		h.Write([]byte(strconv.Itoa(len(part)) + ":"))
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// decode reads JSON keeping numbers as they were written.
func decode(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("args are not valid JSON: %v", err)
	}
	return v, nil
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func clip(s string) string {
	if len(s) > 60 {
		return s[:60] + "..."
	}
	return s
}
