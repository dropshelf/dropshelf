package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// seedDocs writes n documents into a drop's collection through the store, as the drop's owner.
func (f *fixture) seedDocs(t *testing.T, slugName, collection string, n int) {
	t.Helper()
	ctx := context.Background()
	drop, err := f.st.Drops().GetBySlug(ctx, slugName)
	require.NoError(t, err)
	lim := store.DocLimits{MaxCollectionsPerDrop: 50, MaxDocsPerDrop: 20000, MaxBytesPerDrop: 64 << 20, MaxDocBytes: 64 << 10}
	for i := range n {
		at := f.now.Add(time.Duration(i) * time.Second)
		_, err := f.st.Docs().Create(ctx, &store.Doc{DropID: drop.ID, Collection: collection, ID: fmt.Sprintf("%s-%d", collection, i),
			Data: json.RawMessage(fmt.Sprintf(`{"n":%d}`, i)), CreatedBy: drop.OwnerID, UpdatedBy: drop.OwnerID, CreatedAt: at, UpdatedAt: at},
			store.Actor{UserID: drop.OwnerID}, lim)
		require.NoError(t, err)
	}
}

func TestDropDBUsageExportAndWipe(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 3)
	f.seedDocs(t, "lunch", "config", 1)

	rr, body := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.EqualValues(t, 4, body["docs"])
	cols := body["collections"].([]any)
	require.Len(t, cols, 2)
	require.Equal(t, "config", cols[0].(map[string]any)["name"])
	require.NotNil(t, body["limits"])

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db", user: "bob"})
	require.Equal(t, http.StatusForbidden, rr.Code, "a viewer who is not the owner")

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/export", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "application/x-ndjson", rr.Header().Get("Content-Type"))
	lines := strings.Split(strings.TrimSpace(rr.Body.String()), "\n")
	require.Len(t, lines, 3)
	var first map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &first))
	require.Equal(t, "ALICE", first["createdBy"])
	require.NotEmpty(t, first["rev"])

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/votes", user: "admin"})
	require.Equal(t, http.StatusNoContent, rr.Code, "an admin may wipe")
	rr, body = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.EqualValues(t, 1, body["docs"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/_x/export", user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code, "a collection name is checked")
}

func TestShareACollection(t *testing.T) {
	f := newFixture(t)
	var buf bytes.Buffer
	f.deps.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	f.h = New(f.deps)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 2)
	shared := func() map[string]bool {
		t.Helper()
		rr, body := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db", user: "alice"})
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		out := map[string]bool{}
		for _, c := range body["collections"].([]any) {
			m := c.(map[string]any)
			out[m["name"].(string)] = m["shared"].(bool)
		}
		return out
	}
	require.Equal(t, map[string]bool{"votes": false}, shared(), "shared is always there, false by default")

	rr, _ := f.do(t, call{method: "PUT", path: "/api/v1/drops/lunch/db/items/shared", user: "bob", contentType: "application/json"})
	require.Equal(t, http.StatusForbidden, rr.Code, "a member who can only open the drop may not open up its data")
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/drops/lunch/db/_x/shared", user: "alice", contentType: "application/json"})
	require.Equal(t, http.StatusBadRequest, rr.Code, "a collection name is checked")

	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/drops/lunch/db/items/shared", user: "alice", contentType: "application/json"})
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/drops/lunch/db/items/shared", user: "alice", contentType: "application/json"})
	require.Equal(t, http.StatusNoContent, rr.Code, "again is fine")
	require.Equal(t, map[string]bool{"items": true, "votes": false}, shared(), "a shared collection is listed before it holds a document")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/items/shared", user: "admin"})
	require.Equal(t, http.StatusNoContent, rr.Code, "an admin may take it back")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/items/shared", user: "alice"})
	require.Equal(t, http.StatusNoContent, rr.Code)
	require.Equal(t, map[string]bool{"votes": false}, shared())

	var events []string
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if e, _ := rec["event"].(string); strings.HasPrefix(e, "drop.db.") {
			require.Equal(t, "items", rec["details"].(map[string]any)["collection"])
			events = append(events, e)
		}
	}
	require.Equal(t, []string{"drop.db.share", "drop.db.unshare"}, events, "each change is an event once; a repeat that changes nothing is none")
}

