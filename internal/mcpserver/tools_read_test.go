package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/api"
)

func TestListAndGetDropRespectVisibility(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "pub", map[string]string{"index.html": "a"})
	h.seed(t, "bob", "mine", map[string]string{"index.html": "b"})
	h.setVisibility(t, "bob", "mine", "restricted")

	alice := h.session(t, "alice")
	res := call(t, alice, "list_drops", map[string]any{})
	require.False(t, res.IsError, text(res))
	sc := res.StructuredContent.(map[string]any)
	items := sc["items"].([]any)
	slugs := []string{}
	for _, it := range items {
		slugs = append(slugs, it.(map[string]any)["slug"].(string))
	}
	require.Equal(t, []string{"pub"}, slugs, "alice's own list")

	res = call(t, alice, "get_drop", map[string]any{"slug": "mine"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "no such drop", "a drop alice may not see is unknown, not forbidden")

	res = call(t, alice, "get_drop", map[string]any{"slug": "pub"})
	require.False(t, res.IsError)
	drop := res.StructuredContent.(map[string]any)
	require.Equal(t, "https://pub.drop.example.com", drop["url"])
	require.Equal(t, "public", drop["visibility"])

	res = call(t, h.session(t, "admin"), "list_drops", map[string]any{"all": true})
	require.Len(t, res.StructuredContent.(map[string]any)["items"], 2)
}

func TestListVersionsAndViewers(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "vv", map[string]string{"index.html": "a"})
	h.setVisibility(t, "alice", "vv", "restricted")
	h.share(t, "alice", "vv", "bob@example.com")
	alice := h.session(t, "alice")

	res := call(t, alice, "list_versions", map[string]any{"slug": "vv"})
	require.False(t, res.IsError, text(res))
	items := res.StructuredContent.(map[string]any)["items"].([]any)
	require.Len(t, items, 1)
	v := items[0].(map[string]any)
	require.Equal(t, float64(1), v["version"])
	require.Equal(t, true, v["live"])
	require.Equal(t, "https://v1--vv.drop.example.com", v["previewUrl"])

	res = call(t, alice, "share_drop", map[string]any{"slug": "vv"})
	require.False(t, res.IsError, text(res))
	viewers := res.StructuredContent.(map[string]any)["items"].([]any)
	require.Equal(t, "bob@example.com", viewers[0].(map[string]any)["email"])

	res = call(t, h.session(t, "bob"), "share_drop", map[string]any{"slug": "vv"})
	require.True(t, res.IsError, "a viewer is not a manager")
	require.NotContains(t, text(res), "no such drop", "bob may see the drop, so the refusal is a permission answer")
}

func TestFailSaysNoSuchDropOnlyForAPathThatNamesADrop(t *testing.T) {
	s := &server{}
	notFound := func() *http.Response {
		rec := httptest.NewRecorder()
		rec.WriteHeader(404)
		_, _ = rec.WriteString(`{"type":"about:blank","title":"Not found","status":404,"detail":"No deploy with that id."}`)
		return rec.Result()
	}

	res, err := s.fail(context.Background(), nil, "Bearer alice", notFound(), "pub")
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.Equal(t, "no such drop: pub", text(res))
	require.Equal(t, "no such drop", res.StructuredContent.(map[string]any)["title"])

	res, err = s.fail(context.Background(), nil, "Bearer alice", notFound(), "")
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.Equal(t, "Not found: No deploy with that id.", text(res), "a 404 on something narrower than a drop is the API's own answer")
	require.Equal(t, 404, res.StructuredContent.(map[string]any)["status"])
}

func TestFailNamesTheStatusWhenTheBodyIsNoProblem(t *testing.T) {
	s := &server{}
	answer := func(status int, body string) *http.Response {
		rec := httptest.NewRecorder()
		rec.WriteHeader(status)
		_, _ = rec.WriteString(body)
		return rec.Result()
	}
	for name, body := range map[string]string{"empty": "", "not json": "<html>bad gateway</html>", "json without a title": `{"detail":"x"}`} {
		res, err := s.fail(context.Background(), nil, "Bearer alice", answer(502, body), "")
		require.NoError(t, err, name)
		require.True(t, res.IsError, name)
		require.True(t, strings.HasPrefix(text(res), "502 Bad Gateway"), "%s: %q", name, text(res))
		sc := res.StructuredContent.(map[string]any)
		require.Equal(t, 502, sc["status"], name)
		require.Equal(t, "502 Bad Gateway", sc["title"], name)
	}

	res, err := s.fail(context.Background(), nil, "Bearer alice", answer(404, ""), "pub")
	require.NoError(t, err)
	require.Equal(t, "no such drop: pub", text(res), "a drop path's 404 reads the same with no body")
	require.Equal(t, "no such drop", res.StructuredContent.(map[string]any)["title"])

	res, err = s.fail(context.Background(), nil, "Bearer alice", answer(404, "not json"), "")
	require.NoError(t, err)
	require.Equal(t, "404 Not Found", text(res))
}

