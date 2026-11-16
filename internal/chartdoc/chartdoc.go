// Package chartdoc reads the Helm chart's values.yaml and its examples into the data the documentation
// site renders, and into the chart's values.schema.json, so the published reference, the schema Helm
// validates against and the file itself never disagree.
//
// A key is documented by the comment lines directly above it that start with "# --", up to the key.
// The description may open with a type in brackets, "(object)" or "(integer or string)", which
// overrides the type read from the default. "(object)" also marks a map as open: the reference shows
// it as one value with its default, and the schema accepts any keys in it. Plain comment lines above
// the "# --" line are notes for maintainers and are not published. Every key that is not a section,
// a map whose keys are documented one by one, must have a description.
package chartdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Doc is the chart's reference: api/chart.json.
type Doc struct {
	Chart    Chart     `json:"chart"`
	Sections []Section `json:"sections"`
	Values   []Value   `json:"values"`
	Examples []Example `json:"examples"`
}

// Chart is what Chart.yaml says about the chart itself. The version is set at release time, so it is
// not here.
type Chart struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
	KubeVersion string `json:"kubeVersion" yaml:"kubeVersion"`
}

// Section is a map whose keys are documented one by one, such as ingress.tls.
type Section struct {
	Key         string `json:"key"`
	Description string `json:"description,omitempty"`
}

// Value is one documented key.
type Value struct {
	Key         string `json:"key"`
	Type        string `json:"type"`
	Default     any    `json:"default"`
	Description string `json:"description"`
}

