package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestResources(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "res", map[string]string{"index.html": "x"})
	s := h.session(t, "alice")

	r, err := s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://docs/agents"})
	require.NoError(t, err)
	require.Equal(t, "text/markdown", r.Contents[0].MIMEType)
	require.Contains(t, r.Contents[0].Text, "# guide")

	r, err = s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://instance"})
	require.NoError(t, err)
	require.Equal(t, "application/json", r.Contents[0].MIMEType)
	require.Contains(t, r.Contents[0].Text, "drop.example.com")
	require.JSONEq(t, h.apiBody(t, "alice", "/api/v1/instance"), r.Contents[0].Text, "the same value GET /api/v1/instance answers")
	r, err = s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://docs/platform"})
	require.NoError(t, err)
	require.Equal(t, "text/markdown", r.Contents[0].MIMEType)
	require.Contains(t, r.Contents[0].Text, "# platform", "the rendered guide the wiring handed over")
	list, err := s.ListResources(context.Background(), nil)
	require.NoError(t, err)
	var instanceDesc string
	for _, res := range list.Resources {
		if res.URI == "dropshelf://instance" {
			instanceDesc = res.Description
		}
	}
	require.Contains(t, instanceDesc, "platform APIs", "the instance resource says it carries the platform switches")

	r, err = s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://drops/res"})
	require.NoError(t, err)
	require.Equal(t, "application/json", r.Contents[0].MIMEType)
	require.Equal(t, "dropshelf://drops/res", r.Contents[0].URI)
	require.Contains(t, r.Contents[0].Text, `"slug":"res"`)
	got := call(t, s, "get_drop", map[string]any{"slug": "res"})
	want, err := json.Marshal(got.StructuredContent)
	require.NoError(t, err)
	require.JSONEq(t, string(want), r.Contents[0].Text, "the drop as get_drop answers it")

	_, err = s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://drops/nope"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no such drop")
}

func TestResourcesAreListed(t *testing.T) {
	h := newHarness(t)
	s := h.session(t, "alice")
	res, err := s.ListResources(context.Background(), nil)
	require.NoError(t, err)
	uris := map[string]string{}
	for _, r := range res.Resources {
		require.NotEmpty(t, r.Description, r.URI)
		uris[r.URI] = r.MIMEType
	}
	require.Equal(t, map[string]string{"dropshelf://docs/agents": "text/markdown", "dropshelf://instance": "application/json",
		"dropshelf://docs/platform": "text/markdown", "skill://dropshelf/SKILL.md": "text/markdown",
		"skill://dropshelf/references/platform.md": "text/markdown", "skill://dropshelf/references/platform-patterns.md": "text/markdown"}, uris)
	tmpl, err := s.ListResourceTemplates(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, tmpl.ResourceTemplates, 2)
	require.Equal(t, "dropshelf://drops/{slug}", tmpl.ResourceTemplates[0].URITemplate)
	require.Equal(t, "application/json", tmpl.ResourceTemplates[0].MIMEType)
	require.Equal(t, "dropshelf://types/{type}/guide", tmpl.ResourceTemplates[1].URITemplate)
}

// A drop the caller may not see reads as missing, the same answer get_drop gives, with the
// resource-not-found code so a client can tell it from a failure.
func TestDropResourceHidesWhatTheCallerCannotSee(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "bob", "mine", map[string]string{"index.html": "x"})
	h.setVisibility(t, "bob", "mine", "restricted")

	_, err := h.session(t, "alice").ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://drops/mine"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "no such drop: mine")
	var werr *jsonrpc.Error
	require.True(t, errors.As(err, &werr), "%T", err)
	require.Equal(t, int64(jsonrpc.CodeInvalidParams), werr.Code, "resource-not-found, per the specification")

	r, err := h.session(t, "bob").ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://drops/mine"})
	require.NoError(t, err)
	require.Contains(t, r.Contents[0].Text, `"slug":"mine"`)
}

// Any other refusal reaches the client as the problem's title and detail, as a tool would put it,
// and is not the resource-not-found answer.
func TestDropResourceReportsAFailedRead(t *testing.T) {
	h := newHarnessWrapped(t, overriding("GET /api/v1/drops/{slug}", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusInternalServerError, "application/problem+json", `{"title":"Internal error","status":500,"detail":"the store is down"}`)
	}))
	_, err := h.session(t, "alice").ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://drops/res"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Internal error: the store is down")
	require.NotContains(t, err.Error(), "no such drop")
}

// apiBody reads one answer from the API as who, beside the MCP server, and requires a 200.
func (h *harness) apiBody(t *testing.T, who, path string) string {
	t.Helper()
	c := newClient(h.api, "https://drop.example.com", "t", discardLog())
	res, err := c.do(context.Background(), nil, "Bearer "+who, "GET", path, nil, "")
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode, string(b))
	return string(b)
}