func TestDropDBRoutesAreOffWithTheSwitch(t *testing.T) {
	f := newFixture(t)
	f.deps.Instance.Platform.DB = PlatformDBRepr{Enabled: false}
	f.h = New(f.deps)
	f.deployDrop(t, "alice", "lunch")
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Contains(t, rr.Body.String(), "this instance does not enable the drop database")
}

func TestWipeIsAnEvent(t *testing.T) {
	f := newFixture(t)
	var buf bytes.Buffer
	f.deps.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	f.h = New(f.deps)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 2)
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/votes", user: "alice"})
	require.Equal(t, http.StatusNoContent, rr.Code)
	var wipe map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if rec["event"] == "drop.db.wipe" {
			wipe = rec
		}
	}
	require.NotNil(t, wipe, "the wipe is an audit event")
	require.Equal(t, "lunch", wipe["target"])
	require.Equal(t, "ALICE", wipe["actor"])
	require.Equal(t, map[string]any{"type": "site", "collection": "votes", "docs": float64(2)}, wipe["details"])
}

// exportFailing makes the store's export fail after `after` documents, the way a database that goes
// away mid-read does.
type exportFailing struct {
	store.DocRepo
	after int
}

func (e exportFailing) Export(ctx context.Context, dropID, collection string, fn func(*store.Doc) error) error {
	n := 0
	return e.DocRepo.Export(ctx, dropID, collection, func(d *store.Doc) error {
		if n == e.after {
			return errors.New("the database went away")
		}
		n++
		return fn(d)
	})
}

type storeWithDocs struct {
	store.Store
	docs store.DocRepo
}

func (s storeWithDocs) Docs() store.DocRepo { return s.docs }

// deadlineRecorder records the write deadlines a handler sets through http.ResponseController.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.deadlines = append(d.deadlines, t)
	return nil
}

func exportRequest() *http.Request {
	req := httptest.NewRequest("GET", origin+"/api/v1/drops/lunch/db/votes/export", nil)
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Origin", origin)
	return req
}

// A download that stops being read must fail its write rather than hold the export's database
// connection open: every line is written under a deadline, as the other streaming routes are.
func TestExportWritesUnderADeadline(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 3)
	rr := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	before := time.Now()
	f.h.ServeHTTP(rr, exportRequest())
	require.Equal(t, http.StatusOK, rr.Code)
	require.Len(t, rr.deadlines, 3, "one deadline per line")
	for _, d := range rr.deadlines {
		require.True(t, d.After(before), "a deadline in the future")
	}
}

// An export is what an owner takes before a wipe, so a failure must never look like a complete
// file: before the first line it is a problem, after it the transfer is cut off.
func TestAFailedExportNeverLooksComplete(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 3)
	real := f.deps.Store
	deps := f.deps
	deps.Store = storeWithDocs{Store: real, docs: exportFailing{DocRepo: real.Docs(), after: 0}}
	h := New(deps)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, exportRequest())
	require.Equal(t, http.StatusInternalServerError, rr.Code, "a failure before the first line is a problem, not an empty file")
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))

	deps.Store = storeWithDocs{Store: real, docs: exportFailing{DocRepo: real.Docs(), after: 1}}
	h = New(deps)
	require.PanicsWithValue(t, http.ErrAbortHandler, func() { h.ServeHTTP(httptest.NewRecorder(), exportRequest()) },
		"a failure after the first line aborts the transfer, so the client sees it incomplete")

	// An empty collection is still an empty file.
	req := exportRequest()
	req.URL.Path = "/api/v1/drops/lunch/db/nothing/export"
	rr = httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "application/x-ndjson", rr.Header().Get("Content-Type"))
	require.Empty(t, rr.Body.String())
}
