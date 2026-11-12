package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestRenameRetentionVisibilityAndViewers(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "one", map[string]string{"index.html": "a"})
	h.seed(t, "bob", "taken", map[string]string{"index.html": "b"})
	alice := h.session(t, "alice")

	res := call(t, alice, "rename_drop", map[string]any{"slug": "one", "newSlug": "taken"})
	require.True(t, res.IsError)
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(409), sc["status"])
	require.NotEmpty(t, sc["suggestions"], "a taken name answers with free ones")

	res = call(t, alice, "rename_drop", map[string]any{"slug": "one", "newSlug": "two"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "two", res.StructuredContent.(map[string]any)["slug"])

	res = call(t, alice, "set_retention", map[string]any{"slug": "two", "retention": "forever"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "forever", res.StructuredContent.(map[string]any)["retention"])

	res = call(t, alice, "set_visibility", map[string]any{"slug": "two", "visibility": "private"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "private", res.StructuredContent.(map[string]any)["visibility"], "the third value")
	res = call(t, alice, "set_visibility", map[string]any{"slug": "two", "visibility": "restricted"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "restricted", res.StructuredContent.(map[string]any)["visibility"])
	res = call(t, alice, "add_person", map[string]any{"slug": "two", "email": "bob@example.com"})
	require.False(t, res.IsError, text(res))
	require.Len(t, res.StructuredContent.(map[string]any)["items"], 1)
	res = call(t, alice, "remove_person", map[string]any{"slug": "two", "email": "bob@example.com"})
	require.False(t, res.IsError, text(res))
	require.Len(t, res.StructuredContent.(map[string]any)["items"], 0)

	res = call(t, h.session(t, "bob"), "rename_drop", map[string]any{"slug": "two", "newSlug": "three"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "no such drop", "bob may not see two, so it does not exist")
}

// Both viewer tools are declared idempotent, so a repeat call answers the list rather than the
// API's conflict or its missing grant, and only a missing drop is an error.
func TestViewerToolsAreIdempotent(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "vw", map[string]string{"index.html": "a"})
	h.setVisibility(t, "alice", "vw", "restricted")
	alice := h.session(t, "alice")

	for range 2 {
		res := call(t, alice, "add_person", map[string]any{"slug": "vw", "email": "bob@example.com"})
		require.False(t, res.IsError, text(res))
		require.Len(t, res.StructuredContent.(map[string]any)["items"], 1)
	}
	for range 2 {
		res := call(t, alice, "remove_person", map[string]any{"slug": "vw", "email": "bob@example.com"})
		require.False(t, res.IsError, text(res))
		require.Len(t, res.StructuredContent.(map[string]any)["items"], 0)
	}

	res := call(t, alice, "remove_person", map[string]any{"slug": "nope", "email": "bob@example.com"})
	require.True(t, res.IsError)
	require.Equal(t, "no such drop: nope", text(res))

	res = call(t, alice, "add_person", map[string]any{"slug": "vw", "email": "not an address"})
	require.True(t, res.IsError, "a refusal other than the conflict still reaches the agent")
	require.Contains(t, text(res), "Invalid email")
}

func TestPublishVersionAndDelete(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "pv", map[string]string{"index.html": "one"})
	h.seed2(t, "alice", "pv", map[string]string{"index.html": "two"})
	alice := h.session(t, "alice")

	res := call(t, alice, "publish_version", map[string]any{"slug": "pv", "version": 1})
	require.False(t, res.IsError, text(res))
	cur := res.StructuredContent.(map[string]any)["currentDeploy"].(map[string]any)
	require.Equal(t, float64(1), cur["version"])

	res = call(t, alice, "publish_version", map[string]any{"slug": "pv", "version": 9})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "no version 9")

	res = call(t, alice, "delete_drop", map[string]any{"slug": "pv"})
	require.False(t, res.IsError, text(res))
	_, err := h.st.Drops().GetBySlug(context.Background(), "pv")
	require.ErrorIs(t, err, store.ErrNotFound)

	res = call(t, alice, "delete_drop", map[string]any{"slug": "pv"})
	require.True(t, res.IsError)
	require.Equal(t, "no such drop: pv", text(res))
}

// A version the list named can be gone by the time the publish arrives, when the history is
// trimmed in between. The publish's 404 then names the version, not the drop, which the list has
// just shown exists.
func TestPublishVersionReadsAVanishedVersionAsNoVersion(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/drops/pv/deploys", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"D1","version":1}]}`))
	})
	mux.HandleFunc("POST /api/v1/drops/pv/deploys/D1/publish", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"title":"Not found","status":404}`))
	})
	srv := httptest.NewServer(New(Config{API: mux, PublicBaseURL: "https://drop.example.com", Version: "t", Log: discardLog()}))
	t.Cleanup(srv.Close)
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	s, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: srv.URL,
		HTTPClient: &http.Client{Transport: headerTransport{name: "alice", next: http.DefaultTransport}}}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	res := call(t, s, "publish_version", map[string]any{"slug": "pv", "version": 1})
	require.True(t, res.IsError)
	require.Equal(t, "pv has no version 1", text(res))
	require.Equal(t, float64(404), res.StructuredContent.(map[string]any)["status"])
}

func TestSetRetentionRefusesTheOldWord(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "one", map[string]string{"index.html": "a"})
	res := call(t, h.session(t, "alice"), "set_retention", map[string]any{"slug": "one", "retention": "pinned"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), `renamed to "forever"`)
}

func TestRetentionInputsDescribeForever(t *testing.T) {
	h := newHarness(t)
	tools, err := h.session(t, "alice").ListTools(context.Background(), nil)
	require.NoError(t, err)
	seen := 0
	for _, tool := range tools.Tools {
		if tool.Name != "set_retention" && tool.Name != "write_drop_files" {
			continue
		}
		b, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err)
		require.Contains(t, string(b), "forever", tool.Name)
		require.NotContains(t, string(b), "pinned", tool.Name)
		seen++
	}
	require.Equal(t, 2, seen)
}

// TestAddPersonCarriesARole: add_person takes viewer or editor, keeps the role when it is left out,
// and answers the list with each person's role (design 2026-10-04 section 10).
func TestAddPersonCarriesARole(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "crew", map[string]string{"index.html": "a"})
	alice := h.session(t, "alice")

	roleOf := func(res *mcp.CallToolResult, email string) string {
		for _, it := range res.StructuredContent.(map[string]any)["items"].([]any) {
			if p := it.(map[string]any); p["email"] == email {
				return p["role"].(string)
			}
		}
		return ""
	}
	res := call(t, alice, "add_person", map[string]any{"slug": "crew", "email": "bob@example.com", "role": "editor"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "editor", roleOf(res, "bob@example.com"))
	res = call(t, alice, "add_person", map[string]any{"slug": "crew", "email": "bob@example.com"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "editor", roleOf(res, "bob@example.com"), "left out, the role is kept")
	res = call(t, alice, "list_people", map[string]any{"slug": "crew"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "editor", roleOf(res, "bob@example.com"))
	res = call(t, alice, "add_person", map[string]any{"slug": "crew", "email": "carol@example.com", "role": "owner"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "viewer or editor")
}

// TestAddPersonAtTheCapIsAnError: a 409 from the people route is now the 200-person cap, and it has to
// reach the agent as a failure, never as an add that worked.
func TestAddPersonAtTheCapIsAnError(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "full", map[string]string{"index.html": "a"})
	for i := 0; i < store.MaxGrantsPerDrop; i++ {
		h.share(t, "alice", "full", fmt.Sprintf("p%d@example.com", i))
	}
	res := call(t, h.session(t, "alice"), "add_person", map[string]any{"slug": "full", "email": "one-more@example.com"})
	require.True(t, res.IsError, text(res))
	require.Contains(t, text(res), "200")
}

// describe_drop sets the name and the description, each only when given; an empty string clears.
func TestDescribeDrop(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "desc", map[string]string{"index.html": "<h1>x</h1>"})
	alice := h.session(t, "alice")
	res := call(t, alice, "describe_drop", map[string]any{"slug": "desc", "name": "Lunch vote", "description": "Where we eat"})
	require.False(t, res.IsError, text(res))
	drop := res.StructuredContent.(map[string]any)
	require.Equal(t, "Lunch vote", drop["name"])
	require.Equal(t, "Where we eat", drop["description"])

	res = call(t, alice, "describe_drop", map[string]any{"slug": "desc", "description": "Only this changes"})
	require.False(t, res.IsError, text(res))
	drop = res.StructuredContent.(map[string]any)
	require.Equal(t, "Lunch vote", drop["name"], "a field left out is left alone")
	require.Equal(t, "Only this changes", drop["description"])

	res = call(t, alice, "describe_drop", map[string]any{"slug": "desc", "name": ""})
	require.False(t, res.IsError, text(res))
	require.Nil(t, res.StructuredContent.(map[string]any)["name"], "an empty string clears")

	res = call(t, alice, "describe_drop", map[string]any{"slug": "desc"})
	require.True(t, res.IsError, "nothing to change is refused")
}
