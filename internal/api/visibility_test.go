package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

func TestVisibilityGatesEveryRead(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "secret")

	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "alice", body: `{"visibility":"private"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "bob"})
	require.Equal(t, 404, rr.Code, "a private site is an unknown name to a stranger")
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "private", out["visibility"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "admin"})
	require.Equal(t, 200, rr.Code, "admins see everything")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "bob", body: `{"retention":"pinned"}`})
	require.Equal(t, 404, rr.Code, "management of an invisible site is 404 too, not 403")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "bob"})
	require.Equal(t, 404, rr.Code, "restricted without a grant is still unknown")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/secret/viewers", user: "alice", body: `{"email":"Bob@Example.com"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, "bob@example.com", out["email"], "stored canonical")
	require.Equal(t, "BOB", out["user"].(map[string]any)["id"], "a known address resolves at once")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "bob"})
	require.Equal(t, 200, rr.Code, "a grantee sees the site")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "bob", body: `{"retention":"pinned"}`})
	require.Equal(t, 403, rr.Code, "sight is not management")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret/viewers", user: "bob"})
	require.Equal(t, 403, rr.Code, "the viewer list is the manager's")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites/secret/viewers", user: "alice", body: `{"email":"nobody-yet@example.com"}`})
	require.Equal(t, 201, rr.Code)
	require.Nil(t, out["user"], "an address with no account is stored unresolved")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/secret/viewers", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 409, rr.Code, "twice is a conflict")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites/secret/viewers", user: "alice", body: `{"email":"not an address"}`})
	require.Equal(t, 400, rr.Code)

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/secret/viewers", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Len(t, out["items"].([]any), 2)

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/secret/viewers/bob%40example.com", user: "alice"})
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "bob"})
	require.Equal(t, 404, rr.Code, "removal is immediate")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/sites/secret/viewers/bob%40example.com", user: "alice"})
	require.Equal(t, 404, rr.Code)

	// Removal took the one address it was given, not the site's list: the other grant is still there.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/secret/viewers", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1, "DELETE takes one address, not the whole list")
	require.Equal(t, "nobody-yet@example.com", items[0].(map[string]any)["email"])

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "alice", body: `{"visibility":"friends"}`})
	require.Equal(t, 400, rr.Code)
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "alice", body: `{}`})
	require.Equal(t, 400, rr.Code, "a patch has to change something")
}

// gatedDeployID stands in for the {id} of the publish route below. It names no deploy, which is the
// point: the site has to be refused before the id is looked at, so this call must answer exactly
// what an unknown slug answers rather than "unknown deploy".
const gatedDeployID = "01J000000000000000000000ZZ"

// gatedCommentID is the {id} of the comment route below, and names no comment for the same reason:
// the site has to be refused before the comment is looked up, so a caller who may not see the site
// cannot learn whether an id is a comment of it.
const gatedCommentID = "01J000000000000000000000YY"

// sitePathRoutes is every route whose slug names a site: the set an unauthorised caller must be
// unable to tell apart from an unknown name. It is checked against the route table below, so a route
// added later without a line here fails rather than going untested.
var sitePathRoutes = []call{
	{method: "GET", path: "/api/v1/sites/%s"},
	{method: "PATCH", path: "/api/v1/sites/%s", body: `{"retention":"pinned"}`},
	{method: "DELETE", path: "/api/v1/sites/%s"},
	{method: "POST", path: "/api/v1/sites/%s/deploys", contentType: "application/zip"},
	{method: "GET", path: "/api/v1/sites/%s/deploys"},
	{method: "POST", path: "/api/v1/sites/%s/deploys/" + gatedDeployID + "/publish", contentType: publishContentType},
	{method: "GET", path: "/api/v1/sites/%s/viewers"},
	{method: "POST", path: "/api/v1/sites/%s/viewers", body: `{"email":"x@example.com"}`},
	{method: "DELETE", path: "/api/v1/sites/%s/viewers/x%%40example.com"},
	{method: "PUT", path: "/api/v1/sites/%s/like", contentType: "application/json"},
	{method: "DELETE", path: "/api/v1/sites/%s/like"},
	{method: "PUT", path: "/api/v1/sites/%s/bookmark", contentType: "application/json"},
	{method: "DELETE", path: "/api/v1/sites/%s/bookmark"},
	{method: "GET", path: "/api/v1/sites/%s/comments"},
	{method: "POST", path: "/api/v1/sites/%s/comments", body: `{"body":"hello"}`},
	{method: "DELETE", path: "/api/v1/sites/%s/comments/" + gatedCommentID},
}

