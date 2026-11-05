package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// withDBLimits gives the fixture the full set of database limits; the default fixture names only
// maxDocsPerDrop, and an import is checked against all of them.
func (f *fixture) withDBLimits(l PlatformDBLimitsRepr) *fixture {
	f.deps.Instance.Platform.DB = PlatformDBRepr{Enabled: true, Limits: &l}
	f.h = New(f.deps)
	return f
}

var testDBLimits = PlatformDBLimitsRepr{MaxCollectionsPerDrop: 50, MaxDocsPerDrop: 20000, MaxDocsPerMemberPerDrop: 5000,
	MaxDocBytes: 64 << 10, MaxBytesPerDrop: 64 << 20, MaxImportBytes: 1 << 20}

func importCall(user, slug, collection, query, body string) call {
	path := "/api/v1/drops/" + slug + "/db/" + collection + "/import"
	if query != "" {
		path += "?" + query
	}
	return call{method: "POST", path: path, user: user, body: body, contentType: "application/x-ndjson"}
}

// An export imported straight back changes nothing, a transformed export replaces, and the report
// says so (goal 1).
func TestImportRoundTripsAnExport(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 3)

	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/export", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	export := rr.Body.String()

	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", export))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, true, report["applied"])
	require.EqualValues(t, 3, report["unchanged"])

	changed := strings.ReplaceAll(export, `"n":`, `"m":`)
	rr, report = f.do(t, importCall("alice", "lunch", "votes", "dryRun=true", changed))
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, false, report["applied"])
	require.EqualValues(t, 3, report["replaced"])
	rr, report = f.do(t, importCall("alice", "lunch", "votes", "", changed))
	require.Equal(t, http.StatusOK, rr.Code)
	require.EqualValues(t, 3, report["replaced"])
	rr, report = f.do(t, importCall("alice", "lunch", "votes", "", changed))
	require.Equal(t, http.StatusOK, rr.Code, "an applied import is safe to rerun")
	require.EqualValues(t, 3, report["unchanged"])
	require.EqualValues(t, 3, report["after"].(map[string]any)["docs"])
	require.EqualValues(t, 20000, report["limits"].(map[string]any)["docs"])
}

// Review Focus 2 and 3: CRLF, blank lines and no trailing newline parse; a repeated id and a bad
// line are numbered as in the file, and nothing is written.
func TestImportNumbersItsLines(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	body := "{\"id\":\"a\",\"x\":1}\r\n\r\n{\"id\":\"a\",\"x\":2}\r\n[1]\r\n{\"rev\":4}\r\n{\"id\":\"_bad\"}"
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", body))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	errs := report["errors"].([]any)
	require.Len(t, errs, 4)
	require.Equal(t, map[string]any{"line": float64(3), "reason": "id a is also on line 1"}, errs[0])
	require.Equal(t, map[string]any{"line": float64(4), "reason": "not a JSON object"}, errs[1])
	require.Equal(t, map[string]any{"line": float64(5), "reason": "rev without id"}, errs[2])
	require.Equal(t, map[string]any{"line": float64(6), "reason": "id is not a valid document id"}, errs[3])
	require.EqualValues(t, 4, report["errorsTotal"])
	rr, body2 := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.EqualValues(t, 0, body2["docs"])

	rr, report = f.do(t, importCall("alice", "lunch", "votes", "", "{\"x\":1}\n{\"x\":2}"))
	require.Equal(t, http.StatusOK, rr.Code, "lines without an id get one, and the last line needs no newline")
	require.EqualValues(t, 2, report["created"])
}

func TestImportConflictsAndForce(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 1)
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/export", user: "alice"})
	line := strings.TrimSpace(rr.Body.String())
	// Someone writes after the read.
	ctx := context.Background()
	drop, err := f.st.Drops().GetBySlug(ctx, "lunch")
	require.NoError(t, err)
	_, err = f.st.Docs().Patch(ctx, drop.ID, "votes", "votes-0", json.RawMessage(`{"n":7}`), store.Actor{UserID: "ALICE"}, f.now, store.DocLimits{MaxDocBytes: 1 << 16, MaxBytesPerDrop: 1 << 20})
	require.NoError(t, err)
	changed := strings.Replace(line, `"n":0`, `"n":5`, 1)

	rr, _ = f.do(t, importCall("alice", "lunch", "votes", "dryRun=true", changed))
	require.Equal(t, http.StatusConflict, rr.Code, "a dry run answers what the import would")
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", changed))
	require.Equal(t, http.StatusConflict, rr.Code)
	c := report["conflicts"].([]any)[0].(map[string]any)
	require.Equal(t, "votes-0", c["id"])
	rr, _ = f.do(t, importCall("alice", "lunch", "votes", "force=true", changed))
	require.Equal(t, http.StatusOK, rr.Code)
	rr, _ = f.do(t, importCall("alice", "lunch", "votes", "force=maybe", changed))
	require.Equal(t, http.StatusBadRequest, rr.Code)
}

