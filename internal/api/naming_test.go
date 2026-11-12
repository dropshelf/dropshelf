package api

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/dropshelf/dropshelf/internal/naming"
)

// TestNoPublicRESTNameSaysSite is decision 0002 for the REST surface: every path, operationId,
// parameter, schema name and property name in the generated OpenAPI document, and the public
// discovery routes, which are served beside the API but are not operations in it.
func TestNoPublicRESTNameSaysSite(t *testing.T) {
	b, err := OpenAPIYAML("https://drop.example.com")
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(b, &doc))
	names := append(restNames(doc), DiscoveryPaths...)
	require.Empty(t, naming.Offenders(names), "a public REST name says site; see docs/decisions/0002")
}

func restNames(doc map[string]any) []string {
	var names []string
	for path, ops := range doc["paths"].(map[string]any) {
		names = append(names, path)
		for _, op := range ops.(map[string]any) {
			o, ok := op.(map[string]any)
			if !ok {
				continue
			}
			if id, ok := o["operationId"].(string); ok {
				names = append(names, id)
			}
			params, _ := o["parameters"].([]any)
			for _, p := range params {
				if pm, ok := p.(map[string]any); ok {
					names = append(names, pm["name"].(string))
				}
			}
		}
	}
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for name, s := range schemas {
		names = append(names, name)
		names = append(names, naming.PropertyNames(s)...)
	}
	return names
}

// TestNoPublicNameSaysFilesForUploads is design 2026-11-11 section 5: what visitors upload are
// assets everywhere, and "files" is left to a version's content.
func TestNoPublicNameSaysFilesForUploads(t *testing.T) {
	b, err := OpenAPIYAML("https://drop.example.com")
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(b, &doc))
	for path := range doc["paths"].(map[string]any) {
		if strings.Contains(path, "{slug}/files") {
			t.Errorf("path %s names uploads files; they are assets", path)
		}
	}
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for _, old := range []string{"DropFile", "DropFilePage", "PlatformFilesLimits"} {
		require.NotContains(t, schemas, old, "schema %s names uploads files; they are assets", old)
	}
}
