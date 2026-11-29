package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/store"
)

// headerVisitor authenticates the user X-Test-User names, the way internal/api's headerAuth does,
// so one fixture can be several members. No header is a refused credential. Its stream check reads
// the user row through the gate, as CookieVisitor's does.
type headerVisitor struct{ users UserGate }

func (v headerVisitor) StreamCheck(ctx context.Context, r *http.Request, _ *auth.Principal, _ time.Time) StreamVerdict {
	u := r.Header.Get("X-Test-User")
	if u == "" {
		return StreamRefuse
	}
	st, err := v.users.UserState(ctx, u)
	if err != nil {
		return StreamUnavailable
	}
	if st.Missing || st.Disabled || auth.SignedOut(0, st.SessionsValidAfter) {
		return StreamRefuse
	}
	return StreamKeep
}

func (headerVisitor) Authenticate(_ http.ResponseWriter, r *http.Request) (*auth.Principal, error) {
	u := r.Header.Get("X-Test-User")
	if u == "" {
		return nil, auth.ErrUnauthenticated
	}
	return &auth.Principal{UserID: u, Kind: auth.KindSession}, nil
}

func (headerVisitor) Challenge(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusTeapot)
}

// withPlatform gives the fixture three members besides its owner U (ALICE with a provider picture,
// BOB with an uploaded avatar, ADMIN an admin), a Platform, and a handler rebuilt over both and the
// header visitor.
func (f *fixture) withPlatform(enabled bool) *fixture {
	f.t.Helper()
	ctx := context.Background()
	for _, u := range []*store.User{
		{ID: "ALICE", Email: "alice@example.com", Name: "Alice", Picture: "https://pics.example/alice.png", Groups: []string{"sales"}},
		{ID: "BOB", Email: "bob@example.com", Name: "Bob"},
		{ID: "ADMIN", Email: "admin@example.com", Name: "Admin", IsAdmin: true},
	} {
		u.CreatedAt, u.LastLoginAt = f.now, f.now
		require.NoError(f.t, f.st.Users().Create(ctx, u))
	}
	hash := "9c1d"
	require.NoError(f.t, f.st.Users().SetAvatar(ctx, "BOB", &hash, "image/png"))
	require.NoError(f.t, f.blob.Put(ctx, "users/BOB/avatar", strings.NewReader("PNG"), 3, blob.PutOptions{ContentType: "image/png"}))
	f.plat = NewPlatform(PlatformConfig{
		DBEnabled:                enabled,
		Limits:                   store.DocLimits{MaxCollectionsPerDrop: 50, MaxDocsPerDrop: 20000, MaxDocsPerMember: 5000, MaxBytesPerDrop: 64 << 20, MaxDocBytes: 64 << 10},
		WritesPerMinutePerMember: 300, PublicBaseURL: "https://drop.example.com", Version: "test",
	}, f.st, f.nowFn, f.log)
	// A test that brought its own visitor keeps it; the default one-user visitor becomes the header's.
	if _, ok := f.visitor.(OpenVisitor); ok {
		f.visitor = headerVisitor{users: f.access.(*StoreAccess)}
	}
	f.rebind(f.blob, 5<<20)
	return f
}

func (f *fixture) platformRequest(method, slug, path, user, body string, hdr map[string]string) *http.Request {
	var rd *bytes.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, "https://"+slug+".drop.example.com"+path, rd)
	r.Header.Set("Origin", "https://"+slug+".drop.example.com")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if user != "" {
		r.Header.Set("X-Test-User", user)
	}
	for k, v := range hdr {
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	return r.WithContext(WithSlug(r.Context(), slug))
}

func (f *fixture) serve(r *http.Request) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, r)
	return rr
}

func (f *fixture) platform(method, slug, path, user, body string, hdr map[string]string) *httptest.ResponseRecorder {
	return f.serve(f.platformRequest(method, slug, path, user, body, hdr))
}

func (f *fixture) platformOnVersion(method, slug string, version int, path, user, body string, hdr map[string]string) *httptest.ResponseRecorder {
	host := "v" + strconv.Itoa(version) + "--" + slug + ".drop.example.com"
	r := f.platformRequest(method, slug, path, user, body, hdr)
	r.Host = host
	r.Header.Set("Origin", "https://"+host)
	return f.serve(r.WithContext(WithPreviewVersion(r.Context(), version)))
}