// TestEveryStopRouteIsGated is the enumeration the rule needs: every route that takes a site's slug
// answers a caller who may not see the site exactly what it answers for a name that was never used,
// body included. A status-only assertion would pass on a 404 whose detail said "you are not a
// viewer of secret", which is the leak the rule exists to prevent.
func TestEveryStopRouteIsGated(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "secret")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "alice", body: `{"visibility":"private"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	// The table is the source of truth: every {slug} route in it has a line above.
	h := &handlers{Deps: f.deps}
	var mounted []string
	for _, rt := range h.routes() {
		if strings.Contains(rt.path, "/sites/{slug}") {
			mounted = append(mounted, rt.method+" "+rt.path)
		}
	}
	var covered []string
	replace := strings.NewReplacer("%s", "{slug}", "x%%40example.com", "{email}", gatedDeployID, "{id}", gatedCommentID, "{id}")
	for _, c := range sitePathRoutes {
		covered = append(covered, c.method+" "+replace.Replace(c.path))
	}
	require.ElementsMatch(t, mounted, covered, "every route under /sites/{slug} is exercised here")

	for _, c := range sitePathRoutes {
		hidden := c
		hidden.path = fmt.Sprintf(c.path, "secret")
		hidden.user = "bob"
		absent := c
		absent.path = fmt.Sprintf(c.path, "never-existed")
		absent.user = "bob"
		if hidden.contentType == "application/zip" {
			hidden.body = zipOf(t, map[string]string{"index.html": "x"})
			absent.body = hidden.body
		}
		hiddenRR, _ := f.do(t, hidden)
		absentRR, _ := f.do(t, absent)
		require.Equal(t, 404, hiddenRR.Code, "%s %s: a site the caller may not see is an unknown name", c.method, hidden.path)
		require.Equal(t, absentRR.Code, hiddenRR.Code, "%s %s", c.method, hidden.path)
		require.JSONEq(t, strings.Replace(absentRR.Body.String(), "never-existed", "secret", 1), hiddenRR.Body.String(),
			"%s %s: the two answers differ only in the path echoed back", c.method, hidden.path)
		require.NotContains(t, hiddenRR.Body.String(), "alice", "%s %s: no owner leaks", c.method, hidden.path)
		require.NotContains(t, hiddenRR.Body.String(), "drop.example.com", "%s %s: no url leaks", c.method, hidden.path)
		require.Equal(t, absentRR.Header().Get("Content-Type"), hiddenRR.Header().Get("Content-Type"))
	}
}

// TestDeployStatusIsGated covers the one other route that renders a site: getDeploy embeds the site
// in a live deploy's answer, so a deploy id is a second way to read a site's metadata.
func TestDeployStatusIsGated(t *testing.T) {
	f := newFixture(t)
	id := f.deploySite(t, "alice", "secret")
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id, user: "bob"})
	require.Equal(t, 200, rr.Code, "a public site's deploy is readable")
	require.NotNil(t, out["site"])

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "alice", body: `{"visibility":"private"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id, user: "bob"})
	require.Equal(t, 404, rr.Code, "the deploy of a site bob may not see is an unknown id")
	require.NotContains(t, rr.Body.String(), "secret", "the slug does not leak through the deploy")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id, user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "secret", out["site"].(map[string]any)["slug"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/deploys/" + id, user: "admin"})
	require.Equal(t, 200, rr.Code, "an admin keeps the access an ordinary non-owner does not get")
}

// TestGrantOpensOnlyWhenResolved is the other half of the restricted rule: access is decided by
// user_id, never by email, so a grant whose address has no user row yet opens nothing even once that
// address has an account. It opens at the resolve the login path runs.
func TestGrantOpensOnlyWhenResolved(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "secret")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/sites/secret", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())

	// Invited before the account exists, so Add finds no user row and stores the grant unresolved.
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites/secret/viewers", user: "alice", body: `{"email":"carol@example.com"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Nil(t, out["user"])

	ctx := context.Background()
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "CAROL", Email: "carol@example.com", Name: "Carol",
		CreatedAt: f.now, LastLoginAt: f.now}))
	f.users["carol"] = &auth.Principal{UserID: "CAROL", Email: "carol@example.com", Name: "Carol", Kind: auth.KindSession}

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "carol"})
	require.Equal(t, 404, rr.Code, "an unresolved grant is not access, even once the address has an account")

	require.NoError(t, f.st.Grants().ResolveForUser(ctx, "CAROL", "carol@example.com"))
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/secret", user: "carol"})
	require.Equal(t, 200, rr.Code, "the grant opens at the resolve")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/secret/viewers", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, "CAROL", items[0].(map[string]any)["user"].(map[string]any)["id"])
}

