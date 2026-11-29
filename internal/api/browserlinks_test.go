package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// withBrowserLinks switches browser links on, with the defaults, and rebuilds the handler.
func (f *fixture) withBrowserLinks() *fixture {
	f.deps.BrowserLinkTTL, f.deps.BrowserLinkSessionTTL = time.Hour, time.Hour
	f.h = New(f.deps)
	return f
}

func (f *fixture) askLink(t *testing.T, user, slugName, body string) (int, map[string]any) {
	t.Helper()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/" + slugName + "/browser-links", user: user, body: body, contentType: "application/json"})
	return rr.Code, out
}

// draft makes v2 of a live drop as a draft.
func (f *fixture) draft(t *testing.T, user, slugName string) string {
	t.Helper()
	return f.redeployOn(t, user, slugName, f.liveOf(t, slugName), false, map[string]string{"index.html": "<h1>v2</h1>"})
}

// draftOnly makes a new drop whose one version is a draft, so nothing is published on it.
func (f *fixture) draftOnly(t *testing.T, user, slugName string) {
	t.Helper()
	tk := f.ticket(t, user, `{"slug": "`+slugName+`", "retention": "30d", "visibility": "public"}`)
	rr, _ := f.uploadWith(t, tk["ticket"].(string), "application/zip", site(t, slugName))
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// linkRow reads the row a link's code names, through the same hash the route stores.
func (f *fixture) linkRow(t *testing.T, link string) *store.BrowserLink {
	t.Helper()
	u, err := url.Parse(link)
	require.NoError(t, err)
	code := u.Query().Get("code")
	l, err := f.st.BrowserLinks().Redeem(context.Background(), auth.HashToken(code), f.now)
	require.NoError(t, err, "the link's code names a stored row")
	return l
}

func TestAViewerGetsABrowserLinkToTheDrop(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	f.deployDrop(t, "alice", "lunch")
	f.grant(t, "lunch", "bob@example.com", "viewer")

	code, out := f.askLink(t, "bob", "lunch", "")
	require.Equal(t, 201, code, out)
	link := out["url"].(string)
	require.True(t, strings.HasPrefix(link, origin+"/auth/link?code=odl_"), link)
	require.Equal(t, f.now.Add(time.Hour).Format(time.RFC3339), out["expiresAt"])
	require.EqualValues(t, 3600, out["sessionSeconds"])
	require.EqualValues(t, 3600, out["expiresInSeconds"], "the link's life, so a caller never works it out on a clock of its own")

	row := f.linkRow(t, link)
	require.Equal(t, "BOB", row.UserID)
	require.Nil(t, row.Version)
	require.Equal(t, "/", row.Path)
	require.Nil(t, row.TokenID, "a session asked")
	require.Nil(t, row.GrantID)
	secret := strings.TrimPrefix(link, origin+"/auth/link?code=")
	require.NotContains(t, fmt.Sprintf("%+v %s %s", *row, row.Path, row.CodeHash), secret, "only the hash is kept, in no column")
	require.Equal(t, auth.HashToken(secret), row.CodeHash)
}

func TestABrowserLinkAnswerIsNotCached(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	f.deployDrop(t, "alice", "lunch")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/lunch/browser-links", user: "alice", contentType: "application/json"})
	require.Equal(t, 201, rr.Code)
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
}

func TestABrowserLinkRecordsTheCredentialThatAskedForIt(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	f.deployDrop(t, "alice", "lunch")
	f.users["alice-pat"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken, TokenID: "T-PAT"}
	f.users["alice-oauth"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken, GrantID: "G-1"}
	ctx := context.Background()
	require.NoError(t, f.st.Tokens().Create(ctx, &store.Token{ID: "T-PAT", UserID: "ALICE", Name: "ci", TokenHash: "hpat", Prefix: "hpathpat", ExpiresAt: f.now.Add(time.Hour), CreatedAt: f.now}))
	g := &store.OAuthGrant{ID: "G-1", UserID: "ALICE", ClientID: "https://client.example/meta", ClientName: "Claude Code",
		RefreshHash: "r1", RefreshSealed: "s1", IdleExpiresAt: f.now.Add(24 * time.Hour), ExpiresAt: f.now.Add(48 * time.Hour), CreatedAt: f.now}
	require.NoError(t, f.st.OAuthGrants().Create(ctx, g, &store.Token{ID: "T-OAUTH", UserID: "ALICE", Name: "Claude Code", TokenHash: "hoauth", Prefix: "hoauthho", ExpiresAt: f.now.Add(time.Hour), CreatedAt: f.now}))

	_, out := f.askLink(t, "alice-pat", "lunch", "")
	row := f.linkRow(t, out["url"].(string))
	require.Equal(t, "T-PAT", *row.TokenID)
	require.Nil(t, row.GrantID)

	_, out = f.askLink(t, "alice-oauth", "lunch", "")
	row = f.linkRow(t, out["url"].(string))
	require.Nil(t, row.TokenID, "an OAuth caller is recorded by its sign-in, not its access token")
	require.Equal(t, "G-1", *row.GrantID)
}

func TestABrowserLinkToAVersionNeedsAnEditor(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	f.deployDrop(t, "alice", "lunch")
	f.grant(t, "lunch", "bob@example.com", "viewer")
	draft := f.draft(t, "alice", "lunch")

	code, out := f.askLink(t, "bob", "lunch", `{"version": 2}`)
	require.Equal(t, 403, code, out)
	require.Equal(t, "Only the drop's owner, an editor or an admin can open a version.", out["detail"])

	code, out = f.askLink(t, "alice", "lunch", `{"version": 2, "path": "/about"}`)
	require.Equal(t, 201, code, out)
	row := f.linkRow(t, out["url"].(string))
	require.Equal(t, 2, *row.Version)
	require.Equal(t, "/about", row.Path)
	require.NotEmpty(t, draft)

	code, out = f.askLink(t, "alice", "lunch", `{"version": 7}`)
	require.Equal(t, 409, code, out)
	require.Equal(t, "v7 has no preview address.", out["detail"])
}

func TestABrowserLinkToADropWithNothingPublishedNeedsAVersion(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	f.draftOnly(t, "alice", "fresh")
	code, out := f.askLink(t, "alice", "fresh", "")
	require.Equal(t, 409, code, out)
	require.Equal(t, "Nothing is published on fresh yet. Ask for a version.", out["detail"])
	code, out = f.askLink(t, "alice", "fresh", `{"version": 1}`)
	require.Equal(t, 201, code, out)
}

func TestABrowserLinkIsRefusedOnADropTheCallerCannotSee(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=secret&retention=30d&visibility=private", user: "alice",
		body: zipOf(t, map[string]string{"index.html": "<h1>s</h1>"}), contentType: "application/zip"})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	f.svc.Wait()
	code, _ := f.askLink(t, "bob", "secret", "")
	require.Equal(t, 404, code, "the same answer as a name that does not exist")
	code, _ = f.askLink(t, "bob", "nothing-here", "")
	require.Equal(t, 404, code)
}