// Every tool is one of the four annotation shapes, so each shape must spell out all four hints on
// the wire, with openWorldHint false: a tool here reaches only this instance.
func TestAnnotationShapesSetEveryHint(t *testing.T) {
	for name, a := range map[string]*mcp.ToolAnnotations{"readOnly": readOnly, "write": write, "idempotent": idempotent, "destructive": destructive} {
		b, err := json.Marshal(a)
		require.NoError(t, err)
		var wire map[string]any
		require.NoError(t, json.Unmarshal(b, &wire))
		for _, k := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"} {
			require.Contains(t, wire, k, "%s sets %s", name, k)
		}
		require.Equal(t, false, wire["openWorldHint"], name)
	}
	require.True(t, destructive.IdempotentHint, "deleting twice leaves the same state")
	require.True(t, *destructive.DestructiveHint)
	require.False(t, write.IdempotentHint)
}

func TestReadToolsAreReadOnlyAndDropsCarryTheDropSchema(t *testing.T) {
	h := newHarness(t)
	res, err := h.session(t, "alice").ListTools(context.Background(), nil)
	require.NoError(t, err)
	byName := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"list_drops", "get_drop", "list_versions"} {
		tool := byName[name]
		require.NotNil(t, tool, name)
		requireHints(t, name, hints{readOnly: true, destructive: false, idempotent: true, openWorld: false}, tool.Annotations)
	}
	b, err := json.Marshal(byName["get_drop"].OutputSchema)
	require.NoError(t, err)
	var schema map[string]any
	require.NoError(t, json.Unmarshal(b, &schema))
	props := schema["properties"].(map[string]any)
	require.Contains(t, props, "currentDeploy")
	require.Equal(t, "object", props["owner"].(map[string]any)["type"], "the Drop schema, references inlined")
	require.NotContains(t, string(b), "$ref")
}

// A caller with more drops than one page reads the rest by passing the page's nextCursor back, and
// the text says when there is more, so an agent is not left thinking the first page is the list.
func TestListDropsPagesWithACursor(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"page-a", "page-b", "page-c"} {
		h.seed(t, "alice", name, map[string]string{"index.html": name})
	}
	alice := h.session(t, "alice")
	slugsOf := func(res *mcp.CallToolResult) []string {
		out := []string{}
		for _, it := range res.StructuredContent.(map[string]any)["items"].([]any) {
			out = append(out, it.(map[string]any)["slug"].(string))
		}
		return out
	}

	res := call(t, alice, "list_drops", map[string]any{"limit": 2})
	require.False(t, res.IsError, text(res))
	first := slugsOf(res)
	require.Len(t, first, 2)
	cursor, _ := res.StructuredContent.(map[string]any)["nextCursor"].(string)
	require.NotEmpty(t, cursor, "a page with more after it carries the cursor")
	require.Contains(t, text(res), "more with cursor "+cursor)

	res = call(t, alice, "list_drops", map[string]any{"limit": 2, "cursor": cursor})
	require.False(t, res.IsError, text(res))
	rest := slugsOf(res)
	require.Len(t, rest, 1)
	require.NotContains(t, res.StructuredContent.(map[string]any), "nextCursor", "the last page has no cursor")
	require.Equal(t, "1 drops", text(res))
	require.ElementsMatch(t, []string{"page-a", "page-b", "page-c"}, append(first, rest...))

	res = call(t, alice, "list_drops", map[string]any{"cursor": "not-a-cursor"})
	require.True(t, res.IsError)
	require.Equal(t, float64(400), res.StructuredContent.(map[string]any)["status"])
}

// The guide is the one document an agent must read before it writes a drop, so it is a tool as well
// as a resource: a tool result reaches the model on every host (design section 9). The tool hands
// over the resource itself, embedded, so the two can never disagree, and it has no output schema:
// a host shows the model structured content in place of text, and when this tool had both, Claude
// Code passed the model the instance's limits and never the guide.
func TestGetPlatformGuideAnswersTheShortStartFirst(t *testing.T) {
	h := newHarness(t)
	s := h.session(t, "alice")
	res := call(t, s, "get_platform_guide", nil)
	require.False(t, res.IsError)
	require.Nil(t, res.StructuredContent, "nothing a host could show the model instead of the guide")
	require.Len(t, res.Content, 2)
	pointer, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok, "a text pointer first, for a host that drops embedded resources: %T", res.Content[0])
	require.Contains(t, pointer.Text, "https://drop.example.com/docs/platform-patterns.mcp.md")
	require.Contains(t, pointer.Text, "This instance does not enable the drop database", "what this instance has on travels with the short start")
	require.Contains(t, pointer.Text, "section set to one of: Store data in a drop; Tokens", "and the way to the rest")
	require.NotContains(t, pointer.Text, "dropshelf command", "the short start speaks in tools, so the pointer translates nothing")
	embedded, ok := res.Content[1].(*mcp.EmbeddedResource)
	require.True(t, ok, "then the patterns, embedded: %T", res.Content[1])
	require.Equal(t, "skill://dropshelf/references/platform-patterns.md", embedded.Resource.URI)
	require.Equal(t, string(api.PlatformPatternsMCP()), embedded.Resource.Text)
	require.Contains(t, embedded.Resource.Text, "`share_collection`", "the short start an agent with tools is given names its tools")
	require.NotContains(t, embedded.Resource.Text, "dropshelf push", "and no command it cannot run")
	read, err := s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: embedded.Resource.URI})
	require.NoError(t, err)
	require.Equal(t, read.Contents[0].Text, embedded.Resource.Text, "one document, whichever way it is asked for")

	tools, err := s.ListTools(context.Background(), nil)
	require.NoError(t, err)
	var found *mcp.Tool
	for _, tl := range tools.Tools {
		if tl.Name == "get_platform_guide" {
			found = tl
		}
	}
	require.NotNil(t, found)
	require.Nil(t, found.OutputSchema)
	require.Contains(t, found.Description, "Call it before building a drop")
}

