package api

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/deploy"
)

// Reading a version's files (design 2026-11-11 section 6.7).

// versionWithQueries deploys a drop whose live version holds a page, a script and a queries file.
func versionWithQueries(t *testing.T, f *fixture, slug string) string {
	t.Helper()
	f.svc.Queries = answeringChecker{}
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=" + slug, user: "alice", contentType: "application/zip",
		body: zipOf(t, map[string]string{"index.html": "<h1>v</h1>", "js/app.js": "run()", "_dropshelf/queries.yaml": "queries: {}"})})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	return out["deploy"].(map[string]any)["id"].(string)
}

func TestListVersionFiles(t *testing.T) {
	f := newFixture(t)
	id := versionWithQueries(t, f, "files")
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/files/deploys/" + id + "/files", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	items := out["items"].([]any)
	require.Len(t, items, 3)
	paths := []string{}
	for _, it := range items {
		paths = append(paths, it.(map[string]any)["path"].(string))
	}
	require.Equal(t, []string{"_dropshelf/queries.yaml", "index.html", "js/app.js"}, paths, "sorted by path")
	q := items[0].(map[string]any)
	require.Equal(t, true, q["reserved"])
	require.Equal(t, hexSum("queries: {}"), q["sha256"])
	require.Equal(t, float64(len("queries: {}")), q["size"])
	require.Equal(t, "application/yaml", q["contentType"])
	_, has := items[1].(map[string]any)["reserved"]
	require.False(t, has, "only the reserved file says so")
}

func TestAVersionFileIsAnAttachmentNeverRendered(t *testing.T) {
	f := newFixture(t)
	id := f.deployDrop(t, "alice", "attach")
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/attach/deploys/" + id + "/files/index.html", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "<h1>attach</h1>", rr.Body.String())
	require.Equal(t, "application/octet-stream", rr.Header().Get("Content-Type"))
	require.Equal(t, `attachment; filename=index.html`, rr.Header().Get("Content-Disposition"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "sandbox", rr.Header().Get("Content-Security-Policy"))
}

func TestTheArchiveHoldsEveryFile(t *testing.T) {
	f := newFixture(t)
	id := versionWithQueries(t, f, "archived")
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/archived/deploys/" + id + "/archive", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "application/zip", rr.Header().Get("Content-Type"))
	require.Equal(t, `attachment; filename=archived-v1.zip`, rr.Header().Get("Content-Disposition"))
	require.Equal(t, "sandbox", rr.Header().Get("Content-Security-Policy"))
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	require.NoError(t, err)
	drop, err := f.st.Drops().GetBySlug(context.Background(), "archived")
	require.NoError(t, err)
	m, err := deploy.ReadManifest(context.Background(), f.bl, drop.ID, id)
	require.NoError(t, err)
	require.Len(t, zr.File, len(m.Files))
	for _, zf := range zr.File {
		fe, ok := m.Files[zf.Name]
		require.True(t, ok, zf.Name)
		rc, err := zf.Open()
		require.NoError(t, err)
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		require.Equal(t, fe.SHA256, hexSum(string(b)), zf.Name)
	}
}

func TestAViewerMayNotReadVersionFiles(t *testing.T) {
	f := newFixture(t)
	id := f.deployDrop(t, "alice", "public")
	for _, p := range []string{"/files", "/files/index.html", "/archive"} {
		rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/public/deploys/" + id + p, user: "bob"})
		require.Equal(t, http.StatusForbidden, rr.Code, p)
	}
}

func TestAPurgedVersionIsGone(t *testing.T) {
	f := newFixture(t)
	v1 := f.deployDrop(t, "alice", "purged")
	f.redeployOn(t, "alice", "purged", v1, true, map[string]string{"index.html": "v2"})
	d := f.deployRow(t, v1)
	at := f.now
	d.PurgedAt = &at
	require.NoError(t, f.st.Deploys().Update(context.Background(), d))
	for _, p := range []string{"/files", "/files/index.html", "/archive"} {
		rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/purged/deploys/" + v1 + p, user: "alice"})
		require.Equal(t, http.StatusGone, rr.Code, p)
	}
}

func TestAPathThatIsNotInTheVersionIs404(t *testing.T) {
	f := newFixture(t)
	id := f.deployDrop(t, "alice", "missing")
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/missing/deploys/" + id + "/files/nope.html", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code)
	other := f.deployDrop(t, "alice", "other")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/missing/deploys/" + other + "/files", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code, "a version of another drop")
}

func TestAFileGoneFromStorageIsGoneNotAFault(t *testing.T) {
	f := newFixture(t)
	id := f.deployDrop(t, "alice", "vanished")
	drop, err := f.st.Drops().GetBySlug(context.Background(), "vanished")
	require.NoError(t, err)
	require.NoError(t, f.bl.Delete(context.Background(), []string{deploy.ObjectKey(drop.ID, id, "index.html")}))
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/drops/vanished/deploys/" + id + "/files/index.html", user: "alice"})
	require.Equal(t, http.StatusGone, rr.Code, rr.Body.String())
}
