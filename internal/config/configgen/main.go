// Command configgen prints the checked-in configuration reference, api/config.json: every key of the
// server's configuration file with its environment variable, type, default and description, for the
// documentation site.
//
// Everything in it comes from the code, so it cannot drift from the server:
//
//   - keys, types and environment variables from the Config struct and EnvName, as the loader reads
//     them;
//   - defaults from config.Default();
//   - required keys from what Validate reports on the defaults;
//   - secret keys from what Redacted hides;
//   - descriptions from each field's doc comment in internal/config. A key without one fails the run
//     and is named, so a new setting cannot ship undocumented. A trailing comment on a field's line
//     is a note for maintainers and is not published.
package main

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"regexp"
	"strings"

	"github.com/dropshelf/dropshelf/internal/config"
)

// Reference is api/config.json.
type Reference struct {
	Sections []Section `json:"sections"`
	Keys     []Key     `json:"keys"`
}

// Section is a block of keys, such as server.timeouts.
type Section struct {
	Key         string `json:"key"`
	Description string `json:"description,omitempty"`
}

// Key is one setting.
type Key struct {
	Key         string `json:"key"`
	Env         string `json:"env,omitempty"`
	Type        string `json:"type"`
	Default     any    `json:"default"`
	Required    bool   `json:"required,omitempty"`
	Secret      bool   `json:"secret,omitempty"`
	Description string `json:"description"`
}

var (
	durationType = reflect.TypeFor[config.Duration]()
	bytesType    = reflect.TypeFor[config.Bytes]()
	textType     = reflect.TypeFor[encoding.TextUnmarshaler]()
)

func main() {
	src := flag.String("src", "internal/config", "the config package's source directory, for the doc comments")
	flag.Parse()
	ref, err := build(*src)
	if err != nil {
		fail(err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(ref); err != nil {
		fail(err)
	}
	// make config-docs redirects stdout into api/config.json, so a write that fails must not exit zero.
	if _, err := os.Stdout.Write(buf.Bytes()); err != nil {
		fail(err)
	}
}

func build(src string) (*Reference, error) {
	docs, err := fieldDocs(src)
	if err != nil {
		return nil, err
	}
	g := &gen{
		docs:     docs,
		required: requiredKeys(),
		secret:   secretKeys(),
		ref:      &Reference{Sections: []Section{}, Keys: []Key{}},
	}
	g.walk(reflect.ValueOf(config.Default()).Elem(), nil, false)
	if len(g.problems) > 0 {
		return nil, errors.New(strings.Join(g.problems, "\n"))
	}
	return g.ref, nil
}

type gen struct {
	docs     map[string]string // "TypeName.FieldName" -> doc comment
	required map[string]bool
	secret   map[string]bool
	ref      *Reference
	problems []string
}

func (g *gen) walk(v reflect.Value, path []string, inList bool) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		tag := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		p := append(append([]string{}, path...), tag)
		key := strings.Join(p, ".")
		doc := g.docs[t.Name()+"."+f.Name]
		fv := v.Field(i)

		if isSection(f.Type) {
			g.ref.Sections = append(g.ref.Sections, Section{Key: key, Description: doc})
			g.walk(fv, p, inList)
			continue
		}
		if doc == "" {
			g.problems = append(g.problems, fmt.Sprintf("%s (%s.%s) has no doc comment", key, t.Name(), f.Name))
		}
		k := Key{Key: key, Type: typeName(f.Type), Default: defaultOf(fv), Description: doc, Required: g.required[key], Secret: g.secret[key]}
		if !inList {
			k.Env = config.EnvName(p...)
		}
		g.ref.Keys = append(g.ref.Keys, k)

		// A list of objects, such as auth.oauth.clients: its items' keys follow as key[].field. The
		// environment cannot set them, because a variable holds a flat list.
		if f.Type.Kind() == reflect.Slice && isSection(f.Type.Elem()) {
			g.walk(reflect.New(f.Type.Elem()).Elem(), append(p[:len(p)-1], tag+"[]"), true)
		}
	}
}

