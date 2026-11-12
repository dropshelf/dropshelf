package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Making a version from changes over the API (design 2026-11-11 section 6.3).

func hexSum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

// planOn plans a version of slug (a new drop when slug is "") and answers the response.
func (f *fixture) planOn(t *testing.T, user, slug string, body map[string]any) (int, map[string]any) {
	t.Helper()
	path := "/api/v1/drops"
	if slug != "" {
		path = "/api/v1/drops/" + slug + "/deploys"
	}
	rr, out := f.do(t, call{method: "POST", path: path, user: user, body: jsonOf(t, body), contentType: "application/json", noBase: true})
	return rr.Code, out
}

func (f *fixture) commitPlan(t *testing.T, user, id string) (int, map[string]any) {
	t.Helper()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/deploys/" + id + "/commit", user: user, contentType: "application/json"})
	f.svc.Wait()
	return rr.Code, out
}

func (f *fixture) deployRow(t *testing.T, id string) *store.Deploy {
	t.Helper()
	d, err := f.st.Deploys().Get(context.Background(), id)
	require.NoError(t, err)
	return d
}

func TestAPlanCreatesADropAndGoesLive(t *testing.T) {
	f := newFixture(t)
	code, out := f.planOn(t, "alice", "", map[string]any{"type": "site", "slug": "planned", "note": "First cut",
		"changes": map[string]any{"index.html": map[string]any{"content": "<h1>hi</h1>"}}})
	require.Equal(t, http.StatusCreated, code, out)
	require.Equal(t, "planned", out["slug"])
	require.Equal(t, []any{}, out["need"])
	require.NotEmpty(t, out["expiresAt"])
	id := out["deploy"].(string)
	code, out = f.commitPlan(t, "alice", id)
	require.Equal(t, http.StatusAccepted, code, out)
	require.Equal(t, id, out["deploy"].(map[string]any)["id"])
	d := f.deployRow(t, id)
	require.Equal(t, store.DeployLive, d.Status, d.Error)
	require.Equal(t, "First cut", d.Note)
}

func TestAPlanOnAnExistingDropMakesADraft(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "drafted")
	code, out := f.planOn(t, "alice", "drafted", map[string]any{"base": v1, "changes": map[string]any{"index.html": map[string]any{"content": "two"}}})
	require.Equal(t, http.StatusCreated, code, out)
	code, out = f.commitPlan(t, "alice", out["deploy"].(string))
	require.Equal(t, http.StatusAccepted, code, out)
	d := f.deployRow(t, out["deploy"].(map[string]any)["id"].(string))
	require.Equal(t, store.DeployReady, d.Status, d.Error)
	require.Equal(t, v1, *d.BaseID)
}

func TestInlineBase64Content(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "b64")
	png := "\x89PNG\r\n\x1a\n\x00\x01"
	code, out := f.planOn(t, "alice", "b64", map[string]any{"base": v1, "changes": map[string]any{
		"logo.png": map[string]any{"content": base64.StdEncoding.EncodeToString([]byte(png)), "encoding": "base64"}}})
	require.Equal(t, http.StatusCreated, code, out)
	code, _ = f.commitPlan(t, "alice", out["deploy"].(string))
	require.Equal(t, http.StatusAccepted, code)
	d := f.deployRow(t, out["deploy"].(string))
	drop, err := f.st.Drops().GetBySlug(context.Background(), "b64")
	require.NoError(t, err)
	m, err := deploy.ReadManifest(context.Background(), f.bl, drop.ID, d.ID)
	require.NoError(t, err)
	require.Equal(t, hexSum(png), m.Files["logo.png"].SHA256)

	code, out = f.planOn(t, "alice", "b64", map[string]any{"base": v1, "changes": map[string]any{"x": map[string]any{"content": "!!", "encoding": "base64"}}})
	require.Equal(t, http.StatusBadRequest, code, out)
	code, out = f.planOn(t, "alice", "b64", map[string]any{"base": v1, "changes": map[string]any{"x": map[string]any{"content": "a", "encoding": "latin1"}}})
	require.Equal(t, http.StatusBadRequest, code, out)
}