func TestGetPlatformGuideAnswersTheWholeGuideOrOneSection(t *testing.T) {
	h := newHarness(t)
	s := h.session(t, "alice")
	res := call(t, s, "get_platform_guide", map[string]any{"section": "all"})
	require.False(t, res.IsError)
	require.Len(t, res.Content, 2)
	pointer := res.Content[0].(*mcp.TextContent)
	require.Contains(t, pointer.Text, "dropshelf://docs/platform")
	require.Contains(t, pointer.Text, "https://drop.example.com/docs/platform.md")
	embedded := res.Content[1].(*mcp.EmbeddedResource)
	require.Equal(t, "dropshelf://docs/platform", embedded.Resource.URI)
	require.Equal(t, "text/markdown", embedded.Resource.MIMEType)
	read, err := s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "dropshelf://docs/platform"})
	require.NoError(t, err)
	require.Equal(t, read.Contents[0].Text, embedded.Resource.Text, "one document, whichever way it is asked for")

	res = call(t, s, "get_platform_guide", map[string]any{"section": "tokens"})
	require.False(t, res.IsError, text(res))
	require.Len(t, res.Content, 1)
	require.True(t, strings.HasPrefix(text(res), "## Tokens\n"), "a section is the section alone: the instance's paragraph came with the short start: %s", text(res))
	require.NotContains(t, text(res), "## Store data in a drop")
	require.True(t, strings.HasSuffix(text(res), "\nThe short start, get_platform_guide with no section, has the patterns and the rules that bite.\n"),
		"an agent that asks for a section first is told where the rules are: %s", text(res))
	res = call(t, s, "get_platform_guide", map[string]any{"section": "Store data in a drop"})
	require.Contains(t, text(res), "## Store data in a drop\nput and list.\n")
	require.NotContains(t, text(res), "## Tokens")

	res = call(t, s, "get_platform_guide", map[string]any{"section": "billing"})
	require.True(t, res.IsError)
	require.Equal(t, `no section of the platform guide matches "billing". The sections are: Store data in a drop; Tokens. Give one, or all for the whole guide.`, text(res))
	res = call(t, s, "get_platform_guide", map[string]any{"section": "o"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), `"o" matches more than one section`)
}

func TestListDropsFiltersByType(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "one", map[string]string{"index.html": "hi"})
	alice := h.session(t, "alice")
	res := call(t, alice, "list_drops", map[string]any{"type": "bogus"})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "0 drops")
	res = call(t, alice, "list_drops", map[string]any{"type": "site"})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "1 drops")
	res = call(t, alice, "list_drops", map[string]any{})
	require.Contains(t, text(res), "1 drops", "no type lists all drops")
	items := res.StructuredContent.(map[string]any)["items"].([]any)
	require.Equal(t, "site", items[0].(map[string]any)["type"])
}

// list_drops with all answers every drop the caller may see, for a member too: another member's
// public drop is listed, and without all it is not.
func TestListDropsAllShowsAMemberWhatTheyMaySee(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "bob", "bobs-public", map[string]string{"index.html": "b"})
	alice := h.session(t, "alice")
	slugs := func(res *mcp.CallToolResult) []any {
		var out []any
		for _, it := range res.StructuredContent.(map[string]any)["items"].([]any) {
			out = append(out, it.(map[string]any)["slug"])
		}
		return out
	}
	res := call(t, alice, "list_drops", map[string]any{})
	require.False(t, res.IsError, text(res))
	require.NotContains(t, slugs(res), "bobs-public")
	res = call(t, alice, "list_drops", map[string]any{"all": true})
	require.False(t, res.IsError, text(res))
	require.Contains(t, slugs(res), "bobs-public", "a member is not an admin, and all still lists what they may open")
}
