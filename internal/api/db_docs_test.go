package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListDocumentsPagesAndFilters(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 5)

	rr, page := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?limit=2", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	items := page["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "votes-0", items[0].(map[string]any)["id"])
	require.NotEmpty(t, items[0].(map[string]any)["rev"])
	next := page["nextCursor"].(string)
	rr, page = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?limit=2&cursor=" + url.QueryEscape(next), user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "votes-2", page["items"].([]any)[0].(map[string]any)["id"])

	rr, page = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?where=" + url.QueryEscape("n:gte:3") + "&orderBy=n&order=desc", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	items = page["items"].([]any)
	require.Len(t, items, 2)
	require.Equal(t, "votes-4", items[0].(map[string]any)["id"])
	require.Nil(t, page["nextCursor"], "the last page has no cursor")

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?limit=201", user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?where=bad", user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs", user: "bob"})
	require.Equal(t, http.StatusForbidden, rr.Code)
}

func TestDeleteDocumentsByID(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 3)
	del := func(body, query string) (*http.Response, map[string]any) {
		path := "/api/v1/drops/lunch/db/votes/docs"
		if query != "" {
			path += "?" + query
		}
		rr, out := f.do(t, call{method: "DELETE", path: path, user: "alice", body: body})
		return rr.Result(), out
	}

	res, out := del(`{"documents":[{"id":"votes-0","rev":999999},{"id":"votes-1"}]}`, "")
	require.Equal(t, http.StatusConflict, res.StatusCode, "votes-0's rev is not 999999")
	require.EqualValues(t, 0, out["deleted"])
	res, out = del(`{"ids":["votes-0","votes-1","nope"]}`, "")
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.EqualValues(t, 2, out["deleted"])
	require.Equal(t, []any{"nope"}, out["missing"])
	res, _ = del(`{"ids":["votes-2","votes-2"]}`, "")
	require.Equal(t, http.StatusBadRequest, res.StatusCode, "an id named twice")
	res, _ = del(`{"ids":[]}`, "")
	require.Equal(t, http.StatusBadRequest, res.StatusCode, "nothing named")
	res, _ = del(`{"ids":["a"],"documents":[{"id":"b"}]}`, "")
	require.Equal(t, http.StatusBadRequest, res.StatusCode, "one of the two forms")

	drop, err := f.st.Drops().GetBySlug(context.Background(), "lunch")
	require.NoError(t, err)
	u, err := f.st.Docs().Usage(context.Background(), drop.ID)
	require.NoError(t, err)
	require.Equal(t, 1, u.Docs)
}

// A delete is bounded at 1000 entries, so its 409 lists every conflict.
func TestDeleteListsEveryConflict(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 101)
	var docs []string
	for i := range 101 {
		docs = append(docs, fmt.Sprintf(`{"id":"votes-%d","rev":999999}`, i))
	}
	rr, out := f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/votes/docs", user: "alice", body: `{"documents":[` + strings.Join(docs, ",") + `]}`})
	require.Equal(t, http.StatusConflict, rr.Code)
	conflicts := out["conflicts"].([]any)
	require.Len(t, conflicts, 101)
	c := conflicts[0].(map[string]any)
	require.Equal(t, "votes-0", c["id"])
	require.EqualValues(t, 999999, c["read"])
	require.NotZero(t, c["stored"])

	rr, out = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/votes/docs?force=true", user: "alice", body: `{"documents":[{"id":"votes-0","rev":999999}]}`})
	require.Equal(t, http.StatusOK, rr.Code, "force deletes a document whose rev moved")
	require.EqualValues(t, 1, out["deleted"])
}

func TestDeleteRefusesWhatItCannotRead(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 2)
	for name, body := range map[string]string{
		"an unknown field": `{"ids":["votes-0"],"extra":1}`,
		"trailing data":    `{"ids":["votes-0"]}{"ids":["votes-1"]}`,
		"an invalid id":    `{"ids":["_x"]}`,
	} {
		rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/votes/docs", user: "alice", body: body})
		require.Equal(t, http.StatusBadRequest, rr.Code, name)
	}
	rr, _ := f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/votes/docs?force=bogus", user: "alice", body: `{"ids":["votes-0"]}`})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/lunch/db/votes/docs", user: "alice", body: `{"ids":["` + strings.Repeat("a", 1<<20) + `"]}`})
	require.Equal(t, http.StatusRequestEntityTooLarge, rr.Code)
}

func TestListDocumentsRefusesForeignCursors(t *testing.T) {
	f := newFixture(t).withDBLimits(testDBLimits)
	f.deployDrop(t, "alice", "lunch")
	f.seedDocs(t, "lunch", "votes", 3)
	rr, page := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?limit=1", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code)
	next := page["nextCursor"].(string)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?cursor=garbage", user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?orderBy=n&cursor=" + url.QueryEscape(next), user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code, "a cursor from another query")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?after=" + url.QueryEscape(next), user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code, "the drop host's after is named, not ignored")
	rr, body := f.do(t, call{method: "GET", path: "/api/v1/drops/lunch/db/votes/docs?where=bad", user: "alice"})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Equal(t, "Invalid filter", body["title"], "the drop host's title")
}
