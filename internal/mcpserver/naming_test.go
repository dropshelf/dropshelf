package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/naming"
)

// TestNoMCPNameSaysSite is decision 0002 for MCP: tool names, the property names of every tool's
// input and output schema, resource URIs and resource templates.
func TestNoMCPNameSaysSite(t *testing.T) {
	h := newHarnessOpts(t, harnessOpts{db: true, connectors: true})
	s := h.session(t, "alice")
	ctx := context.Background()
	var names []string
	tools, err := s.ListTools(ctx, nil)
	require.NoError(t, err)
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		for _, schema := range []any{tool.InputSchema, tool.OutputSchema} {
			names = append(names, naming.PropertyNames(asMap(t, schema))...)
		}
	}
	res, err := s.ListResources(ctx, nil)
	require.NoError(t, err)
	for _, r := range res.Resources {
		names = append(names, r.URI)
	}
	tmpl, err := s.ListResourceTemplates(ctx, nil)
	require.NoError(t, err)
	for _, r := range tmpl.ResourceTemplates {
		names = append(names, r.URITemplate)
	}
	require.Empty(t, naming.Offenders(names), "an MCP name says site; see docs/decisions/0002")
}

// asMap is a tool schema as the generic JSON the walker reads, whatever type the SDK decoded it to.
func asMap(t *testing.T, schema any) map[string]any {
	t.Helper()
	if schema == nil {
		return nil
	}
	b, err := json.Marshal(schema)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	return m
}