func isSection(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && !reflect.PointerTo(t).Implements(textType)
}

func typeName(t reflect.Type) string {
	switch t {
	case durationType:
		return "duration"
	case bytesType:
		return "size"
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64, reflect.Int32:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice:
		if isSection(t.Elem()) {
			return "list of objects"
		}
		return "list of " + typeName(t.Elem()) + "s"
	case reflect.Map:
		return "map"
	}
	return t.String()
}

// defaultOf renders a default as the file would spell it: durations and sizes as text, lists as lists.
func defaultOf(v reflect.Value) any {
	if s, ok := v.Interface().(fmt.Stringer); ok && (v.Type() == durationType || v.Type() == bytesType) {
		return zeroUnits.ReplaceAllString(s.String(), "$1")
	}
	switch v.Kind() {
	case reflect.Slice:
		out := make([]any, 0, v.Len())
		for i := range v.Len() {
			out = append(out, defaultOf(v.Index(i)))
		}
		return out
	case reflect.Map:
		if v.Len() == 0 {
			return map[string]any{}
		}
	case reflect.Struct:
		return nil
	}
	return v.Interface()
}

// zeroUnits drops the zero minutes and seconds Go's duration text carries, so 1h0m0s reads as 1h, the
// way a configuration file spells it.
var zeroUnits = regexp.MustCompile(`([hm])(?:0m)?0s$`)

var requiredLine = regexp.MustCompile(`^\s*(?:config: )?([a-zA-Z.\[\]]+) `)

// requiredKeys are the keys Validate names on the default configuration: the ones an install sets.
func requiredKeys() map[string]bool {
	out := map[string]bool{}
	err := config.Validate(config.Default())
	if err == nil {
		return out
	}
	for _, line := range strings.Split(err.Error(), "\n") {
		if m := requiredLine.FindStringSubmatch(line); m != nil {
			out[m[1]] = true
		}
	}
	return out
}

// probe is a value every string setting accepts and Redacted recognises wherever it hides one,
// database URLs included.
const probe = "postgres://probe:probe-0123456789abcdef0123456789abcdef@probe/probe"

// secretKeys are the keys Redacted hides: every string and string list filled with the probe, then
// compared after redaction.
func secretKeys() map[string]bool {
	c := config.Default()
	fill(reflect.ValueOf(c).Elem())
	out := map[string]bool{}
	diff(reflect.ValueOf(c).Elem(), reflect.ValueOf(c.Redacted()).Elem(), nil, out)
	return out
}

func fill(v reflect.Value) {
	for i := range v.NumField() {
		fv := v.Field(i)
		switch {
		case isSection(fv.Type()):
			fill(fv)
		case fv.Kind() == reflect.String:
			fv.SetString(probe)
		case fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.String:
			fv.Set(reflect.ValueOf([]string{probe}).Convert(fv.Type()))
		}
	}
}

func diff(a, b reflect.Value, path []string, out map[string]bool) {
	t := a.Type()
	for i := range t.NumField() {
		tag := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]
		if tag == "" || tag == "-" {
			continue
		}
		p := append(append([]string{}, path...), tag)
		fa, fb := a.Field(i), b.Field(i)
		if isSection(fa.Type()) {
			diff(fa, fb, p, out)
			continue
		}
		if !reflect.DeepEqual(fa.Interface(), fb.Interface()) {
			out[strings.Join(p, ".")] = true
		}
	}
}

// fieldDocs reads the doc comment of every struct field in the package: "TypeName.FieldName" -> text.
func fieldDocs(dir string) (map[string]string, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, dir+"/"+name, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, f := range st.Fields.List {
				if f.Doc == nil {
					continue
				}
				text := strings.Join(strings.Fields(f.Doc.Text()), " ")
				for _, n := range f.Names {
					out[ts.Name.Name+"."+n.Name] = text
				}
			}
			return false
		})
	}
	return out, nil
}

func fail(err error) {
	_, _ = fmt.Fprintln(os.Stderr, "configgen:", err)
	os.Exit(1)
}
