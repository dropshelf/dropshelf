package connector

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"
)

// ParamError is a parameter a request got wrong; its detail names the parameter (design section 9).
type ParamError struct{ Name, Msg string }

func (e *ParamError) Error() string { return fmt.Sprintf("parameter %s: %s", e.Name, e.Msg) }

// ParseArgs reads a request's query string against p's declared parameters and returns the values
// in bind order, viewer parameters left nil for FillViewer. A parameter the query does not declare,
// a viewer parameter, or a key given twice is an error.
func ParseArgs(p Prepared, q url.Values, now time.Time) ([]any, error) {
	byName := map[string]Param{}
	for _, d := range p.Params {
		byName[d.Name] = d
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if isViewerParam(k) {
			return nil, &ParamError{Name: k, Msg: "is filled by dropshelf from the visitor and cannot be passed"}
		}
		if _, ok := byName[k]; !ok {
			return nil, &ParamError{Name: k, Msg: "is not a parameter of this query"}
		}
		if len(q[k]) > 1 {
			return nil, &ParamError{Name: k, Msg: "is given more than once"}
		}
	}
	values, err := paramValues(p.Params, q, now)
	if err != nil {
		return nil, err
	}
	args := make([]any, len(p.Binds))
	for i, name := range p.Binds {
		if !isViewerParam(name) {
			args[i] = values[name]
		}
	}
	return args, nil
}

// parseValue is one parameter's text as the value bound for it: dates as YYYY-MM-DD text, timestamps
// as UTC times, today and now in UTC.
func parseValue(d Param, text string, now time.Time) (any, *ParamError) {
	bad := func(msg string) (any, *ParamError) { return nil, &ParamError{Name: d.Name, Msg: msg} }
	switch d.Type {
	case ParamString:
		if utf8.RuneCountInString(text) > MaxStringParam {
			return bad(fmt.Sprintf("is longer than %d characters", MaxStringParam))
		}
		return text, nil
	case ParamInt:
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return bad("is not a whole number")
		}
		return n, nil
	case ParamNumber:
		f, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return bad("is not a number")
		}
		return f, nil
	case ParamBool:
		switch text {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return bad("is true or false")
	case ParamDate:
		if text == "today" {
			return now.UTC().Format("2006-01-02"), nil
		}
		t, err := time.Parse("2006-01-02", text)
		if err != nil {
			return bad("is not a date as YYYY-MM-DD")
		}
		return t.Format("2006-01-02"), nil
	case ParamTimestamp:
		if text == "now" {
			return now.UTC(), nil
		}
		t, err := time.Parse(time.RFC3339, text)
		if err != nil {
			return bad("is not a timestamp as RFC 3339, such as 2026-10-26T10:00:00Z")
		}
		return t.UTC(), nil
	case ParamEnum:
		for _, v := range d.Values {
			if v == text {
				return text, nil
			}
		}
		return bad("is not one of its values")
	}
	return bad("has an unknown type")
}

// FillViewer puts the visitor into the viewer slots ParseArgs left nil, each as its registered
// parameter answers it (extend.go).
func FillViewer(p Prepared, args []any, v Viewer, style BindStyle) []any {
	out := append([]any(nil), args...)
	for i, name := range p.Binds {
		if isViewerParam(name) {
			out[i] = viewerValue(name, v, style)
		}
	}
	return out
}

// ParseValues reads a request's query string against declared parameters and returns each one's
// value by name, defaults filled in. A parameter that is not declared, one in the visitor's
// namespace, or a key given twice is a *ParamError, as in ParseArgs.
func ParseValues(params []Param, q url.Values, now time.Time) (map[string]any, error) {
	byName := map[string]bool{}
	for _, d := range params {
		byName[d.Name] = true
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if isViewerParam(k) {
			return nil, &ParamError{Name: k, Msg: "is filled by dropshelf from the visitor and cannot be passed"}
		}
		if !byName[k] {
			return nil, &ParamError{Name: k, Msg: "is not a parameter of this query"}
		}
		if len(q[k]) > 1 {
			return nil, &ParamError{Name: k, Msg: "is given more than once"}
		}
	}
	return paramValues(params, q, now)
}

// paramValues is each declared parameter's value: the request's, else its default, else an error.
func paramValues(params []Param, q url.Values, now time.Time) (map[string]any, error) {
	values := map[string]any{}
	for _, d := range params {
		raw, given := q[d.Name]
		var text string
		switch {
		case given:
			text = raw[0]
		case d.Default != nil:
			text = *d.Default
		default:
			return nil, &ParamError{Name: d.Name, Msg: "is required"}
		}
		v, err := parseValue(d, text, now)
		if err != nil {
			return nil, err
		}
		values[d.Name] = v
	}
	return values, nil
}

// ViewerValue is one visitor parameter's value: a string, or a list of strings for a list
// parameter. A name nothing fills is nil.
func ViewerValue(name string, v Viewer) any { return viewerValue(name, v, BindNumbered) }
