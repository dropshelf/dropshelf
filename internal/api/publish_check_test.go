package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// The publish check over the API (design 2026-11-11 sections 6.6 and 6.9).

// redeployOn uploads files as a new version of slug built on base; publish false makes a draft.
func (f *fixture) redeployOn(t *testing.T, user, slug, base string, publish bool, files map[string]string) string {
	t.Helper()
	path := "/api/v1/drops/" + slug + "/deploys?base=" + base
	if !publish {
		path += "&publish=false"
	}
	rr, out := f.do(t, call{method: "POST", path: path, user: user, body: zipOf(t, files), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	return out["deploy"].(map[string]any)["id"].(string)
}

func TestPublishRefusalCarriesWhoWhatAndWhich(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "lm")
	mine := f.redeployOn(t, "alice", "lm", v1, false, map[string]string{"index.html": "<h1>lm</h1>", "chart.js": "mine"})
	theirs := f.redeployOn(t, "alice", "lm", v1, false, map[string]string{"index.html": "<h1>lm</h1>", "data.js": "theirs"})
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/lm/deploys/" + theirs + "/publish", user: "alice", contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/lm/deploys/" + mine + "/publish", user: "alice", contentType: "application/json"})
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Equal(t, "Live version moved on", out["title"])
	live := out["live"].(map[string]any)
	require.Equal(t, theirs, live["deploy"])
	require.Equal(t, float64(3), live["version"])
	require.Equal(t, "ALICE", live["by"])
	require.NotEmpty(t, live["at"])
	require.Equal(t, v1, out["root"])
	require.Equal(t, []any{map[string]any{"path": "data.js", "change": "added"}}, out["changed"])
	require.Equal(t, []any{"chart.js"}, out["yours"])
}

func TestPublishWithForce(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "forced")
	mine := f.redeployOn(t, "alice", "forced", v1, false, map[string]string{"index.html": "mine"})
	f.redeployOn(t, "alice", "forced", v1, true, map[string]string{"index.html": "theirs"})
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/forced/deploys/" + mine + "/publish?force=true", user: "alice", contentType: "application/json"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/forced", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, mine, out["currentDeploy"].(map[string]any)["id"])
}

func TestRedeployWithoutBaseIsRefused(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "nobase")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/nobase/deploys", user: "alice", noBase: true,
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	require.Equal(t, "Missing base", out["title"])
	require.Contains(t, out["detail"], v1, "the detail names the live version to build on")
}

// failingBody fails the test if anything reads it.
type failingBody struct{ t *testing.T }

func (b failingBody) Read([]byte) (int, error) {
	b.t.Error("the body was read")
	return 0, io.EOF
}

func TestRedeployOnAStaleBaseIsRefusedBeforeTheBodyIsRead(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "stale")
	f.redeployOn(t, "alice", "stale", v1, true, map[string]string{"index.html": "v2"})
	req := httptest.NewRequest("POST", origin+"/api/v1/drops/stale/deploys?base="+v1, failingBody{t})
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/zip")
	req.ContentLength = 100
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
}

func TestRedeployAsADraftOnAStaleBaseIsAccepted(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "stale-draft")
	f.redeployOn(t, "alice", "stale-draft", v1, true, map[string]string{"index.html": "v2"})
	f.redeployOn(t, "alice", "stale-draft", v1, false, map[string]string{"index.html": "v3"})
}

func TestVersionListShowsBaseRootAndPublishable(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "listed")
	d := f.redeployOn(t, "alice", "listed", v1, false, map[string]string{"index.html": "d"})
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/listed/deploys", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	draft, first := items[0].(map[string]any), items[1].(map[string]any)
	require.Equal(t, d, draft["id"])
	require.Equal(t, v1, draft["base"])
	require.Equal(t, v1, draft["root"])
	require.Equal(t, true, draft["publishable"])
	_, hasBase := first["base"]
	require.False(t, hasBase, "a first version has no base")
	require.Equal(t, false, first["publishable"], "the live version is not publishable")

	f.redeployOn(t, "alice", "listed", v1, true, map[string]string{"index.html": "moved"})
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/listed/deploys", user: "alice"})
	for _, it := range out["items"].([]any) {
		v := it.(map[string]any)
		if v["id"] == d {
			require.Equal(t, false, v["publishable"], "a draft built on a version no longer live is not publishable now")
		}
		if v["id"] == v1 {
			require.Equal(t, true, v["publishable"], "a version that was live always is (a rollback)")
		}
	}
}

func TestAHeldVersionSaysWhatHeldIt(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	v1 := f.deployDrop(t, "alice", "heldup")
	d := f.redeployOn(t, "alice", "heldup", v1, false, map[string]string{"index.html": "mine"})
	theirs := f.redeployOn(t, "alice", "heldup", v1, true, map[string]string{"index.html": "theirs"})
	// A version asked to go live and kept as a draft carries the version that held it.
	row, err := f.st.Deploys().Get(ctx, d)
	require.NoError(t, err)
	row.HeldBy = &theirs
	require.NoError(t, f.st.Deploys().Update(ctx, row))

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/deploys/" + d, user: "alice"})
	require.Equal(t, 200, rr.Code)
	held := out["held"].(map[string]any)
	require.Equal(t, theirs, held["live"].(map[string]any)["deploy"])
	require.Equal(t, []any{"index.html"}, held["yours"])

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + theirs, user: "alice"})
	require.Equal(t, 200, rr.Code)
	_, has := out["held"]
	require.False(t, has, "a version that went live was held by nothing")
}

func TestATicketForAnExistingDropNeedsABase(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "ticketed")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/upload-tickets", user: "alice", body: `{"slug":"ticketed"}`, contentType: "application/json", noBase: true})
	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	require.Equal(t, "Missing base", out["title"])
}

func TestATicketCarriesTypeBaseAndNoteToItsVersion(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "carried")
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/upload-tickets", user: "alice",
		body: `{"slug":"carried","base":"` + v1 + `","note":"From a ticket"}`, contentType: "application/json"})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	ticket := out["ticket"].(string)
	up, _ := f.doWithHeaders(t, call{method: "POST", path: UploadPath, contentType: "application/zip", noOrigin: true,
		body: zipOf(t, map[string]string{"index.html": "t"})}, map[string]string{UploadTicketHeader: ticket})
	require.Equal(t, 202, up.Code, up.Body.String())
	f.svc.Wait()
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/carried/deploys", user: "alice"})
	newest := out["items"].([]any)[0].(map[string]any)
	require.Equal(t, v1, newest["base"])
	require.Equal(t, "From a ticket", newest["note"])
	require.Equal(t, "ready", newest["status"], "a ticket makes a draft")
}

// A draft is its author's branch: another member publishing after it does not stop it waiting for its
// author, who still has to bring that publish in. The author's own later publish does.
func TestADraftKeepsWaitingWhenSomeoneElsePublishes(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "waits")
	f.grant(t, "waits", "bob@example.com", store.RoleEditor)
	mine := f.redeployOn(t, "alice", "waits", v1, false, map[string]string{"index.html": "mine"})
	theirs := f.redeployOn(t, "bob", "waits", v1, true, map[string]string{"index.html": "theirs"})

	_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/waits", user: "alice"})
	require.Equal(t, map[string]any{"id": mine, "version": float64(2)}, out["waitingVersion"])

	f.redeployOn(t, "alice", "waits", theirs, true, map[string]string{"index.html": "ours"})
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/waits", user: "alice"})
	require.Nil(t, out["waitingVersion"], "a version its author published since replaces the older draft")
}