func TestANullChangeRemovesTheFile(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "nulled")
	code, out := f.planOn(t, "alice", "nulled", map[string]any{"base": v1, "changes": map[string]any{
		"index.html": map[string]any{"content": "kept"}, "extra.css": map[string]any{"content": "x"}}})
	require.Equal(t, http.StatusCreated, code, out)
	f.commitPlan(t, "alice", out["deploy"].(string))
	v2 := out["deploy"].(string)
	code, out = f.planOn(t, "alice", "nulled", map[string]any{"base": v2, "changes": map[string]any{"extra.css": nil}})
	require.Equal(t, http.StatusCreated, code, out)
	f.commitPlan(t, "alice", out["deploy"].(string))
	drop, _ := f.st.Drops().GetBySlug(context.Background(), "nulled")
	m, err := deploy.ReadManifest(context.Background(), f.bl, drop.ID, out["deploy"].(string))
	require.NoError(t, err)
	require.NotContains(t, m.Files, "extra.css")
	require.Contains(t, m.Files, "index.html")
}

func TestSendAndCommit(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "sent")
	code, out := f.planOn(t, "alice", "sent", map[string]any{"base": v1, "changes": map[string]any{
		"media/big.bin": map[string]any{"sha256": hexSum("big bytes"), "size": 9}}})
	require.Equal(t, http.StatusCreated, code, out)
	require.Equal(t, []any{"media/big.bin"}, out["need"])
	id := out["deploy"].(string)

	rr, bad := f.do(t, call{method: "PUT", path: "/api/v1/deploys/" + id + "/files/media/big.bin", user: "alice", body: "bog bytes", contentType: "application/octet-stream"})
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	require.Contains(t, bad["detail"], "media/big.bin")
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/deploys/" + id + "/files/index.html", user: "alice", body: "x", contentType: "application/octet-stream"})
	require.Equal(t, http.StatusBadRequest, rr.Code, "a path the plan does not need")
	rr, _ = f.do(t, call{method: "PUT", path: "/api/v1/deploys/" + id + "/files/media/big.bin", user: "alice", body: "big bytes", contentType: "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	code, out = f.commitPlan(t, "alice", id)
	require.Equal(t, http.StatusAccepted, code, out)
	require.Equal(t, store.DeployReady, f.deployRow(t, id).Status)

	// The needed files may come as one zip of just those paths.
	code, out = f.planOn(t, "alice", "sent", map[string]any{"base": v1, "changes": map[string]any{
		"a.bin": map[string]any{"sha256": hexSum("aa"), "size": 2}}})
	require.Equal(t, http.StatusCreated, code, out)
	id = out["deploy"].(string)
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/deploys/" + id + "/files", user: "alice", body: zipOf(t, map[string]string{"a.bin": "aa"}), contentType: "application/zip"})
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	code, _ = f.commitPlan(t, "alice", id)
	require.Equal(t, http.StatusAccepted, code)
}

func TestCommitAnswersNeed(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "needy")
	_, out := f.planOn(t, "alice", "needy", map[string]any{"base": v1, "changes": map[string]any{
		"big.bin": map[string]any{"sha256": hexSum("big"), "size": 3}}})
	code, out := f.commitPlan(t, "alice", out["deploy"].(string))
	require.Equal(t, http.StatusConflict, code, out)
	require.Equal(t, []any{"big.bin"}, out["need"])
}

func TestAbandon(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "dropped")
	_, out := f.planOn(t, "alice", "dropped", map[string]any{"base": v1, "changes": map[string]any{"index.html": map[string]any{"content": "x"}}})
	id := out["deploy"].(string)
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/deploys/" + id, user: "bob"})
	require.Equal(t, http.StatusForbidden, rr.Code, "a reader may not abandon a plan")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/deploys/" + id, user: "alice"})
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
	code, out := f.commitPlan(t, "alice", id)
	require.Equal(t, http.StatusConflict, code, out)
	require.Equal(t, "Not an open plan", out["title"])
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/deploys/" + v1, user: "alice"})
	require.Equal(t, http.StatusConflict, rr.Code, "a finished version is not a plan to abandon")
}

func TestAPlanBodyOverTheInlineLimitIs413(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "huge")
	big := strings.Repeat("a", deploy.MaxInlineBytes+1)
	code, out := f.planOn(t, "alice", "huge", map[string]any{"base": v1, "changes": map[string]any{"a.txt": map[string]any{"content": big}}})
	require.Equal(t, http.StatusRequestEntityTooLarge, code, out)
}

func TestAViewerMayNotPlan(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "viewed")
	code, _ := f.planOn(t, "bob", "viewed", map[string]any{"base": v1, "changes": map[string]any{"index.html": map[string]any{"content": "x"}}})
	require.Equal(t, http.StatusForbidden, code)
}