// An owner's import keeps the line's author; an editor's makes the editor the author and counts it.
func TestImportAuthorsFollowTheImporter(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.grant(t, "lunch", "bob@example.com", store.RoleEditor)
	line := `{"id":"x","createdBy":"ADMIN","createdAt":"2026-01-02T03:04:05.000Z","v":1}`

	rr, report := f.do(t, importCall("bob", "lunch", "votes", "", line))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.EqualValues(t, 1, report["authoredByYou"])
	drop, err := f.st.Drops().GetBySlug(context.Background(), "lunch")
	require.NoError(t, err)
	got, err := f.st.Docs().Get(context.Background(), drop.ID, "votes", "x")
	require.NoError(t, err)
	require.Equal(t, "BOB", got.CreatedBy)

	rr, _ = f.do(t, importCall("alice", "lunch", "votes", "", strings.Replace(line, `"x"`, `"y"`, 1)))
	require.Equal(t, http.StatusOK, rr.Code)
	got, err = f.st.Docs().Get(context.Background(), drop.ID, "votes", "y")
	require.NoError(t, err)
	require.Equal(t, "ADMIN", got.CreatedBy, "the owner keeps the author")
	require.Equal(t, 2026, got.CreatedAt.Year())
}

func TestImportLimitsAndAccess(t *testing.T) {
	l := testDBLimits
	l.MaxImportBytes = 64
	l.MaxDocsPerDrop = 2
	f := newFixture(t).withDBLimits(l)
	f.deployDrop(t, "alice", "lunch")

	rr, _ := f.do(t, importCall("alice", "lunch", "votes", "", strings.Repeat(`{"x":1}`+"\n", 20)))
	require.Equal(t, http.StatusRequestEntityTooLarge, rr.Code)
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", "{}\n{}\n{}"))
	require.Equal(t, http.StatusInsufficientStorage, rr.Code)
	require.Equal(t, "docs", report["quota"])
	rr, _ = f.do(t, importCall("bob", "lunch", "votes", "", "{}"))
	require.Equal(t, http.StatusForbidden, rr.Code, "a member who may not edit the drop")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/lunch/db/votes/import", user: "alice", body: "{}", contentType: "text/plain"})
	require.Equal(t, http.StatusUnsupportedMediaType, rr.Code)

	f.deps.Instance.Platform.DB = PlatformDBRepr{Enabled: false}
	f.h = New(f.deps)
	rr, _ = f.do(t, importCall("alice", "lunch", "votes", "", "{}"))
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestImportIsAnEventUnlessDry(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	var buf bytes.Buffer
	f.deps.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	f.h = New(f.deps)
	f.deployDrop(t, "alice", "lunch")
	f.do(t, importCall("alice", "lunch", "votes", "dryRun=true", "{}"))
	f.do(t, importCall("alice", "lunch", "votes", "", "{}"))
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if rec["event"] == "drop.db.import" {
			events = append(events, rec)
		}
	}
	require.Len(t, events, 1, "the dry run is not logged")
	d := events[0]["details"].(map[string]any)
	require.Equal(t, "votes", d["collection"])
	require.Equal(t, true, d["applied"])
	require.EqualValues(t, 1, d["created"])
}

// Content Go's JSON accepts and Postgres's jsonb refuses is a line error, never a 500 for the whole
// import; a leading byte order mark is not.
func TestImportRefusesWhatTheStoreCannotHold(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	body := "\xEF\xBB\xBF{\"id\":\"ok\"}\n{\"s\":\"a\\u0000b\"}\n{\"s\":\"\xff\"}\n{\"n\":1e1000000}\n{\"deep\":{\"s\":\"\\u0000\"}}\n{\"n\":1e-20000}\n{\"n\":0.0,\"m\":-0e5}"
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", body))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	reasons := map[float64]string{}
	for _, e := range report["errors"].([]any) {
		m := e.(map[string]any)
		reasons[m["line"].(float64)] = m["reason"].(string)
	}
	require.Equal(t, map[float64]string{2: "a string holds a NUL character", 3: "not valid UTF-8", 4: "a number too large or too small to store", 5: "a string holds a NUL character",
		6: "a number too large or too small to store"}, reasons, "line 7's zeros are fine")
}