// A link's path is checked when the link is made: it must be a path on the drop's own address, so
// nothing in the stored row can send the browser elsewhere.
func TestABrowserLinkPathMustBeOnTheDropsOwnAddress(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	f.deployDrop(t, "alice", "lunch")
	for _, bad := range []string{"//evil.example", `/\evil.example`, "https://evil.example", "evil", "/a\nb", "/" + strings.Repeat("a", 2048)} {
		code, out := f.askLink(t, "alice", "lunch", `{"path": `+jsonString(bad)+`}`)
		require.Equal(t, 400, code, "%q: %v", bad, out)
	}
	code, out := f.askLink(t, "alice", "lunch", `{"path": "/a?x=1#h"}`)
	require.Equal(t, 201, code, out)
	require.Equal(t, "/a?x=1#h", f.linkRow(t, out["url"].(string)).Path, "a query and a fragment are kept as they are")
}

func TestBrowserLinksSwitchedOffAnswer404(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "lunch")
	code, out := f.askLink(t, "alice", "lunch", "")
	require.Equal(t, 404, code)
	require.Equal(t, "Browser links are switched off on this instance.", out["detail"])
	require.NotContains(t, Features(), "browserLinks")
	f.withBrowserLinks()
	require.Contains(t, Features(), "browserLinks")
}

func TestABrowserLinkWritesOneEventWithoutItsCode(t *testing.T) {
	f, buf := eventFixture(t)
	f.withBrowserLinks()
	f.deployDrop(t, "alice", "lunch")
	buf.Reset()
	_, out := f.askLink(t, "alice", "lunch", "")
	code := strings.TrimPrefix(out["url"].(string), origin+"/auth/link?code=")
	evs := events(buf)
	require.Len(t, evs, 1)
	require.Equal(t, "drop.link.create", evs[0]["event"])
	require.Equal(t, "lunch", evs[0]["target"])
	require.NotContains(t, buf.String(), code, "the code is never logged")
}

func TestABrowserLinkVersionMustBeAVersionNumber(t *testing.T) {
	f := newFixture(t).withBrowserLinks()
	f.deployDrop(t, "alice", "lunch")
	code, out := f.askLink(t, "alice", "lunch", `{"version": -1}`)
	require.Equal(t, 400, code, out)
	require.Equal(t, "version is a version number, 1 or more.", out["detail"])
}
