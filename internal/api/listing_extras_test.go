package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDropListingTotal pins the count Home shows beside its heading: the first page of
// the drop listing says how many drops it matches in all, narrowed by q and by what the caller may
// see. Later pages leave it out, so walking a listing to its end costs one count, not one per page.
func TestDropListingTotal(t *testing.T) {
	f := newFixture(t)
	for _, slug := range []string{"t1", "t2", "t3"} {
		f.deployDrop(t, "alice", slug)
	}
	f.deployDrop(t, "bob", "tb")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/tb", user: "bob", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops?all=true&limit=2", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 2)
	require.Equal(t, float64(3), out["total"], "alice's three; bob's restricted drop is not hers to count")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops?all=true&limit=2&cursor=" + out["nextCursor"].(string), user: "alice"})
	require.NotContains(t, out, "total", "only the first page counts")

	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops?all=true", user: "admin"})
	require.Equal(t, float64(4), out["total"], "an admin counts every drop")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops?all=true&q=t2", user: "alice"})
	require.Equal(t, float64(1), out["total"], "q narrows the count")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops", user: "bob"})
	require.Equal(t, float64(1), out["total"], "the caller's own listing counts too")
}

// TestDropWaitingVersion pins the waiting version: a drop answer names the version waiting to be made live,
// in the listing and on its own, for anyone who may see the drop (they may list its versions
// already), and null once it is live or when there is none.
func TestDropWaitingVersion(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "wv")
	_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/wv", user: "alice"})
	require.Contains(t, out, "waitingVersion")
	require.Nil(t, out["waitingVersion"], "nothing waits on a drop whose only version is live")

	rr, acc := f.do(t, call{method: "POST", path: "/api/v1/drops/wv/deploys?publish=false", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "<h1>draft</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	draftID := acc["deploy"].(map[string]any)["id"].(string)
	f.svc.Wait()

	want := map[string]any{"id": draftID, "version": float64(2)}
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/wv", user: "alice"})
	require.Equal(t, want, out["waitingVersion"])
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops?all=true", user: "bob"})
	items := out["items"].([]any)
	require.Nil(t, items[0].(map[string]any)["waitingVersion"], "a draft waits for the member who made it, not for every reader (design 2026-11-11 section 6.9)")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops", user: "alice"})
	items = out["items"].([]any)
	require.Equal(t, want, items[0].(map[string]any)["waitingVersion"], "the listing carries it for its author")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/wv/deploys/" + draftID + "/publish", user: "alice", contentType: publishContentType})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/wv", user: "alice"})
	require.Nil(t, out["waitingVersion"], "made live, it waits no longer")
}
