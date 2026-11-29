package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// linkFixture is a drop host that authenticates as production does, with the visitor cookie, a bearer
// token or a browser link's cookie, serving lunch (live) and dinner (live), both owned by U.
func linkFixture(t *testing.T) (*fixture, *auth.Codec) {
	t.Helper()
	f := newFixture(t, nil, 5<<20)
	f.publish(t, "dinner", map[string]string{"index.html": "<h1>dinner</h1>"})
	f.publish(t, "lunch", map[string]string{"index.html": "<h1>lunch</h1>"})
	codec, err := auth.NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	f.visitor = &CookieVisitor{Codec: codec, Bearer: &auth.TokenAuth{Store: f.st, Now: f.nowFn}, Users: NewStoreAccess(f.st, f.nowFn),
		TTL: time.Hour, PublicBaseURL: "https://drop.example.com", Now: f.nowFn, Links: true}
	f.rebind(f.blob, 5<<20)
	return f, codec
}

// linkTo is a browser link's cookie for user on the drop with id dropID, as a Cookie header.
func linkTo(t *testing.T, f *fixture, codec *auth.Codec, user, dropID string) map[string]string {
	t.Helper()
	c := linkCookie(t, codec, auth.LinkClaims{UserID: user, DropID: dropID, IssuedAt: f.now.Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()})
	return map[string]string{"Cookie": c.Name + "=" + c.Value, "Accept": "text/html"}
}

func TestALinkSessionOpensItsOwnDrop(t *testing.T) {
	f, codec := linkFixture(t)
	rr := f.get("GET", "lunch", "/", linkTo(t, f, codec, "U", "S-lunch"))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "<h1>lunch</h1>")
}

func TestALinkSessionOpensNoOtherDrop(t *testing.T) {
	f, codec := linkFixture(t)
	hdr := linkTo(t, f, codec, "U", "S-lunch")

	rr := f.get("GET", "dinner", "/", hdr)
	require.Equal(t, http.StatusFound, rr.Code, "a navigation to another drop goes to sign-in")
	require.Contains(t, rr.Header().Get("Location"), "https://drop.example.com/auth/login?return_to=")
	require.NotContains(t, rr.Body.String(), "dinner</h1>")
	for _, c := range rr.Result().Cookies() {
		require.NotEqual(t, codec.Name(auth.CookieLink), c.Name, "the link cookie is left for its own drop")
	}

	rr = f.get("GET", "never-was", "/", hdr)
	require.Equal(t, http.StatusFound, rr.Code, "an unknown name answers the same, so a link session learns nothing about names")

	rr = f.get("GET", "dinner", "/style.css", map[string]string{"Cookie": hdr["Cookie"], "Accept": "text/css"})
	require.Equal(t, http.StatusUnauthorized, rr.Code, "a subresource on another drop gets the 401")
}

func TestALinkSessionOnAPlatformRouteOfAnotherDropIs401(t *testing.T) {
	f, codec := linkFixture(t)
	f.withPlatform(true)
	script := linkTo(t, f, codec, "U", "S-lunch")
	script["Accept"] = "application/json"
	rr := f.get("GET", "dinner", "/_dropshelf/me", script)
	require.Equal(t, http.StatusUnauthorized, rr.Code, rr.Body.String())
	rr = f.get("GET", "lunch", "/_dropshelf/me", script)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var me map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &me))
	require.Equal(t, "U", me["id"], "inside its drop the session is the member")
	require.Equal(t, true, me["canEdit"], "with the member's own rights")
}

// A link session previews a version only when its member could preview it signed in.
func TestALinkSessionPreviewsWhatItsMemberMayPreview(t *testing.T) {
	f, codec := linkFixture(t)
	ctx := context.Background()
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", Name: "Viewer", CreatedAt: f.now, LastLoginAt: f.now}))
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "v@example.com", Role: store.RoleViewer, AddedBy: "U", AddedAt: f.now}))

	owner := f.onVersion("GET", "lunch", f.live.Version, "/", linkTo(t, f, codec, "U", "S-lunch"))
	require.Equal(t, http.StatusOK, owner.Code, owner.Body.String())
	require.Contains(t, owner.Body.String(), "<h1>lunch</h1>")

	viewer := f.onVersion("GET", "lunch", f.live.Version, "/", linkTo(t, f, codec, "V", "S-lunch"))
	require.Equal(t, http.StatusNotFound, viewer.Code, "a viewer gets the unknown-address page, as when signed in")
	page := f.get("GET", "lunch", "/", linkTo(t, f, codec, "V", "S-lunch"))
	require.Equal(t, http.StatusOK, page.Code, "while the drop's own address serves them")
}

// A drop deleted and its name taken by a new drop: the old session names the old drop's id, and the
// new drop is another drop.
func TestALinkSessionDoesNotFollowItsNameToANewDrop(t *testing.T) {
	f, codec := linkFixture(t)
	hdr := linkTo(t, f, codec, "U", "S-lunch")
	ctx := context.Background()
	require.NoError(t, f.st.Drops().SoftDelete(ctx, "S-lunch", store.ReasonDeleted, f.now))
	days := 7
	require.NoError(t, f.st.Drops().Create(ctx, &store.Drop{Type: store.TypeSite, ID: "S-lunch-2", Slug: "lunch", OwnerID: "U", RetentionDays: &days, CreatedAt: f.now, UpdatedAt: f.now}))
	f.drops.Invalidate("lunch")
	rr := f.get("GET", "lunch", "/", hdr)
	require.Equal(t, http.StatusFound, rr.Code, rr.Body.String())
	require.Contains(t, rr.Header().Get("Location"), "/auth/login?return_to=")
}

// Through the whole drop host: a signed-out sign-in beside a good link serves the link's drop.
func TestALinkSessionServesItsDropBesideALapsedSignIn(t *testing.T) {
	f, codec := linkFixture(t)
	visitor, err := codec.Seal(auth.CookieVisitor, auth.SessionClaims{UserID: "U", IssuedAt: f.now.Add(-time.Hour).Unix(), ExpiresAt: f.now.Add(time.Hour).Unix()})
	require.NoError(t, err)
	require.NoError(t, f.st.Users().SetSessionsValidAfter(context.Background(), "U", f.now.Add(-30*time.Minute)))
	f.access = NewStoreAccess(f.st, f.nowFn)
	hdr := linkTo(t, f, codec, "U", "S-lunch")
	hdr["Cookie"] += "; " + codec.Name(auth.CookieVisitor) + "=" + visitor
	rr := f.get("GET", "lunch", "/", hdr)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "<h1>lunch</h1>")
}

// A script's request to a platform path of a name that does not exist, under a link session, gets the
// same 401 as another drop's, not a 404 that would say the name is free.
func TestALinkSessionGets401OnAPlatformPathOfAnUnknownName(t *testing.T) {
	f, codec := linkFixture(t)
	f.withPlatform(true)
	script := linkTo(t, f, codec, "U", "S-lunch")
	script["Accept"] = "application/json"
	rr := f.get("GET", "never-was", "/_dropshelf/me", script)
	require.Equal(t, http.StatusUnauthorized, rr.Code, rr.Body.String())
}
