package api

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The drop's type on the REST surface (design 2026-10-02 sections 4.2 and 4.4): required on create,
// fixed afterwards, a filter on every listing, and listed by the instance.

func createWith(t *testing.T, f *fixture, query string) (int, map[string]any) {
	t.Helper()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops?" + query, user: "alice",
		body: zipOf(t, map[string]string{"index.html": "hi"}), contentType: "application/zip"})
	f.svc.Wait()
	return rr.Code, out
}

func TestCreateWithoutATypeIs400ListingTheTypes(t *testing.T) {
	f := newFixture(t)
	code, out := createWith(t, f, "slug=untyped")
	require.Equal(t, 400, code)
	require.Equal(t, "Invalid type", out["title"])
	require.Contains(t, out["detail"], "site", "the detail lists the types the instance accepts")
}

func TestCreateWithAnUnknownTypeIs400(t *testing.T) {
	f := newFixture(t)
	code, out := createWith(t, f, "type=bogus&slug=unknown")
	require.Equal(t, 400, code)
	require.Equal(t, "Invalid type", out["title"])
}

func TestCreateAnswersTheType(t *testing.T) {
	f := newFixture(t)
	code, out := createWith(t, f, "type=site&slug=typed")
	require.Equal(t, 202, code)
	require.Equal(t, "site", out["drop"].(map[string]any)["type"])
	rr, got := f.do(t, call{method: "GET", path: "/api/v1/drops/typed", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "site", got["type"])
}

// withTestType registers a type that exists only in this test, so a change of type can be exercised.
// The database is never asked to store it: the refusals under test come before any write.
func withTestType(t *testing.T) {
	t.Helper()
	saved := store.Types
	store.Types = []string{store.TypeSite, "testonly"}
	t.Cleanup(func() { store.Types = saved })
}

func TestRedeployWithADifferentTypeIs400(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "fixed")
	withTestType(t)
	redeploy := func(query string) (int, map[string]any) {
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/fixed/deploys" + query, user: "alice",
			body: zipOf(t, map[string]string{"index.html": "again"}), contentType: "application/zip"})
		f.svc.Wait()
		return rr.Code, out
	}
	code, out := redeploy("?type=testonly")
	require.Equal(t, 400, code)
	require.Contains(t, out["detail"], "fixed when it is created")
	code, _ = redeploy("?type=site")
	require.Equal(t, 202, code, "the drop's own type is accepted")
	code, _ = redeploy("")
	require.Equal(t, 202, code, "a redeploy needs no type")
}

func TestPatchWithATypeIs400(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "patched")
	for _, body := range []string{`{"type":"site"}`, `{"type":"bogus","retention":"7d"}`} {
		rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/drops/patched", user: "alice", body: body})
		require.Equal(t, 400, rr.Code, body)
		require.Equal(t, "Type cannot change", out["title"], body)
	}
	rr, got := f.do(t, call{method: "GET", path: "/api/v1/drops/patched", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "30d", got["retention"], "a refused patch writes none of its fields")
}

func TestListsFilterByType(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "listed")
	count := func(who, path string) int {
		t.Helper()
		rr, out := f.do(t, call{method: "GET", path: path, user: who})
		require.Equal(t, 200, rr.Code, path+": "+rr.Body.String())
		return len(out["items"].([]any))
	}
	for _, c := range []struct{ who, path string }{
		{"alice", "/api/v1/drops"}, {"alice", "/api/v1/users/ALICE/drops"}, {"admin", "/api/v1/admin/drops"},
	} {
		require.Equal(t, 1, count(c.who, c.path+"?type=site"), c.path)
		require.Equal(t, 0, count(c.who, c.path+"?type=bogus"), c.path+": a type with no drops is an empty page")
		require.Equal(t, 1, count(c.who, c.path+"?type=bogus&type=site"), c.path+": repeated means any of them")
		require.Equal(t, 1, count(c.who, c.path), c.path+": no filter lists all drops")
	}
}

// TestInstanceListsTheTypes reads the answer the server builds from its configuration, which is what
// GET /api/v1/instance serves; the handler fixture carries a hand-built instance instead.
func TestInstanceListsTheTypes(t *testing.T) {
	got := InstanceFromConfig(config.Default(), "t")
	require.Equal(t, []string{"site"}, got.Types)
	got.Types[0] = "changed"
	require.Equal(t, []string{"site"}, store.Types, "the answer is a copy, so nothing that holds it can change what the store accepts")
}

func TestABlankTypeFilterIsNoFilter(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "blank")
	for _, path := range []string{"/api/v1/drops?type=", "/api/v1/drops?type=&type=", "/api/v1/users/ALICE/drops?type="} {
		rr, out := f.do(t, call{method: "GET", path: path, user: "alice"})
		require.Equal(t, 200, rr.Code, path)
		require.Len(t, out["items"].([]any), 1, path+": a blank value is not a type, so it filters nothing")
	}
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/admin/drops?type=", user: "admin"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 1)
}

func TestABlankOrRepeatedTypeOnCreateIs400(t *testing.T) {
	f := newFixture(t)
	for _, q := range []string{"type=&slug=blank", "type=site&type=bogus&slug=twice", "type=bogus&type=site&slug=twice2", "type=site&type=site&slug=same"} {
		code, out := createWith(t, f, q)
		require.Equal(t, 400, code, q)
		require.Equal(t, "Invalid type", out["title"], q)
	}
}

func TestRedeployChecksOwnershipBeforeTypeAndNamesAnUnknownType(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "owned")
	redeploy := func(who, query string) (int, map[string]any) {
		rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/owned/deploys" + query, user: who,
			body: zipOf(t, map[string]string{"index.html": "again"}), contentType: "application/zip"})
		f.svc.Wait()
		return rr.Code, out
	}
	code, out := redeploy("bob", "?type=bogus")
	require.Equal(t, 403, code, "a stranger learns nothing about the drop's type")
	require.NotEqual(t, "Type cannot change", out["title"])

	code, out = redeploy("alice", "?type=video")
	require.Equal(t, 400, code)
	require.Equal(t, "Invalid type", out["title"], "a type the instance does not know is named as such, not as a change")

	code, out = redeploy("alice", "?type=site&type=bogus")
	require.Equal(t, 400, code)
	require.Equal(t, "Invalid type", out["title"])
}