// Example is one values file under the chart's examples/ folder.
type Example struct {
	File        string `json:"file"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Values      string `json:"values"`
}

// rootExtras are keys the schema accepts at the top level although values.yaml does not set them:
// global, which a parent chart passes to every subchart, and the removed persistence block, so the
// chart's own guard answers a values file that still sets it, naming what replaced it, rather than a
// bare schema error.
var rootExtras = map[string]any{
	"global":      map[string]any{"type": "object", "description": "Values a parent chart passes to its subcharts."},
	"persistence": map[string]any{"description": "Removed. The chart refuses it and says what replaced it."},
}

var schemaTypes = []string{"string", "integer", "number", "boolean", "object", "array"}

// Load reads chartDir's Chart.yaml, values.yaml and examples/*.yaml, and returns the reference and
// the values schema.
func Load(chartDir string) (*Doc, map[string]any, error) {
	chartYAML, err := os.ReadFile(filepath.Join(chartDir, "Chart.yaml"))
	if err != nil {
		return nil, nil, err
	}
	var chart Chart
	if err := yaml.Unmarshal(chartYAML, &chart); err != nil {
		return nil, nil, fmt.Errorf("reading the chart's Chart.yaml: %w", err)
	}
	values, err := os.ReadFile(filepath.Join(chartDir, "values.yaml"))
	if err != nil {
		return nil, nil, err
	}
	doc, schema, err := Parse(values)
	if err != nil {
		return nil, nil, fmt.Errorf("values.yaml: %w", err)
	}
	doc.Chart = chart
	files, err := filepath.Glob(filepath.Join(chartDir, "examples", "*.yaml"))
	if err != nil {
		return nil, nil, err
	}
	// The minimal install comes first, since every other example adds to it; the rest by name.
	slices.SortFunc(files, func(a, b string) int {
		am, bm := filepath.Base(a) == "minimal.yaml", filepath.Base(b) == "minimal.yaml"
		if am != bm {
			if am {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, err
		}
		ex, err := ParseExample(filepath.Base(f), b)
		if err != nil {
			return nil, nil, err
		}
		doc.Examples = append(doc.Examples, ex)
	}
	return doc, schema, nil
}

// Parse reads a values.yaml into its reference and its schema.
func Parse(values []byte) (*Doc, map[string]any, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(values, &root); err != nil {
		return nil, nil, err
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("not a map of values")
	}
	doc := &Doc{Sections: []Section{}, Values: []Value{}, Examples: []Example{}}
	var problems []string
	props := walk(root.Content[0], "", doc, &problems)
	if len(problems) > 0 {
		return nil, nil, errors.New(strings.Join(problems, "\n"))
	}
	for k, v := range rootExtras {
		props[k] = v
	}
	schema := map[string]any{
		"$schema":              "http://json-schema.org/draft-07/schema#",
		"title":                "Values of the dropshelf chart",
		"type":                 "object",
		"additionalProperties": false,
		"properties":           props,
	}
	return doc, schema, nil
}

// walk documents every key of a map and returns the map's schema properties.
func walk(m *yaml.Node, prefix string, doc *Doc, problems *[]string) map[string]any {
	props := map[string]any{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		key := prefix + k.Value
		typ, desc := describe(k.HeadComment)

		if v.Kind == yaml.MappingNode && typ == "" {
			doc.Sections = append(doc.Sections, Section{Key: key, Description: desc})
			sub := walk(v, key+".", doc, problems)
			props[k.Value] = withDescription(map[string]any{
				"type": "object", "additionalProperties": false, "properties": sub,
			}, desc)
			continue
		}

		if desc == "" {
			*problems = append(*problems, fmt.Sprintf("%s (line %d) has no \"# --\" description", key, k.Line))
			continue
		}
		if typ == "" {
			typ = inferType(v)
		}
		types, err := splitType(typ)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("%s (line %d): %v", key, k.Line, err))
			continue
		}
		var def any
		if err := v.Decode(&def); err != nil {
			*problems = append(*problems, fmt.Sprintf("%s (line %d): %v", key, k.Line, err))
			continue
		}
		doc.Values = append(doc.Values, Value{Key: key, Type: typ, Default: def, Description: desc})
		s := map[string]any{}
		if len(types) == 1 {
			s["type"] = types[0]
		} else {
			s["type"] = types
		}
		props[k.Value] = withDescription(s, desc)
	}
	return props
}

func withDescription(s map[string]any, desc string) map[string]any {
	if desc != "" {
		s["description"] = desc
	}
	return s
}

var typePrefix = regexp.MustCompile(`^\(([a-z ]+)\)\s*`)

// describe returns the type override and the description from a key's head comment: the lines from
// the last one starting with "# --" to the end, joined into one paragraph.
func describe(head string) (typ, desc string) {
	lines := strings.Split(head, "\n")
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "# --") {
			start = i
		}
	}
	if start < 0 {
		return "", ""
	}
	parts := []string{strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[start]), "# --"))}
	for _, l := range lines[start+1:] {
		parts = append(parts, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "#")))
	}
	desc = strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " ")
	if m := typePrefix.FindStringSubmatch(desc); m != nil {
		return m[1], strings.TrimSpace(desc[len(m[0]):])
	}
	return "", desc
}

func inferType(v *yaml.Node) string {
	switch v.Kind {
	case yaml.SequenceNode:
		return "array"
	case yaml.MappingNode:
		return "object"
	}
	switch v.Tag {
	case "!!int":
		return "integer"
	case "!!float":
		return "number"
	case "!!bool":
		return "boolean"
	case "!!null":
		return ""
	}
	return "string"
}

// splitType turns "integer or string" into its JSON Schema types.
func splitType(typ string) ([]string, error) {
	if typ == "" {
		return nil, errors.New("the default is null, so the description must open with its type, such as (string)")
	}
	types := strings.Split(typ, " or ")
	for _, t := range types {
		if !slices.Contains(schemaTypes, t) {
			return nil, fmt.Errorf("unknown type %q; use %s", t, strings.Join(schemaTypes, ", "))
		}
	}
	return types, nil
}

// ParseExample reads one examples/ file. Its opening comment block is its title, the first line, and
// its description, the rest; the whole file, comments included, is the values a reader copies.
func ParseExample(name string, b []byte) (Example, error) {
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(l, "#") {
			break
		}
		lines = append(lines, strings.TrimSpace(strings.TrimPrefix(l, "#")))
	}
	if len(lines) == 0 || lines[0] == "" {
		return Example{}, fmt.Errorf("examples/%s: open with a comment whose first line is the title", name)
	}
	var probe map[string]any
	if err := yaml.Unmarshal(b, &probe); err != nil {
		return Example{}, fmt.Errorf("examples/%s: %w", name, err)
	}
	return Example{
		File:        name,
		Title:       strings.TrimSuffix(lines[0], "."),
		Description: strings.Join(slices.DeleteFunc(lines[1:], func(s string) bool { return s == "" }), " "),
		Values:      string(b),
	}, nil
}

// JSON encodes v the way the checked-in files are written: two-space indent, no HTML escaping, a
// trailing newline.
func JSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