func (f *fixture) setVisibility(t *testing.T, slug, visibility string) {
	t.Helper()
	require.NoError(t, f.st.Drops().SetVisibility(context.Background(), "S-"+slug, visibility, f.now))
	f.drops.Invalidate(slug)
}

func (f *fixture) softDelete(t *testing.T, slug string) {
	t.Helper()
	require.NoError(t, f.st.Drops().SoftDelete(context.Background(), "S-"+slug, "user", f.now))
	f.drops.Invalidate(slug)
}

// decodeJSON reads a body keeping numbers as json.Number, so a test can say which number it saw.
func decodeJSON(t *testing.T, b []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	require.NoError(t, dec.Decode(v))
}

func TestPlatformRoutesAreOffUntilEnabled(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(false)
	f.publish(t, "lunch", map[string]string{"index.html": "<p>hi</p>"})
	rr := f.platform("GET", "lunch", "/_dropshelf/db/votes", "ALICE", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Contains(t, rr.Body.String(), "this instance does not enable the drop database")
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	rr = f.platform("GET", "lunch", "/_dropshelf/me", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, "me belongs to the platform base, not the switch")
	rr = f.platform("GET", "lunch", ScriptPath, "", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, "so does the script")
}

func TestMeAndUsers(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("GET", "lunch", "/_dropshelf/me", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.JSONEq(t, `{"id":"ALICE","email":"alice@example.com","name":"Alice","picture":"https://pics.example/alice.png","avatarUrl":null,"admin":false,"canEdit":`+strconv.FormatBool(f.drop.OwnerID == "ALICE")+`}`, rr.Body.String())
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	rr = f.platform("GET", "lunch", "/_dropshelf/users?id=ALICE,BOB,NOBODY", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.JSONEq(t, `{"ALICE":{"name":"Alice","picture":"https://pics.example/alice.png","avatarUrl":null},"BOB":{"name":"Bob","avatarUrl":"/_dropshelf/avatar/BOB?v=9c1d"}}`, rr.Body.String())
	rr = f.platform("GET", "lunch", "/_dropshelf/users?id="+strings.Repeat("X,", 101), "ALICE", "", nil)
	require.Equal(t, http.StatusBadRequest, rr.Code, "at most 100 ids")
	// A request without id is a mistyped parameter (ids=, user=), not a question about nobody: an
	// empty 200 reads as "no such user" (MCP loop run two).
	rr = f.platform("GET", "lunch", "/_dropshelf/users?ids=ALICE", "ALICE", "", nil)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Contains(t, rr.Body.String(), "id=")
}

func TestTheAvatarRoute(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("GET", "lunch", "/_dropshelf/avatar/BOB?v=9c1d", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "PNG", rr.Body.String())
	require.Equal(t, "image/png", rr.Header().Get("Content-Type"))
	require.Equal(t, `"9c1d"`, rr.Header().Get("ETag"))
	require.Equal(t, "private, max-age=31536000", rr.Header().Get("Cache-Control"), "the second cache exemption")
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))
	rr = f.platform("GET", "lunch", "/_dropshelf/avatar/BOB?v=9c1d", "ALICE", "", map[string]string{"If-None-Match": `"9c1d"`})
	require.Equal(t, http.StatusNotModified, rr.Code)
	rr = f.platform("HEAD", "lunch", "/_dropshelf/avatar/BOB", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Empty(t, rr.Body.String())
	rr = f.platform("GET", "lunch", "/_dropshelf/avatar/ALICE", "BOB", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code, "no upload")
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	rr = f.platform("GET", "lunch", "/_dropshelf/avatar/NOBODY", "BOB", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code, "unknown id")
	f.setVisibility(t, "lunch", "restricted")
	rr = f.platform("GET", "lunch", "/_dropshelf/avatar/BOB", "ALICE", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code, "a non-viewer gets the static branch's answer")
}

func TestTheScriptIsCachedAndVersioned(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("GET", "lunch", ScriptPath, "", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "text/javascript; charset=utf-8", rr.Header().Get("Content-Type"))
	require.Equal(t, "public, max-age=300", rr.Header().Get("Cache-Control"))
	require.Equal(t, `"test"`, rr.Header().Get("ETag"))
	require.Contains(t, rr.Body.String(), "export default")
	rr = f.platform("GET", "lunch", ScriptPath, "", "", map[string]string{"If-None-Match": `"test"`})
	require.Equal(t, http.StatusNotModified, rr.Code)
}

func TestCollectionCRUDAndTheFlatRepresentation(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{"place":"Taco Truck","score":3}`, nil)
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var doc map[string]any
	decodeJSON(t, rr.Body.Bytes(), &doc)
	require.Equal(t, "Taco Truck", doc["place"])
	require.Equal(t, "ALICE", doc["createdBy"])
	require.Equal(t, "ALICE", doc["updatedBy"])
	require.NotEmpty(t, doc["id"])
	require.NotZero(t, doc["rev"])
	require.Regexp(t, `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`, doc["createdAt"], "RFC 3339 UTC, milliseconds")
	id := doc["id"].(string)

	rr = f.platform("GET", "lunch", "/_dropshelf/db/votes/"+id, "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, "any viewer reads")
	rr = f.platform("PATCH", "lunch", "/_dropshelf/db/votes/"+id, "ALICE", `{"score":5,"place":null}`, nil)
	require.Equal(t, http.StatusOK, rr.Code)
	doc = nil // decoding into a filled map would keep the key the patch removed
	decodeJSON(t, rr.Body.Bytes(), &doc)
	require.Equal(t, json.Number("5"), doc["score"])
	_, hasPlace := doc["place"]
	require.False(t, hasPlace, "null removed the key")
	rr = f.platform("PATCH", "lunch", "/_dropshelf/db/votes/"+id, "BOB", `{"score":1}`, nil)
	require.Equal(t, http.StatusForbidden, rr.Code, "not the creator")
	rr = f.platform("PATCH", "lunch", "/_dropshelf/db/votes/"+id, "ADMIN", `{"score":1}`, nil)
	require.Equal(t, http.StatusOK, rr.Code, "an admin may")
	rr = f.platform("PUT", "lunch", "/_dropshelf/db/votes/mine", "BOB", `{"x":1}`, nil)
	require.Equal(t, http.StatusCreated, rr.Code, "put creates")
	rr = f.platform("PUT", "lunch", "/_dropshelf/db/votes/mine", "BOB", `{"x":2}`, nil)
	require.Equal(t, http.StatusOK, rr.Code, "and replaces")
	rr = f.platform("POST", "lunch", "/_dropshelf/db/votes?id=mine", "BOB", `{}`, nil)
	require.Equal(t, http.StatusConflict, rr.Code)
	rr = f.platform("DELETE", "lunch", "/_dropshelf/db/votes/mine", "ALICE", "", nil)
	require.Equal(t, http.StatusForbidden, rr.Code)
	rr = f.platform("DELETE", "lunch", "/_dropshelf/db/votes/mine", "BOB", "", nil)
	require.Equal(t, http.StatusNoContent, rr.Code)
	rr = f.platform("GET", "lunch", "/_dropshelf/db/votes/mine", "BOB", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code)
}

func TestBodiesAreCheckedBeforeTheStore(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	cases := []struct {
		body   string
		status int
		detail string
	}{
		{`[1,2]`, http.StatusUnprocessableEntity, "a document is a JSON object"},
		{`"text"`, http.StatusUnprocessableEntity, "a document is a JSON object"},
		{`{"id":"x"}`, http.StatusBadRequest, "reserved"},
		{`{"rev":1}`, http.StatusBadRequest, "reserved"},
		{`{"createdAt":"now"}`, http.StatusBadRequest, "reserved"},
		{`{not json`, http.StatusBadRequest, "malformed"},
		{`{"pad":"` + strings.Repeat("x", 70000) + `"}`, http.StatusRequestEntityTooLarge, "maxDocBytes"},
	}
	for _, c := range cases {
		rr := f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", c.body, nil)
		require.Equal(t, c.status, rr.Code, c.body[:min(len(c.body), 20)])
		require.Contains(t, rr.Body.String(), c.detail)
	}
	rr := f.platform("POST", "lunch", "/_dropshelf/db/_votes", "ALICE", `{}`, nil)
	require.Equal(t, http.StatusBadRequest, rr.Code, "a collection may not start with _")
	rr = f.platform("POST", "lunch", "/_dropshelf/db/votes?id=_events", "ALICE", `{}`, nil)
	require.Equal(t, http.StatusBadRequest, rr.Code, "nor an id")
	rr = f.platform("POST", "lunch", "/_dropshelf/db/votes?id=BOB", "ALICE", `{}`, nil)
	require.Equal(t, http.StatusForbidden, rr.Code, "a member's id is that member's")
	rr = f.platform("PUT", "lunch", "/_dropshelf/db/votes/ALICE", "ALICE", `{}`, nil)
	require.Equal(t, http.StatusCreated, rr.Code, "and theirs to take")
	rr = f.platform("PUT", "lunch", "/_dropshelf/db/votes/BOB", "U", `{}`, nil)
	require.Equal(t, http.StatusForbidden, rr.Code, "not even the owner may occupy a member's slot")
	rr = f.platform("PUT", "lunch", "/_dropshelf/db/votes/ALICE", "U", `{"by":"owner"}`, nil)
	require.Equal(t, http.StatusOK, rr.Code, "but the owner may replace what the member put there")
	for _, method := range []string{"GET", "PATCH", "PUT", "DELETE"} {
		body := ""
		if method == "PATCH" || method == "PUT" {
			body = `{}`
		}
		rr = f.platform(method, "lunch", "/_dropshelf/db/votes/_x", "ALICE", body, nil)
		require.Equal(t, http.StatusBadRequest, rr.Code, "%s of an id starting with _", method)
	}
}

func TestSameOriginIsEnforcedThreeWays(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{}`, map[string]string{"Origin": "https://other.drop.example.com"})
	require.Equal(t, http.StatusForbidden, rr.Code, "a sibling's Origin")
	rr = f.platform("GET", "lunch", "/_dropshelf/db/votes", "ALICE", "", map[string]string{"Sec-Fetch-Site": "same-site"})
	require.Equal(t, http.StatusForbidden, rr.Code, "a sibling is same-site, not same-origin")
	rr = f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{}`, map[string]string{"Content-Type": "text/plain"})
	require.Equal(t, http.StatusUnsupportedMediaType, rr.Code, "a body must be JSON")
	rr = f.platform("DELETE", "lunch", "/_dropshelf/db/votes/nothing", "ALICE", "", map[string]string{"Content-Type": ""})
	require.Equal(t, http.StatusNotFound, rr.Code, "a DELETE needs no content type and reaches the store")
	// Behind an https public base URL the server may see plain http; Origin is judged against the
	// public scheme.
	r := f.platformRequest("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{}`, map[string]string{"Origin": "https://lunch.drop.example.com"})
	r.URL.Scheme = "http"
	rr = f.serve(r)
	require.Equal(t, http.StatusCreated, rr.Code)
}

func TestListingFiltersOrdersAndPages(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	for _, body := range []string{`{"place":"Taco Truck","score":3}`, `{"place":"Salad Bar","score":5}`, `{"place":"Taco Truck"}`} {
		require.Equal(t, http.StatusCreated, f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", body, nil).Code)
	}
	rr := f.platform("GET", "lunch", "/_dropshelf/db/votes?where=place:eq:Taco%20Truck&orderBy=score&order=desc", "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var page struct {
		Items []map[string]any `json:"items"`
		Next  *string          `json:"next"`
	}
	decodeJSON(t, rr.Body.Bytes(), &page)
	require.Len(t, page.Items, 2)
	require.Equal(t, json.Number("3"), page.Items[0]["score"])
	require.Nil(t, page.Next)
	rr = f.platform("GET", "lunch", "/_dropshelf/db/votes?limit=2", "BOB", "", nil)
	decodeJSON(t, rr.Body.Bytes(), &page)
	require.Len(t, page.Items, 2)
	require.NotNil(t, page.Next)
	rr = f.platform("GET", "lunch", "/_dropshelf/db/votes?limit=2&after="+*page.Next, "BOB", "", nil)
	decodeJSON(t, rr.Body.Bytes(), &page)
	require.Len(t, page.Items, 1)
	for _, bad := range []string{"?where=x", "?where=x:eq:{\"a\":1}", "?orderBy=createdBy", "?limit=0", "?limit=201", "?after=nope", "?where=x:in:1"} {
		rr = f.platform("GET", "lunch", "/_dropshelf/db/votes"+bad, "BOB", "", nil)
		require.Equal(t, http.StatusBadRequest, rr.Code, bad)
	}
}

func TestVisibilityQuotaAndRate(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.setVisibility(t, "lunch", store.VisibilityRestricted)
	rr := f.platform("GET", "lunch", "/_dropshelf/db/votes", "BOB", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code, "a non-viewer is told what an unknown name is told")
	rr = f.platform("GET", "lunch", "/_dropshelf/db/votes", "U", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, "the owner")
	f.setVisibility(t, "lunch", store.VisibilityPublic)

	f.plat.Cfg.Limits.MaxDocsPerDrop = 1
	require.Equal(t, http.StatusCreated, f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{}`, nil).Code)
	rr = f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{}`, nil)
	require.Equal(t, http.StatusInsufficientStorage, rr.Code)
	require.Empty(t, rr.Header().Get("Retry-After"), "a full drop stays full")
	require.Contains(t, rr.Body.String(), "docs")

	f.plat.Cfg.Limits.MaxDocsPerDrop = 1000
	f.plat.Cfg.WritesPerMinutePerMember = 2
	f.plat.resetLimiter()
	require.Equal(t, http.StatusCreated, f.platform("POST", "lunch", "/_dropshelf/db/votes", "BOB", `{}`, nil).Code)
	require.Equal(t, http.StatusCreated, f.platform("POST", "lunch", "/_dropshelf/db/votes", "BOB", `{}`, nil).Code)
	rr = f.platform("POST", "lunch", "/_dropshelf/db/votes", "BOB", `{}`, nil)
	require.Equal(t, http.StatusTooManyRequests, rr.Code)
	require.NotEmpty(t, rr.Header().Get("Retry-After"))
	require.Equal(t, http.StatusCreated, f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{}`, nil).Code, "per member")
}

func TestPlatformOnAVersionHostIsForManagers(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platformOnVersion("GET", "lunch", f.live.Version, "/_dropshelf/db/votes", "BOB", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	rr = f.platformOnVersion("GET", "lunch", f.live.Version, "/_dropshelf/db/votes", "U", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, "the owner, against the same data")
	rr = f.platformOnVersion("GET", "lunch", 9, "/_dropshelf/db/votes", "U", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code, "a version that does not exist")
}

func TestPlatformAnswersProblemsForADeletedDrop(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.softDelete(t, "lunch")
	rr := f.platform("GET", "lunch", "/_dropshelf/db/votes", "ALICE", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Contains(t, rr.Body.String(), "deleted")
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"), "a restore must not be masked")
}

func TestRouteLabels(t *testing.T) {
	r := httptest.NewRequest("GET", "https://lunch.drop.example.com/a.css", nil)
	require.Equal(t, "drop", RouteLabel(r))
	r.Pattern = "GET /_dropshelf/db/{collection}"
	require.Equal(t, "platform.db.list", RouteLabel(r))
	r.Pattern = "GET /_dropshelf/db/{collection}/_events"
	require.Equal(t, "platform.db.events", RouteLabel(r))
	require.Equal(t, "platform.script", RouteLabel(httptest.NewRequest("GET", "https://lunch.drop.example.com"+ScriptPath, nil)))
}

// Every answer on a platform path is a problem, never a page (design section 5.1): the challenge to
// a script, an unknown name, a visitor who may not see the drop. A navigation still gets the login.
func TestPlatformAnswersProblemsWhereTheStaticBranchAnswersPages(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("GET", "lunch", "/_dropshelf/me", "", "", nil)
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	require.Contains(t, rr.Body.String(), `"title":"Sign-in required"`)
	require.Contains(t, rr.Body.String(), "Open the drop in a browser tab to sign in, then retry")
	rr = f.platform("GET", "lunch", "/_dropshelf/me", "", "", map[string]string{"Sec-Fetch-Mode": "navigate"})
	require.Equal(t, http.StatusTeapot, rr.Code, "a navigation gets the visitor's own challenge")

	rr = f.platform("GET", "nosuch", "/_dropshelf/db/votes", "ALICE", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"), "an unknown name")
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"), "a 404 for a name must not outlive its creation")

	f.setVisibility(t, "lunch", store.VisibilityRestricted)
	rr = f.platform("GET", "lunch", "/_dropshelf/db/votes", "ALICE", "", nil)
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"), "a non-viewer")
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"), "nor a refusal outlive a grant")
	require.NotContains(t, rr.Body.String(), "Ada Owner", "a private name is not confirmed, nor its owner named")
}

type recordedMetrics struct{ writes, refusals []string }

func (m *recordedMetrics) PlatformWrite(op, result string) {
	m.writes = append(m.writes, op+" "+result)
}
func (m *recordedMetrics) PlatformAssetBytes(int64) {}

func (m *recordedMetrics) PlatformRefusal(status int) {
	m.refusals = append(m.refusals, strconv.Itoa(status))
}

// The write metrics of design 8.2: every write by op and outcome, and the three refusals an operator
// watches (413, 429, 507) by status.
func TestWritesAndRefusalsAreCounted(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	m := &recordedMetrics{}
	f.plat.Metrics = m
	require.Equal(t, http.StatusCreated, f.platform("POST", "lunch", "/_dropshelf/db/votes?id=a", "ALICE", `{}`, nil).Code)
	require.Equal(t, http.StatusOK, f.platform("PATCH", "lunch", "/_dropshelf/db/votes/a", "ALICE", `{"x":1}`, nil).Code)
	require.Equal(t, http.StatusForbidden, f.platform("DELETE", "lunch", "/_dropshelf/db/votes/a", "BOB", "", nil).Code)
	require.Equal(t, http.StatusRequestEntityTooLarge, f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{"pad":"`+strings.Repeat("x", 70000)+`"}`, nil).Code)
	f.plat.Cfg.Limits.MaxDocsPerDrop = 1
	require.Equal(t, http.StatusInsufficientStorage, f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{}`, nil).Code)
	f.plat.Cfg.WritesPerMinutePerMember = 0
	f.plat.resetLimiter()
	require.Equal(t, http.StatusTooManyRequests, f.platform("PUT", "lunch", "/_dropshelf/db/votes/a", "ALICE", `{}`, nil).Code)
	require.Equal(t, []string{"create ok", "patch ok", "delete refused", "create refused"}, m.writes)
	require.Equal(t, []string{"413", "507", "429"}, m.refusals)
}

// TestAnEditorChangesAnotherMembersDocument: an editor is a manager of the drop's data on the drop
// host, and a viewer grant is not (design 2026-10-04 section 7.2).
func TestAnEditorChangesAnotherMembersDocument(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	rr := f.platform("POST", "lunch", "/_dropshelf/db/votes", "ALICE", `{"place":"Pho"}`, nil)
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var doc map[string]any
	decodeJSON(t, rr.Body.Bytes(), &doc)
	id := doc["id"].(string)

	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "bob@example.com", Role: store.RoleViewer, AddedBy: f.drop.OwnerID, AddedAt: f.now}))
	rr = f.platform("PATCH", "lunch", "/_dropshelf/db/votes/"+id, "BOB", `{"place":"Tacos"}`, nil)
	require.Equal(t, http.StatusForbidden, rr.Code, "a viewer grant is not an edit")
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "bob@example.com", Role: store.RoleEditor, AddedBy: f.drop.OwnerID, AddedAt: f.now}))
	rr = f.platform("PATCH", "lunch", "/_dropshelf/db/votes/"+id, "BOB", `{"place":"Tacos"}`, nil)
	require.Equal(t, http.StatusOK, rr.Code, "an editor may change another member's document")
	rr = f.platform("DELETE", "lunch", "/_dropshelf/db/votes/"+id, "BOB", "", nil)
	require.Equal(t, http.StatusNoContent, rr.Code, "and delete it")
}

// countingEdit counts the CanEdit decisions the drop host asks for.
type countingEdit struct {
	Access
	calls *int
}

func (c countingEdit) CanEdit(ctx context.Context, userID string, drop *store.Drop) (bool, error) {
	*c.calls++
	return c.Access.CanEdit(ctx, userID, drop)
}

// TestThePlatformAsksAboutEditingOnlyWhenItMatters: whether the visitor may edit decides only a
// change to another member's document and a version host. Reads, creates and the identity routes
// never ask, so they cost no grants query and keep working through a grants-table outage.
func TestThePlatformAsksAboutEditingOnlyWhenItMatters(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	calls := 0
	f.access = countingEdit{Access: f.access, calls: &calls}
	f.rebind(f.blob, 5<<20)

	rr := f.platform("POST", "lunch", "/_dropshelf/db/votes", "BOB", `{"place":"Pho"}`, nil)
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var doc map[string]any
	decodeJSON(t, rr.Body.Bytes(), &doc)
	for _, path := range []string{"/_dropshelf/db/votes", "/_dropshelf/db/votes/" + doc["id"].(string), "/_dropshelf/users?id=BOB"} {
		rr = f.platform("GET", "lunch", path, "BOB", "", nil)
		require.Equal(t, http.StatusOK, rr.Code, path)
	}
	require.Zero(t, calls, "a create and three reads ask nothing about editing")

	rr = f.platform("PATCH", "lunch", "/_dropshelf/db/votes/"+doc["id"].(string), "BOB", `{"place":"Tacos"}`, nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, 1, calls, "a change does")

	rr = f.platform("GET", "lunch", "/_dropshelf/me", "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, 2, calls, "and so does me, which answers canEdit")
}

// canEditOf is canEdit as /_dropshelf/me answers it for a member.
func canEditOf(t *testing.T, f *fixture, user string) bool {
	t.Helper()
	rr := f.platform("GET", "lunch", "/_dropshelf/me", user, "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var me map[string]any
	decodeJSON(t, rr.Body.Bytes(), &me)
	can, ok := me["canEdit"].(bool)
	require.True(t, ok, "canEdit is always a boolean: %s", rr.Body.String())
	return can
}

// TestMeSaysWhetherTheVisitorCanEdit: canEdit is the answer the drop host itself acts on when a
// member changes someone else's document, so a page's controls and the host's refusals agree.
func TestMeSaysWhetherTheVisitorCanEdit(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	require.True(t, canEditOf(t, f, f.drop.OwnerID), "the owner")
	require.True(t, canEditOf(t, f, "ADMIN"), "an admin")
	require.False(t, canEditOf(t, f, "BOB"), "a member who can only open it")
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "bob@example.com", Role: store.RoleViewer, AddedBy: f.drop.OwnerID, AddedAt: f.now}))
	require.False(t, canEditOf(t, f, "BOB"), "a viewer grant is not an edit")
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "bob@example.com", Role: store.RoleEditor, AddedBy: f.drop.OwnerID, AddedAt: f.now}))
	require.True(t, canEditOf(t, f, "BOB"), "an editor")
}

// TestACancelledRequestIsNotAnError: a visitor who closes the tab mid-request cancels its context,
// and whatever the request waited on answers with that. Nothing failed, so nothing is logged as an
// error: the line is there at Debug. A failure for a request still waiting is an error as before.
func TestACancelledRequestIsNotAnError(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	buf := f.captureLog(slog.LevelDebug)

	for _, path := range []string{"/_dropshelf/db/votes", "/_dropshelf/me", "/"} {
		r := f.platformRequest("GET", "lunch", path, "ALICE", "", nil)
		ctx, cancel := context.WithCancel(r.Context())
		cancel()
		f.serve(r.WithContext(ctx))
	}
	require.NotContains(t, buf.String(), "level=ERROR", "the visitor left: %s", buf.String())
	require.Contains(t, buf.String(), "level=DEBUG", "the cancelled request is still on record")
	require.Contains(t, buf.String(), "context canceled")

	f.access = failingEdit{Access: f.access}
	f.rebind(f.blob, 5<<20)
	rr := f.platform("PATCH", "lunch", "/_dropshelf/db/votes/x", "BOB", `{"a":1}`, nil)
	require.GreaterOrEqual(t, rr.Code, 500)
	require.Contains(t, buf.String(), "level=ERROR", "a failure for a request still waiting is an error")
}

// failingEdit cannot decide who may edit, as when the grants table does not answer. It says true
// beside the error, which is what a caller that reads the boolean first would act on.
type failingEdit struct{ Access }

func (failingEdit) CanEdit(context.Context, string, *store.Drop) (bool, error) {
	return true, errors.New("grants are unreachable")
}

// TestMeStillAnswersWhenEditAccessCannotBeDecided: who the visitor is does not depend on the
// grants table, so me answers through its outage, with canEdit false.
func TestMeStillAnswersWhenEditAccessCannotBeDecided(t *testing.T) {
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "lunch", map[string]string{"index.html": ""})
	f.access = failingEdit{Access: f.access}
	f.rebind(f.blob, 5<<20)
	require.False(t, canEditOf(t, f, f.drop.OwnerID))
	rr := f.platform("PATCH", "lunch", "/_dropshelf/db/votes/x", "BOB", `{"a":1}`, nil)
	require.GreaterOrEqual(t, rr.Code, 500, "a change still fails closed")
}
