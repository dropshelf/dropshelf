package mcpserver

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// dropHost stands in for the drop hosts' handler: it records what it was sent and answers by path.
type dropHost struct {
	mu   sync.Mutex
	seen []string
}

func (d *dropHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	d.mu.Lock()
	d.seen = append(d.seen, r.Method+" "+r.Host+r.URL.RequestURI()+" auth="+r.Header.Get("Authorization")+" type="+r.Header.Get("Content-Type")+" body="+string(body))
	d.mu.Unlock()
	switch r.URL.Path {
	case "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<h1>"+r.Host+"</h1>")
	case "/_dropshelf/me":
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ALICE"}`)
	case "/big":
		_, _ = io.WriteString(w, strings.Repeat("é", maxFetchBody))
	case "/text-then-bytes":
		// Text past the cut, then bytes that are not: only what is kept is judged.
		_, _ = io.WriteString(w, strings.Repeat("a", maxFetchBody+10))
		_, _ = w.Write([]byte{0xff, 0xfe})
	case "/logo.png":
		_, _ = w.Write([]byte{0x89, 0x50, 0xff, 0xfe})
	case "/old":
		http.Redirect(w, r, "/new", http.StatusFound)
	case "/_dropshelf/db/items":
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"title":"Forbidden"}`)
	default:
		http.NotFound(w, r)
	}
}

func (d *dropHost) last() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seen[len(d.seen)-1]
}

// TestFetchFromDropAsksTheDropsOwnAddressAsTheCaller: the page and the platform routes, as the
// token's owner, on the live drop and on a draft's preview (MCP loop run one, 2026-11-24: a fixer
// published a version it had no way to open).
func TestFetchFromDropAsksTheDropsOwnAddressAsTheCaller(t *testing.T) {
	host := &dropHost{}
	h := newHarnessOpts(t, harnessOpts{drops: host})
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	alice := h.session(t, "alice")

	res := call(t, alice, "fetch_from_drop", map[string]any{"slug": "board"})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "GET / on board answered 200 OK", text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, "<h1>board.drop.example.com</h1>", out["body"])
	require.Equal(t, "text/html; charset=utf-8", out["contentType"])
	require.Equal(t, "https://board.drop.example.com/", out["url"])
	require.Equal(t, "GET board.drop.example.com/ auth=Bearer alice type= body=", host.last(), "the caller's own token, and nothing else of the agent's")

	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/_dropshelf/me?x=1"})
	require.Equal(t, `{"id":"ALICE"}`, res.StructuredContent.(map[string]any)["body"])
	require.Contains(t, host.last(), "GET board.drop.example.com/_dropshelf/me?x=1 ")

	// A body makes it a POST of JSON, and a refusal is an answer, not a failed tool.
	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/_dropshelf/db/items", "body": `{"text":"x"}`})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "POST /_dropshelf/db/items on board answered 403 Forbidden", text(res))
	require.Equal(t, float64(403), res.StructuredContent.(map[string]any)["status"])
	require.Contains(t, host.last(), `POST board.drop.example.com/_dropshelf/db/items auth=Bearer alice type=application/json body={"text":"x"}`)
	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/_dropshelf/db/items/1", "method": "delete"})
	require.False(t, res.IsError, text(res))
	require.Contains(t, host.last(), "DELETE board.drop.example.com/_dropshelf/db/items/1 ")
	require.Contains(t, host.last(), " type= ", "a delete says nothing about a body it does not have")
	// A write with no body still says JSON, which the platform's write routes require.
	call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/_dropshelf/db/items/1", "method": "PUT"})
	require.Contains(t, host.last(), "PUT board.drop.example.com/_dropshelf/db/items/1 auth=Bearer alice type=application/json body=")

	// A version that is not live is asked at its preview address, and the live one, named by its
	// number, at the drop's own.
	h.seed2(t, "alice", "board", map[string]string{"index.html": "b"})
	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "version": 1})
	require.False(t, res.IsError, text(res))
	require.Equal(t, "<h1>v1--board.drop.example.com</h1>", res.StructuredContent.(map[string]any)["body"])
	require.Equal(t, "https://v1--board.drop.example.com/", res.StructuredContent.(map[string]any)["url"])
	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "version": 2})
	require.Equal(t, "<h1>board.drop.example.com</h1>", res.StructuredContent.(map[string]any)["body"])
	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "version": 9})
	require.True(t, res.IsError)
	require.Equal(t, "board has no version 9: list_versions shows its versions", text(res))
}

func TestFetchFromDropBoundsWhatItAnswersAndWhereItGoes(t *testing.T) {
	host := &dropHost{}
	h := newHarnessOpts(t, harnessOpts{drops: host})
	h.seed(t, "alice", "board", map[string]string{"index.html": "a"})
	alice := h.session(t, "alice")

	res := call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/big"})
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, true, out["truncated"])
	require.Equal(t, strings.Repeat("é", maxFetchBody/2), out["body"], "cut on a character")
	require.Contains(t, text(res), "the first 65536 of 131072 bytes are shown")

	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/text-then-bytes"})
	out = res.StructuredContent.(map[string]any)
	require.Equal(t, strings.Repeat("a", maxFetchBody), out["body"])
	require.Equal(t, true, out["truncated"])

	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/logo.png"})
	out = res.StructuredContent.(map[string]any)
	require.NotContains(t, out, "body")
	require.Equal(t, "the body is 4 bytes that are not text", out["bodyOmitted"])

	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/old"})
	out = res.StructuredContent.(map[string]any)
	require.Equal(t, float64(302), out["status"], "a redirect is the answer, not followed")
	require.Equal(t, "/new", out["location"])

	before := len(host.seen)
	for _, bad := range []string{"https://evil.example/x", "//evil.example/x", "me", `/a\b`, "/a\x01b", "/" + strings.Repeat("a", 2048)} {
		res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": bad})
		require.True(t, res.IsError, bad)
		require.Contains(t, text(res), "is not a path on the drop's own address", bad)
	}
	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "board", "path": "/_dropshelf/db/items/_events"})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "is a live stream")
	res = call(t, alice, "fetch_from_drop", map[string]any{"slug": "nope"})
	require.True(t, res.IsError)
	require.Equal(t, "no such drop: nope", text(res))
	// Bob cannot see alice's private drop, so nothing is sent for him: the API's answer comes first.
	h.setVisibility(t, "alice", "board", "private")
	res = call(t, h.session(t, "bob"), "fetch_from_drop", map[string]any{"slug": "board"})
	require.True(t, res.IsError)
	require.Equal(t, "no such drop: board", text(res))
	require.Len(t, host.seen, before, "none of these reached the drop host")
}

// Without the drop hosts' handler there is no such tool, rather than one that cannot work.
func TestFetchFromDropIsServedOnlyWithADropHost(t *testing.T) {
	h := newHarness(t)
	res, err := h.session(t, "alice").ListTools(t.Context(), nil)
	require.NoError(t, err)
	for _, tl := range res.Tools {
		require.NotEqual(t, "fetch_from_drop", tl.Name)
	}
}
