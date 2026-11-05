package connector

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/store"
)

// QueriesPath is where a drop declares its queries. _dropshelf/ is reserved, so the file is never
// served from the drop's address (design section 8.1).
const QueriesPath = "_dropshelf/queries.yaml"

// The queries file's limits (design section 8.1).
const (
	MaxQueriesPerDrop = 100
	MaxQueriesBytes   = 256 << 10
	MaxStringParam    = 1000
)

// QueryDef is one query as the file declares it. Cache zero is the source's default.
type QueryDef struct {
	Name, Source, SQL string
	// As names the grant the query runs under, kind:value, everyone or role; empty lets the deploy
	// pick (grants addendum 3).
	As     string
	Params []Param
	Cache  time.Duration
}

var (
	queryName = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,63}$`)
	paramName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,63}$`)
)

type fileYAML struct {
	Queries map[string]queryYAML `yaml:"queries"`
}

type queryYAML struct {
	Source string               `yaml:"source"`
	SQL    string               `yaml:"sql"`
	Params map[string]paramYAML `yaml:"params"`
	Cache  *string              `yaml:"cache"`
	As     *string              `yaml:"as"`
}

type paramYAML struct {
	Type    string   `yaml:"type"`
	Values  []string `yaml:"values"`
	Default *string  `yaml:"default"`
}

// ParseQueryFile reads _dropshelf/queries.yaml. Every error names the query it is about.
func ParseQueryFile(b []byte) ([]QueryDef, error) {
	if len(b) > MaxQueriesBytes {
		return nil, fmt.Errorf("%s is %d bytes; it may be at most 256 KiB", QueriesPath, len(b))
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var f fileYAML
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %v", QueriesPath, err)
	}
	if len(f.Queries) > MaxQueriesPerDrop {
		return nil, fmt.Errorf("%s declares %d queries; a drop may have at most %d", QueriesPath, len(f.Queries), MaxQueriesPerDrop)
	}
	out := make([]QueryDef, 0, len(f.Queries))
	for name, q := range f.Queries {
		d, err := q.def(name)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (q queryYAML) def(name string) (QueryDef, error) {
	fail := func(format string, args ...any) (QueryDef, error) {
		return QueryDef{}, fmt.Errorf("query %s: "+format, append([]any{name}, args...)...)
	}
	if !queryName.MatchString(name) {
		return QueryDef{}, fmt.Errorf("query %s: a name is lower-case letters, digits and _, starting with a letter or digit, at most 64 characters", name)
	}
	if q.Source == "" {
		return fail("names no source")
	}
	if q.SQL == "" {
		return fail("has no sql")
	}
	d := QueryDef{Name: name, Source: q.Source, SQL: q.SQL}
	if q.As != nil {
		as, ok := parseAs(*q.As)
		if !ok {
			return fail("as %q is not one of %s", *q.As, grantForms())
		}
		d.As = as
	}
	if q.Cache != nil {
		var c config.Duration
		if err := c.UnmarshalText([]byte(*q.Cache)); err != nil || c <= 0 {
			return fail("cache %q is not a positive duration such as 15m, 1h or 1d", *q.Cache)
		}
		d.Cache = time.Duration(c)
	}
	for pname, p := range q.Params {
		if isViewerParam(pname) {
			return fail("%s is filled by dropshelf from the visitor and cannot be declared", pname)
		}
		if !paramName.MatchString(pname) {
			return fail("parameter %q: a name is lower-case letters, digits and _", pname)
		}
		param := Param{Name: pname, Type: ParamType(p.Type), Values: p.Values, Default: p.Default}
		switch param.Type {
		case ParamString, ParamInt, ParamNumber, ParamBool, ParamDate, ParamTimestamp:
			if len(p.Values) > 0 {
				return fail("parameter %s: values are only for type enum", pname)
			}
		case ParamEnum:
			if len(p.Values) == 0 {
				return fail("parameter %s: an enum needs values", pname)
			}
		default:
			return fail("parameter %s: type %q is not one of string, int, number, bool, date, timestamp, enum", pname, p.Type)
		}
		if p.Default != nil {
			if _, err := parseValue(param, *p.Default, time.Now()); err != nil {
				return fail("parameter %s: default %q: %s", pname, *p.Default, err.Msg)
			}
		}
		d.Params = append(d.Params, param)
	}
	d.Params = canonicalParams(d.Params)
	return d, nil
}

// parseAs reads a query's as: in its canonical form, the value as grants store it.
func parseAs(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == store.GrantRole {
		return s, true
	}
	kind, value, hasValue := strings.Cut(s, ":")
	k, ok := grantKinds[kind]
	if !ok || hasValue != k.HasValue {
		return "", false
	}
	if !k.HasValue {
		return kind, true
	}
	v, err := k.Canonical(strings.TrimSpace(value))
	if err != nil || v == "" {
		return "", false
	}
	return kind + ":" + v, true
}