func TestCreateWithVisibility(t *testing.T) {
	f := newFixture(t)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/sites?slug=hidden&visibility=private", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	require.Equal(t, "private", out["site"].(map[string]any)["visibility"])
	f.svc.Wait()
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/hidden", user: "bob"})
	require.Equal(t, 404, rr.Code)
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites?slug=odd&visibility=friends", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 400, rr.Code)

	// The default is public, and a public site is every member's to read.
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/sites?slug=open", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	require.Equal(t, "public", out["site"].(map[string]any)["visibility"])
	f.svc.Wait()
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/open", user: "bob"})
	require.Equal(t, 200, rr.Code)
}

func TestRename(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "old-name")
	f.deploySite(t, "bob", "theirs")
	var changed []string
	deps := f.deps
	deps.OnChange = func(s string) { changed = append(changed, s) }
	f.h = New(deps)

	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/sites/old-name", user: "alice", body: `{"slug":"new-name"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "new-name", out["slug"])
	require.Equal(t, "https://new-name.drop.example.com", out["url"])
	require.NotNil(t, out["currentDeploy"], "a rename carries the deploy pointer untouched")
	require.ElementsMatch(t, []string{"old-name", "new-name"}, changed, "both names leave the slug cache")

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/old-name", user: "alice"})
	require.Equal(t, 404, rr.Code, "the old name is free at once")
	// The title and detail matter as much as the status: the store's bare conflict is also a 409, so
	// a status-only assertion would pass on an answer that said only "Conflict" and left the client
	// guessing which of the request's fields was the problem.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/new-name", user: "alice", body: `{"slug":"theirs"}`})
	require.Equal(t, 409, rr.Code, "taken")
	require.Equal(t, "Slug taken", out["title"])
	require.Equal(t, "Another live site uses this name.", out["detail"])
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/new-name", user: "alice", body: `{"slug":"admin"}`})
	require.Equal(t, 409, rr.Code, "reserved")
	require.Equal(t, "Slug reserved", out["title"])
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/new-name", user: "alice", body: `{"slug":"Bad Name"}`})
	require.Equal(t, 400, rr.Code, "invalid")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/new-name", user: "bob", body: `{"slug":"mine-now"}`})
	require.Equal(t, 403, rr.Code)
	// Retention and slug in one request: both land.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/sites/new-name", user: "alice", body: `{"slug":"final","retention":"pinned"}`})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "final", out["slug"])
	require.Equal(t, "pinned", out["retention"])

	// The freed name is free for someone else to take, which is what "free at once" has to mean.
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/sites?slug=old-name", user: "bob",
		body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()

	// A rejected rename writes nothing: the site kept the name it had.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/final", user: "alice"})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "pinned", out["retention"])
}

// TestPatchWritesNothingWhenAFieldIsRejected is the promise the handler's comment makes: validation
// runs on the whole body before the first write, so a request that is half right changes nothing.
func TestPatchWritesNothingWhenAFieldIsRejected(t *testing.T) {
	f := newFixture(t)
	f.deploySite(t, "alice", "keep")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/sites/keep", user: "alice",
		body: `{"slug":"renamed","retention":"nonsense"}`})
	require.Equal(t, 400, rr.Code)
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/sites/keep", user: "alice"})
	require.Equal(t, 200, rr.Code, "the rename did not happen")
	require.Equal(t, "public", out["visibility"])
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/sites/renamed", user: "alice"})
	require.Equal(t, 404, rr.Code)

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/sites/keep", user: "alice",
		body: `{"visibility":"private","slug":"Bad Name"}`})
	require.Equal(t, 400, rr.Code)
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/sites/keep", user: "bob"})
	require.Equal(t, 200, rr.Code, "the visibility change did not happen either")
	require.Equal(t, "public", out["visibility"])
}
