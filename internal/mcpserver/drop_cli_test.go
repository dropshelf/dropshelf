package mcpserver

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// The MCP changes of design 2026-11-11 section 8.2: the inline upload tool is gone, an upload names what it is
// built on and why, and publishing and the version list say what the publish check needs.

// gone is the removed tool's name, spelled so that a search of the tree for it finds nothing.
var gone = "deploy" + "_site"

func TestDeploySiteIsGone(t *testing.T) {
	for _, spec := range (&server{}).tools() {
		require.NotEqual(t, gone, spec.name)
	}
	require.NotContains(t, Instructions(DescribeConfig().Instance), gone)
	doc, err := os.ReadFile("../../api/mcp.json")
	require.NoError(t, err)
	require.NotContains(t, string(doc), gone)
}

func TestCreateUploadNeedsANoteAndABase(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "ticketed", map[string]string{"index.html": "one"})
	alice := h.session(t, "alice")
	res := call(t, alice, "create_upload", map[string]any{"slug": "ticketed", "base": liveVersionID(t, h, "ticketed")})
	require.True(t, res.IsError, "a note is required")
	require.Contains(t, text(res), "note")
	res = call(t, alice, "create_upload", map[string]any{"slug": "ticketed", "note": "Two"})
	require.True(t, res.IsError, "an existing drop needs a base")
	require.Contains(t, text(res), "base")
	res = call(t, alice, "create_upload", map[string]any{"slug": "ticketed", "note": "Two", "base": liveVersionID(t, h, "ticketed")})
	require.False(t, res.IsError, text(res))
	res = call(t, alice, "create_upload", map[string]any{"slug": "brandnew", "note": "First", "type": "site"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, true, res.StructuredContent.(map[string]any)["newDrop"])
}

func TestPublishVersionReturnsTheRefusal(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "refused", map[string]string{"index.html": "one", "data.js": "d1"})
	base := liveVersionID(t, h, "refused")
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "refused", "base": base, "note": "Mine",
		"files": []map[string]any{{"path": "index.html", "content": "mine"}}})
	require.False(t, res.IsError, text(res))
	mine := res.StructuredContent.(map[string]any)["version"]
	h.seed2(t, "alice", "refused", map[string]string{"index.html": "one", "data.js": "d2"})
	res = call(t, alice, "publish_version", map[string]any{"slug": "refused", "version": mine})
	require.True(t, res.IsError)
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, "Live version moved on", sc["title"])
	require.Equal(t, []any{map[string]any{"path": "data.js", "change": "modified"}}, sc["changed"])
	require.Equal(t, []any{"index.html"}, sc["yours"])
	require.NotNil(t, sc["live"])
}

// publish_version and fetch_from_drop take a version's number, so base takes one too: an agent that
// holds only the number does not have to look the id up.
func TestWriteDropFilesTakesBaseAsAVersionNumber(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "numbered", map[string]string{"index.html": "one", "data.js": "d1"})
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "numbered", "base": "1", "note": "By number",
		"files": []map[string]any{{"path": "index.html", "content": "two"}}})
	require.False(t, res.IsError, text(res))
	res = call(t, alice, "list_versions", map[string]any{"slug": "numbered"})
	require.False(t, res.IsError, text(res))
	newest := res.StructuredContent.(map[string]any)["items"].([]any)[0].(map[string]any)
	require.Equal(t, liveVersionID(t, h, "numbered"), newest["base"], "the number resolved to the version's id")

	res = call(t, alice, "write_drop_files", map[string]any{"slug": "numbered", "base": "7", "note": "No such version",
		"files": []map[string]any{{"path": "index.html", "content": "three"}}})
	require.True(t, res.IsError)
	require.Equal(t, "no such version", res.StructuredContent.(map[string]any)["title"])
}

func TestListVersionsShowsNotesAndPublishable(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "noted", map[string]string{"index.html": "one"})
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "noted", "base": liveVersionID(t, h, "noted"), "note": "Fixed the title",
		"files": []map[string]any{{"path": "index.html", "content": "two"}}})
	require.False(t, res.IsError, text(res))
	res = call(t, alice, "list_versions", map[string]any{"slug": "noted"})
	require.False(t, res.IsError, text(res))
	newest := res.StructuredContent.(map[string]any)["items"].([]any)[0].(map[string]any)
	require.Equal(t, "Fixed the title", newest["note"])
	require.NotEmpty(t, newest["base"])
	require.NotEmpty(t, newest["root"])
	require.Equal(t, true, newest["publishable"])
}

func TestInstructionsNameTheWriteToolsAndTheGuide(t *testing.T) {
	got := Instructions(DescribeConfig().Instance)
	for _, want := range []string{"write_drop_files", "create_upload", "get_type_guide"} {
		require.Contains(t, got, want)
	}
	require.LessOrEqual(t, len(got), maxInstructions)
}