func TestAPlanNamesItsBase(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "based")
	code, out := f.planOn(t, "alice", "based", map[string]any{"changes": map[string]any{"index.html": map[string]any{"content": "x"}}})
	require.Equal(t, http.StatusBadRequest, code, out)
	require.Equal(t, "Missing base", out["title"])
	code, out = f.planOn(t, "alice", "based", map[string]any{"base": "nope", "changes": map[string]any{"index.html": map[string]any{"content": "x"}}})
	require.Equal(t, http.StatusBadRequest, code, out)
	code, out = f.planOn(t, "alice", "based", map[string]any{"base": f.liveOf(t, "based"), "changes": map[string]any{"index.html": map[string]any{"content": "<h1>based</h1>"}}})
	require.Equal(t, http.StatusOK, code, out)
	require.Equal(t, true, out["unchanged"])
}

func (f *fixture) liveOf(t *testing.T, slug string) string {
	t.Helper()
	d, err := f.st.Drops().GetBySlug(context.Background(), slug)
	require.NoError(t, err)
	return *d.CurrentDeployID
}

func TestTheZipRoutesStillWork(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "zipped")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/zipped/deploys?base=" + v1, user: "alice",
		body: zipOf(t, map[string]string{"index.html": "two"}), contentType: "application/zip"})
	require.Equal(t, http.StatusAccepted, rr.Code, rr.Body.String())
}

func TestACommittedPlanEmitsOneEventWithItsCounts(t *testing.T) {
	f, buf := eventFixture(t)
	v1 := f.deployDrop(t, "alice", "counted")
	buf.Reset()
	_, out := f.planOn(t, "alice", "counted", map[string]any{"base": v1, "note": "Two files", "changes": map[string]any{
		"index.html": map[string]any{"content": "two"}, "big.bin": map[string]any{"sha256": hexSum("bb"), "size": 2}}})
	id := out["deploy"].(string)
	rr, _ := f.do(t, call{method: "PUT", path: "/api/v1/deploys/" + id + "/files/big.bin", user: "alice", body: "bb", contentType: "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, rr.Code)
	require.Empty(t, events(buf), "planning and sending write no event")
	code, _ := f.commitPlan(t, "alice", id)
	require.Equal(t, http.StatusAccepted, code)
	got := events(buf)
	require.Len(t, got, 1)
	require.Equal(t, "drop.draft", got[0]["event"])
	require.Equal(t, map[string]any{"type": "site", "deploy": id, "version": float64(2), "via": "changes", "base": v1, "root": v1,
		"note": "Two files", "sent": float64(2), "copied": float64(0)}, got[0]["details"])
}

// planFor plans a one-file change to slug's live version and answers the planned deploy.
func (f *fixture) planFor(t *testing.T, user, slug, page string) string {
	t.Helper()
	code, out := f.planOn(t, user, slug, map[string]any{"base": f.liveOf(t, slug), "changes": map[string]any{"index.html": map[string]any{"content": page}}})
	require.Equal(t, http.StatusCreated, code, out)
	return out["deploy"].(string)
}

func TestThePlanRoutesHideADropTheCallerMayNotSee(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "veiled")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/veiled", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	plan := f.planFor(t, "alice", "veiled", "<p>x</p>")
	for _, c := range []call{
		{method: "PUT", path: "/api/v1/deploys/" + plan + "/files/index.html", body: "x", contentType: "application/octet-stream"},
		{method: "POST", path: "/api/v1/deploys/" + plan + "/files", body: zipOf(t, map[string]string{"a": "b"}), contentType: "application/zip"},
		{method: "POST", path: "/api/v1/deploys/" + plan + "/commit", contentType: "application/json"},
		{method: "DELETE", path: "/api/v1/deploys/" + plan},
		{method: "DELETE", path: "/api/v1/deploys/" + v1},
	} {
		c.user = "bob"
		hidden, hb := f.do(t, c)
		c.path = strings.Replace(strings.Replace(c.path, plan, "01JUNKNOWNUNKNOWNUNKNOWNUN", 1), v1, "01JUNKNOWNUNKNOWNUNKNOWNUN", 1)
		absent, ab := f.do(t, c)
		require.Equal(t, http.StatusNotFound, hidden.Code, "%s %s", c.method, c.path)
		require.Equal(t, absent.Code, hidden.Code)
		require.Equal(t, ab["detail"], hb["detail"])
	}
}
