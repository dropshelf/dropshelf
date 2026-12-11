package mcpserver

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// From the branch review of drop-cli.

// A poll that fails after the commit was accepted leaves the version made and its outcome unknown:
// the tool error names it, so the agent looks before it writes a second one.
func TestWriteDropFilesReportsAnAcceptedWriteWhosePollFails(t *testing.T) {
	h := newHarnessWrapped(t, overriding("GET /api/v1/deploys/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeBody(w, http.StatusInternalServerError, "application/problem+json", `{"title":"Internal error","status":500}`)
	}))
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "unknown", "type": "site", "note": "First",
		"files": []map[string]any{{"path": "index.html", "content": "u"}}})
	require.True(t, res.IsError)
	require.Contains(t, text(res), "v1 of unknown was accepted (deploy ")
	require.Contains(t, text(res), "its outcome could not be read: Internal error")
	require.Contains(t, text(res), "list_versions")
	sc := res.StructuredContent.(map[string]any)
	require.Equal(t, "unknown", sc["slug"])
	require.Equal(t, float64(1), sc["version"])
	require.NotEmpty(t, sc["deploy"])
}

// The answer names the drop the version was made in, by its id, even when the drop was renamed and
// another drop took the old name while the write ran.
func TestWriteDropFilesAnswersTheWrittenDropAfterARename(t *testing.T) {
	var h *harness
	var once sync.Once
	h = newHarnessWrapped(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/deploys/") {
				once.Do(func() {
					h.apiCall(t, "alice", "PATCH", "/api/v1/drops/before", jsonReader(t, map[string]any{"slug": "after"}), "application/json", 200)
					h.apiCall(t, "bob", "POST", "/api/v1/drops?type=site&slug=before", bytesReader(zipBytes(t, map[string]string{"index.html": "bob"})), "application/zip", 202)
				})
			}
			next.ServeHTTP(w, r)
		})
	})
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "before", "type": "site", "note": "First", "publish": true,
		"files": []map[string]any{{"path": "index.html", "content": "alice"}}})
	require.False(t, res.IsError, text(res))
	drop := res.StructuredContent.(map[string]any)["drop"].(map[string]any)
	require.Equal(t, "after", drop["slug"])
	require.Equal(t, "ALICE", drop["owner"].(map[string]any)["id"])
	require.Contains(t, text(res), "v1 of after is live at https://after.drop.example.com")
}

// A commit answered 503 is tried again: the plan holds the files the agent gave, and closing it
// would make the agent write them all again.
func TestWriteDropFilesWaitsOutABusyCommit(t *testing.T) {
	defer func(d time.Duration) { commitBusyWait = d }(commitBusyWait)
	commitBusyWait = time.Millisecond
	busy := 2
	var mu sync.Mutex
	h := newHarnessWrapped(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			hit := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/commit") && busy > 0
			if hit {
				busy--
			}
			mu.Unlock()
			if hit {
				w.Header().Set("Retry-After", "5")
				writeBody(w, http.StatusServiceUnavailable, "application/problem+json", `{"title":"Too many deploys in flight","status":503}`)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	alice := h.session(t, "alice")
	res := call(t, alice, "write_drop_files", map[string]any{"slug": "busy", "type": "site", "note": "First", "publish": true,
		"files": []map[string]any{{"path": "index.html", "content": "b"}}})
	require.False(t, res.IsError, text(res))
	require.Contains(t, text(res), "v1 of busy is live")
}