// A dry run with a line that does not parse still answers what the store would refuse.
func TestImportReportsStoreErrorsBesideParseErrors(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.grant(t, "lunch", "bob@example.com", store.RoleEditor)
	rr, report := f.do(t, importCall("bob", "lunch", "votes", "dryRun=true", "{\"x\":1}\n[1]\n{\"id\":\"ALICE\"}"))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	errs := report["errors"].([]any)
	require.Len(t, errs, 2)
	require.Equal(t, float64(2), errs[0].(map[string]any)["line"])
	require.Equal(t, map[string]any{"line": float64(3), "reason": "the id is another member's user id"}, errs[1])
	require.Equal(t, false, report["applied"])
}

// An export of an empty collection is an empty file, and importing it back changes nothing, so a
// scripted export and restore works for every collection (goal 1).
func TestImportOfAnEmptyExportChangesNothing(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/export", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Empty(t, rr.Body.String())
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", rr.Body.String()))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.EqualValues(t, 0, report["created"])
	rr, _ = f.do(t, importCall("alice", "lunch", "votes", "", "\n\n"))
	require.Equal(t, http.StatusOK, rr.Code)
}

// A refused import's audit event says why.
func TestARefusedImportsEventNamesTheQuota(t *testing.T) {
	l := testDBLimits
	l.MaxDocsPerDrop = 1
	f := newFixture(t).withDBLimits(l)
	var buf bytes.Buffer
	f.deps.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	f.h = New(f.deps)
	f.deployDrop(t, "alice", "lunch")
	rr, _ := f.do(t, importCall("alice", "lunch", "votes", "", "{}\n{}"))
	require.Equal(t, http.StatusInsufficientStorage, rr.Code)
	var details map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if rec["event"] == "drop.db.import" {
			details = rec["details"].(map[string]any)
		}
	}
	require.Equal(t, "docs", details["quota"])
}

// A NUL in a top-level key is refused like one in a value, and a lone surrogate, which JavaScript
// writes for a cut emoji, is stored as U+FFFD rather than failing the import.
func TestImportHandlesKeysAndLoneSurrogates(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", "{\"id\":\"k1\",\"a\\u0000b\":1}"))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	require.Equal(t, "a string holds a NUL character", report["errors"].([]any)[0].(map[string]any)["reason"])

	rr, _ = f.do(t, importCall("alice", "lunch", "votes", "", "{\"id\":\"s1\",\"x\":\"cut \\ud83d\",\"\\udc00\":1}"))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	drop, err := f.st.Drops().GetBySlug(context.Background(), "lunch")
	require.NoError(t, err)
	got, err := f.st.Docs().Get(context.Background(), drop.ID, "votes", "s1")
	require.NoError(t, err)
	require.JSONEq(t, `{"x":"cut \ufffd","\ufffd":1}`, string(got.Data))
}

// Keeping authors is CanAdminister's, so an admin who does not own the drop keeps them too, and an
// editor whose line names the editor is not counted as reattributed.
func TestImportAuthorsForAnAdminAndAnEditorsOwnLines(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.grant(t, "lunch", "bob@example.com", store.RoleEditor)
	drop, err := f.st.Drops().GetBySlug(context.Background(), "lunch")
	require.NoError(t, err)

	rr, _ := f.do(t, importCall("admin", "lunch", "votes", "", `{"id":"a1","createdBy":"BOB"}`))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	got, err := f.st.Docs().Get(context.Background(), drop.ID, "votes", "a1")
	require.NoError(t, err)
	require.Equal(t, "BOB", got.CreatedBy, "an admin who is not the owner keeps the line's author")

	rr, report := f.do(t, importCall("bob", "lunch", "votes", "", `{"id":"b1","createdBy":"BOB"}`))
	require.Equal(t, http.StatusOK, rr.Code)
	require.EqualValues(t, 0, report["authoredByYou"], "the editor's own line is not reattributed")
}

func TestImportRefusesMalformedAuthorFields(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	rr, report := f.do(t, importCall("alice", "lunch", "votes", "", "{\"id\":\"a\",\"createdAt\":\"yesterday\"}\n{\"id\":\"b\",\"createdBy\":7}"))
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	errs := report["errors"].([]any)
	require.Equal(t, map[string]any{"line": float64(1), "reason": "createdAt is not an RFC 3339 time"}, errs[0])
	require.Equal(t, map[string]any{"line": float64(2), "reason": "createdBy is not a string"}, errs[1])
}
