package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The tools for a version's files (design 2026-11-11 section 8.2).

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func liveVersionID(t *testing.T, h *harness, slug string) string {
	t.Helper()
	d, err := h.st.Drops().GetBySlug(context.Background(), slug)
	require.NoError(t, err)
	require.NotNil(t, d.CurrentDeployID)
	return *d.CurrentDeployID
}

func TestWriteDropFilesCreatesADrop(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "fresh", "type": "site", "note": "First version",
		"files": []map[string]any{{"path": "index.html", "content": "<h1>hi</h1>"}}})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, true, out["published"])
	require.Equal(t, float64(1), out["version"])
	require.Equal(t, "https://fresh.drop.example.com", out["drop"].(map[string]any)["url"])
	require.Contains(t, text(res), "live")
}

func TestWriteDropFilesFixesOneFile(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "fixme", map[string]string{"index.html": "<h1>typo</h1>", "app.js": "run()", "style.css": "body{}"})
	alice := h.session(t, "alice")
	base := liveVersionID(t, h, "fixme")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "fixme", "base": base, "note": "Fixed the header typo",
		"files": []map[string]any{{"path": "index.html", "content": "<h1>fixed</h1>"}}, "deleted": []string{"style.css"}})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, false, out["published"], "a write to an existing drop is a draft unless it asks")
	require.Equal(t, "https://v2--fixme.drop.example.com", out["previewUrl"])

	res = call(t, alice, "list_drop_files", map[string]any{"slug": "fixme", "version": 2})
	require.False(t, res.IsError, text(res))
	files := map[string]string{}
	for _, f := range res.StructuredContent.(map[string]any)["files"].([]any) {
		m := f.(map[string]any)
		files[m["path"].(string)] = m["sha256"].(string)
	}
	require.Equal(t, map[string]string{"index.html": sha("<h1>fixed</h1>"), "app.js": sha("run()")}, files)
}

func TestWriteDropFilesRequiresANote(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "nonote", "type": "site", "files": []map[string]any{{"path": "index.html", "content": "x"}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "note")
}

func TestWriteDropFilesHeldWhenLiveMoved(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "moved", map[string]string{"index.html": "one", "data.js": "d1"})
	base := liveVersionID(t, h, "moved")
	h.seed2(t, "alice", "moved", map[string]string{"index.html": "one", "data.js": "d2"})
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "moved", "base": base, "note": "Mine", "publish": true,
		"files": []map[string]any{{"path": "index.html", "content": "mine"}}})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, false, out["published"])
	held := out["held"].(map[string]any)
	require.Equal(t, []any{map[string]any{"path": "data.js", "change": "modified"}}, held["changed"])
	require.Equal(t, []any{"index.html"}, held["yours"])
	require.NotEmpty(t, out["deploy"])
	require.Contains(t, text(res), "published since")
}

func TestWriteDropFilesByHashSendsNoBytes(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "byhash", map[string]string{"index.html": "one"})
	base := liveVersionID(t, h, "byhash")
	alice := h.session(t, "alice")
	big := strings.Repeat("chart data ", 100)
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "byhash", "base": base, "note": "Chart",
		"files": []map[string]any{{"path": "chart.js", "content": big}}})
	require.False(t, res.IsError, text(res))
	// The draft holds chart.js; a second write names it by hash and sends no bytes.
	res = call(t, alice, "write_drop_files", map[string]any{"slug": "byhash", "base": base, "note": "Chart again, page too",
		"files": []map[string]any{{"path": "chart.js", "sha256": sha(big), "size": len(big)}, {"path": "index.html", "content": "two"}}})
	require.False(t, res.IsError, text(res))
	// A hash nothing holds asks for the content.
	res = call(t, alice, "write_drop_files", map[string]any{"slug": "byhash", "base": base, "note": "Unknown",
		"files": []map[string]any{{"path": "other.js", "sha256": sha("never sent"), "size": 10}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "other.js")
}

func TestReadDropFilesSkipsBinaryAndLargeFiles(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "reading", map[string]string{"index.html": "<h1>read me</h1>", "logo.png": "\x89PNG\x00\xff\xfe", "big.txt": strings.Repeat("a", 257<<10)})
	alice := h.session(t, "alice")
	res := call(t, alice, "read_drop_files", map[string]any{"slug": "reading", "paths": []string{"index.html", "logo.png", "big.txt", "nope.txt"}})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, []any{map[string]any{"path": "index.html", "content": "<h1>read me</h1>"}}, out["files"])
	reasons := map[string]string{}
	for _, s := range out["skipped"].([]any) {
		m := s.(map[string]any)
		reasons[m["path"].(string)] = m["reason"].(string)
	}
	require.Contains(t, reasons["logo.png"], "not UTF-8 text")
	require.Contains(t, reasons["big.txt"], "256 KB")
	require.Contains(t, reasons["nope.txt"], "not in")

	many := make([]string, 21)
	for i := range many {
		many[i] = "index.html"
	}
	res = call(t, alice, "read_drop_files", map[string]any{"slug": "reading", "paths": many})
	require.True(t, res.IsError, "at most 20 paths")
}

func TestListDropFilesShowsHashes(t *testing.T) {
	h := newHarness(t)
	h.seed(t, "alice", "listed", map[string]string{"index.html": "<h1>x</h1>"})
	alice := h.session(t, "alice")
	res := call(t, alice, "list_drop_files", map[string]any{"slug": "listed"})
	require.False(t, res.IsError, text(res))
	out := res.StructuredContent.(map[string]any)
	require.Equal(t, float64(1), out["version"], "the live version by default")
	f := out["files"].([]any)[0].(map[string]any)
	require.Equal(t, "index.html", f["path"])
	require.Equal(t, sha("<h1>x</h1>"), f["sha256"])
	require.Equal(t, float64(len("<h1>x</h1>")), f["size"])
}

func TestGetTypeGuide(t *testing.T) {
	h := newHarness(t)
	alice := h.session(t, "alice")
	res := call(t, alice, "get_type_guide", map[string]any{"type": "site"})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "# Sites")
	require.Contains(t, text(res), "Back up before a risky publish")
	res = call(t, alice, "get_type_guide", map[string]any{"type": "deck"})
	require.True(t, res.IsError)
}
