package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/auth/authtest"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/serve"
	"github.com/dropshelf/dropshelf/internal/store"
)

const (
	controlHost   = "drop.localhost:8080"
	controlOrigin = "http://drop.localhost:8080"
)

type oidcApp struct {
	app *App
	h   http.Handler
	iss *authtest.Issuer
	// host is the control host requests are addressed to; empty is controlHost, the http instance
	// every test but the https one below uses.
	host string
}

func (a *oidcApp) controlHost() string {
	if a.host != "" {
		return a.host
	}
	return controlHost
}

func buildOIDCApp(t *testing.T, mutate func(*config.Config)) *oidcApp {
	t.Helper()
	iss := authtest.New(t)
	iss.Sub = "auth0|arman"
	iss.Claims = map[string]any{"email": "arman@example.com", "email_verified": true, "name": "Arman"}
	c := devConfig(t)
	c.Auth.Provider = "oidc"
	c.Auth.OIDC = iss.Config()
	c.Auth.Admins.Emails = []string{"arman@example.com"}
	c.Auth.Session.Secrets = []string{"0123456789abcdef0123456789abcdef"}
	c.Auth.Session.TTL = config.Duration(time.Hour)
	if mutate != nil {
		mutate(c)
	}
	require.NoError(t, config.Validate(c))
	// Build discovers the issuer through the context's HTTP client, the way oidc.ClientContext works.
	app, err := Build(oidc.ClientContext(context.Background(), iss.Client()), c, quietLogger())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, app.Close()) })
	return &oidcApp{app: app, h: app.Handler(), iss: iss}
}

// login drives the browser's redirect chain and returns the cookies the callback set, by name.
func (a *oidcApp) login(t *testing.T, returnTo string) (*httptest.ResponseRecorder, map[string]*http.Cookie) {
	t.Helper()
	target := "/auth/login"
	if returnTo != "" {
		target += "?return_to=" + url.QueryEscape(returnTo)
	}
	rr := do(a.h, "GET", a.controlHost(), target, nil, nil)
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	state := rr.Result().Cookies()
	require.Len(t, state, 1)
	if a.host == "" {
		require.Equal(t, "dropshelf_auth", state[0].Name, "no __Host- prefix over http")
	}

	client := *a.iss.Client() // a copy: the driver shares the original through oidc.ClientContext
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(rr.Header().Get("Location"))
	require.NoError(t, err)
	resp.Body.Close()
	cb := httptest.NewRequest("GET", resp.Header.Get("Location"), nil)
	cb.Host = a.controlHost()
	cb.AddCookie(state[0])
	rr = httptest.NewRecorder()
	a.h.ServeHTTP(rr, cb)
	cookies := map[string]*http.Cookie{}
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge >= 0 && c.Value != "" {
			cookies[c.Name] = c
		}
	}
	return rr, cookies
}

func withCookie(c *http.Cookie) map[string]string {
	return map[string]string{"Cookie": c.Name + "=" + c.Value}
}

// sessionHeaders are what the dashboard sends for a state-changing call: the session cookie and the
// Origin the CSRF check compares against.
func sessionHeaders(c *http.Cookie, contentType string) map[string]string {
	h := map[string]string{"Origin": controlOrigin, "Cookie": c.Name + "=" + c.Value}
	if contentType != "" {
		h["Content-Type"] = contentType
	}
	return h
}

// TestBuildAuthPopulatesTheLoggers pins that every authenticator the wiring builds carries a logger
// of its own. Each of them distinguishes an operational failure, a store that did not answer, from a
// rejected credential, and reports the first one. A nil field falls back to slog.Default rather than
// the logger this process configured. The two boundaries above them log the same failure and answer
// 503 for it, but only the authenticator's own line names the user or the token row it was reading.
func TestBuildAuthPopulatesTheLoggers(t *testing.T) {
	newWiring := func(t *testing.T, ctx context.Context, c *config.Config) *authWiring {
		t.Helper()
		w, _ := wiringWithStore(t, ctx, c)
		return w
	}

	t.Run("none", func(t *testing.T) {
		w := newWiring(t, context.Background(), devConfig(t))
		require.NotNil(t, w.control.(auth.BearerFirst).Bearer.(*auth.TokenAuth).Log)
		require.NotNil(t, w.login.Log)
		require.Nil(t, w.sessions, "no session cookies and no session cache in none mode")
		require.Nil(t, w.onUserChange, "and so nothing for an admin change to invalidate")
	})

	t.Run("oidc", func(t *testing.T) {
		iss := authtest.New(t)
		c := devConfig(t)
		c.Auth.Provider = "oidc"
		c.Auth.OIDC = iss.Config()
		c.Auth.Session.Secrets = []string{"0123456789abcdef0123456789abcdef"}
		require.NoError(t, config.Validate(c))
		w := newWiring(t, oidc.ClientContext(context.Background(), iss.Client()), c)
		require.NotNil(t, w.control.(auth.BearerFirst).Bearer.(*auth.TokenAuth).Log)
		require.NotNil(t, w.sessions.Log)
		// The drop-host visitor is the one authenticator with no logger, on purpose: it reports a
		// failure by returning it and serve.Handler logs it once at the boundary, at the level
		// auth.LogLevelFor picks. A logger here would make an outage two entries per request.
		require.IsType(t, &serve.CookieVisitor{}, w.visitor)
		require.NotNil(t, w.login.Log)
		require.NotNil(t, w.onUserChange)
	})
}

// TestBuildAuthGivesTheLoginTheSessionInvalidation pins the wiring the login path depends on: the
// hook it is handed is this replica's session cache invalidation, the same one PATCH /admin/users
// gets. A login is the only path that rewrites is_admin, so a hook left nil, or pointing at something
// that is not this cache, would leave a demoted admin holding the privilege for the rest of the 30
// second window on the replica that wrote the demotion. internal/auth covers the login calling it;
// this covers buildAuth handing over the right one.
func TestBuildAuthGivesTheLoginTheSessionInvalidation(t *testing.T) {
	t.Run("none", func(t *testing.T) {
		c := devConfig(t)
		w, _ := wiringWithStore(t, context.Background(), c)
		require.Nil(t, w.login.OnUserChange, "no session cache in none mode, so a login has nothing to invalidate")
	})

	t.Run("oidc", func(t *testing.T) {
		iss := authtest.New(t)
		c := devConfig(t)
		c.Auth.Provider = "oidc"
		c.Auth.OIDC = iss.Config()
		c.Auth.Session.Secrets = []string{"0123456789abcdef0123456789abcdef"}
		require.NoError(t, config.Validate(c))
		w, st := wiringWithStore(t, oidc.ClientContext(context.Background(), iss.Client()), c)
		require.NotNil(t, w.login.OnUserChange)

		ctx := context.Background()
		now := time.Now()
		u := &store.User{ID: "U", Email: "u@example.com", Name: "U", IsAdmin: true, CreatedAt: now, LastLoginAt: now}
		require.NoError(t, st.Users().Create(ctx, u))
		claims := auth.SessionClaims{UserID: u.ID, IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
		sealed, err := w.sessions.Codec.Seal(auth.CookieSession, claims)
		require.NoError(t, err)
		request := func() *http.Request {
			r := httptest.NewRequest("GET", "http://"+controlHost+"/api/v1/me", nil)
			r.AddCookie(&http.Cookie{Name: w.sessions.Codec.Name(auth.CookieSession), Value: sealed})
			return r
		}
		p, err := w.sessions.Authenticate(request())
		require.NoError(t, err)
		require.True(t, p.Admin, "the row says admin, and this read caches it")

		u.IsAdmin = false
		require.NoError(t, st.Users().UpdateProfile(ctx, u))
		p, err = w.sessions.Authenticate(request())
		require.NoError(t, err)
		require.True(t, p.Admin, "the cache still holds the old row, so the call below is what matters")

		w.login.OnUserChange(u.ID)
		p, err = w.sessions.Authenticate(request())
		require.NoError(t, err)
		require.False(t, p.Admin, "the login's hook is this session cache's own Invalidate")
	})
}

// A logout or an admin change drops this replica's drop-host copy of the row too, not only the
// session cache's, so a single-replica instance refuses a signed-out visitor cookie at once rather
// than at the end of the drop host's cache window.
func TestUserChangeInvalidatesTheDropHostCache(t *testing.T) {
	iss := authtest.New(t)
	c := devConfig(t)
	c.Auth.Provider = "oidc"
	c.Auth.OIDC = iss.Config()
	c.Auth.Session.Secrets = []string{"0123456789abcdef0123456789abcdef"}
	require.NoError(t, config.Validate(c))
	st, err := OpenStore(c)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	require.NoError(t, st.Migrate(context.Background()))
	access := serve.NewStoreAccess(st, time.Now)
	w, err := buildAuth(oidc.ClientContext(context.Background(), iss.Client()), c, st, access, publicBaseURL(c), time.Now, quietLogger(), obs.NewMetrics(nil))
	require.NoError(t, err)

	ctx := context.Background()
	now := time.Now()
	require.NoError(t, st.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: now, LastLoginAt: now}))
	state, err := access.UserState(ctx, "U")
	require.NoError(t, err)
	require.Nil(t, state.SessionsValidAfter, "this read caches the row")

	require.NoError(t, st.Users().SetSessionsValidAfter(ctx, "U", now))
	w.onUserChange("U")
	state, err = access.UserState(ctx, "U")
	require.NoError(t, err)
	require.NotNil(t, state.SessionsValidAfter, "the hook dropped the drop host's cached row")
	require.Same(t, access.Cache(), w.sessions.Users, "the session check and the drop host read through one cache")
}

// wiringWithStore builds the auth wiring over a store the caller can write to, which is what a test
// about cache invalidation needs: the same rows the authenticators read.
func wiringWithStore(t *testing.T, ctx context.Context, c *config.Config) (*authWiring, store.Store) {
	t.Helper()
	st, err := OpenStore(c)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	require.NoError(t, st.Migrate(context.Background()))
	w, err := buildAuth(ctx, c, st, serve.NewStoreAccess(st, time.Now), publicBaseURL(c), time.Now, quietLogger(), obs.NewMetrics(nil))
	require.NoError(t, err)
	return w, st
}

func TestOIDCLoginSessionAndDrops(t *testing.T) {
	a := buildOIDCApp(t, nil)

	// Before login: the API is 401 problem+json, a drop navigation is a 302 to login, an XHR is 401.
	rr := do(a.h, "GET", controlHost, "/api/v1/me", nil, nil)
	require.Equal(t, 401, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	rr = do(a.h, "GET", "demo.drop.localhost:8080", "/", nil, map[string]string{"Sec-Fetch-Mode": "navigate"})
	require.Equal(t, 302, rr.Code)
	require.Equal(t, controlOrigin+"/auth/login?return_to="+url.QueryEscape("http://demo.drop.localhost:8080/"), rr.Header().Get("Location"))
	rr = do(a.h, "GET", "demo.drop.localhost:8080", "/app.js", nil, map[string]string{"Sec-Fetch-Mode": "cors"})
	require.Equal(t, 401, rr.Code)

	// Public routes need nothing.
	for _, p := range []string{"/docs", "/docs/agents.md", "/openapi.json", "/llms.txt", "/"} {
		require.Equal(t, 200, do(a.h, "GET", controlHost, p, nil, nil).Code, p)
	}
	// Only the four exact discovery paths are public; anything else under /docs/ is the control
	// mux's own fallback, which the dashboard owns: a file name it does not have answers problem+json,
	// and an extensionless path is a client route it answers with its own shell.
	rr = do(a.h, "GET", controlHost, "/docs/nope.md", nil, nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))
	rr = do(a.h, "GET", controlHost, "/docs/nope", nil, nil)
	require.Equal(t, 200, rr.Code)
	require.True(t, strings.HasPrefix(rr.Header().Get("Content-Type"), "text/html"))

	rr, cookies := a.login(t, "http://demo.drop.localhost:8080/menu")
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	require.Equal(t, "http://demo.drop.localhost:8080/menu", rr.Header().Get("Location"))
	session, visitor := cookies["dropshelf_session"], cookies["dropshelf_visitor"]
	require.NotNil(t, session)
	require.NotNil(t, visitor)
	require.True(t, session.HttpOnly)
	require.False(t, session.Secure, "plain http in dev")
	require.Equal(t, "", session.Domain, "host-only")
	require.Equal(t, "drop.localhost", visitor.Domain, "shared with the drop hosts")
	require.Equal(t, http.SameSiteLaxMode, session.SameSite)

	// The codec's cookie names and the published document's session scheme come from the same rule
	// applied to the same base URL, so a generated client is never told to send a name this server
	// does not set. Over plain http that means no __Host- prefix on either side.
	spec := do(a.h, "GET", controlHost, "/openapi.json", nil, nil).Body.String()
	require.Contains(t, spec, `"name": "`+session.Name+`"`)

	// The session cookie works on the control plane and says who we are.
	rr = do(a.h, "GET", controlHost, "/api/v1/me", nil, withCookie(session))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var me struct {
		Email string `json:"email"`
		Admin bool   `json:"admin"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &me))
	require.Equal(t, "arman@example.com", me.Email)
	require.True(t, me.Admin, "listed in auth.admins.emails")

	// Renewal wraps the API subtree in this mode and must hand the request on unchanged: a copy
	// would leave the mux writing its pattern somewhere the metrics middleware above cannot read.
	mrr := httptest.NewRecorder()
	a.app.MetricsHandler().ServeHTTP(mrr, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, mrr.Body.String(), `dropshelf_http_request_duration_seconds_count{host_class="control",route="GET /api/v1/me"}`)

	// Each cookie is useless on the other host class.
	require.Equal(t, 401, do(a.h, "GET", controlHost, "/api/v1/me", nil, withCookie(visitor)).Code, "control plane ignores the visitor cookie")
	planted := &http.Cookie{Name: "dropshelf_visitor", Value: session.Value}
	require.Equal(t, 401, do(a.h, "GET", "demo.drop.localhost:8080", "/", nil, withCookie(planted)).Code, "a session cookie planted under the visitor name does not verify")

	// Deploy with the session, then visit with the visitor cookie.
	body := zipOf(t, map[string]string{"index.html": "<h1>private</h1>"})
	rr = do(a.h, "POST", controlHost, "/api/v1/drops?type=site&slug=demo", bytes.NewReader(body), sessionHeaders(session, "application/zip"))
	require.Equal(t, 202, rr.Code, rr.Body.String())
	var created struct {
		Deploy struct {
			Source string `json:"source"`
		} `json:"deploy"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &created))
	require.Equal(t, "web", created.Deploy.Source)
	a.app.deploys.Wait()
	rr = do(a.h, "GET", "demo.drop.localhost:8080", "/", nil, withCookie(visitor))
	require.Equal(t, 200, rr.Code)
	require.Contains(t, rr.Body.String(), "private")

	// Logout clears the session, visitor and link cookies and sends the browser to the issuer.
	rr = do(a.h, "POST", controlHost, "/auth/logout", nil, sessionHeaders(session, ""))
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.True(t, strings.HasPrefix(rr.Header().Get("Location"), a.iss.URL()+"/logout?"))
	cleared := 0
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge == -1 {
			cleared++
		}
	}
	require.Equal(t, 3, cleared)
	rr = do(a.h, "POST", controlHost, "/auth/logout", nil, map[string]string{"Origin": "http://evil.drop.localhost:8080"})
	require.Equal(t, 403, rr.Code, "a drop host cannot log the user out")
}

func TestTokensBearerAndDisable(t *testing.T) {
	a := buildOIDCApp(t, nil)
	_, cookies := a.login(t, "")
	session := cookies["dropshelf_session"]

	rr := do(a.h, "POST", controlHost, "/api/v1/tokens", strings.NewReader(`{"name":"ci"}`), sessionHeaders(session, "application/json"))
	require.Equal(t, 201, rr.Code, rr.Body.String())
	var tok struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &tok))
	bearer := map[string]string{"Authorization": "Bearer " + tok.Token}

	rr = do(a.h, "GET", controlHost, "/api/v1/me", nil, bearer)
	require.Equal(t, 200, rr.Code, "a token works without Origin or cookies")
	rr = do(a.h, "POST", controlHost, "/api/v1/tokens", strings.NewReader(`{"name":"x"}`), map[string]string{
		"Content-Type": "application/json", "Authorization": "Bearer " + tok.Token})
	require.Equal(t, 403, rr.Code, "a token cannot mint tokens")

	// The slug is deliberately not "api": that name is on the reserved list of spec section 7, so a
	// deploy to it would be refused before any of the token behaviour below could be observed.
	body := zipOf(t, map[string]string{"index.html": "<h1>agent</h1>"})
	rr = do(a.h, "POST", controlHost, "/api/v1/drops?type=site&slug=agent", bytes.NewReader(body), map[string]string{
		"Content-Type": "application/zip", "Authorization": "Bearer " + tok.Token})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"source":"api"`)
	a.app.deploys.Wait()
	require.Equal(t, 200, do(a.h, "GET", "agent.drop.localhost:8080", "/", nil, bearer).Code, "a token opens a drop too")

	// Revoke: the token stops at once.
	rr = do(a.h, "DELETE", controlHost, "/api/v1/tokens/"+tok.ID, nil, sessionHeaders(session, ""))
	require.Equal(t, 204, rr.Code)
	require.Equal(t, 401, do(a.h, "GET", controlHost, "/api/v1/me", nil, bearer).Code)

	// A second user logs in, is disabled by the admin, and is cut off at once on the control plane.
	a.iss.Sub, a.iss.Claims["email"], a.iss.Claims["name"] = "auth0|bob", "bob@example.com", "Bob"
	_, bobCookies := a.login(t, "")
	bob := bobCookies["dropshelf_session"]
	rr = do(a.h, "GET", controlHost, "/api/v1/me", nil, withCookie(bob))
	require.Equal(t, 200, rr.Code)
	var bobMe struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &bobMe))
	rr = do(a.h, "PATCH", controlHost, "/api/v1/admin/users/"+bobMe.ID, strings.NewReader(`{"disabled":true}`),
		sessionHeaders(session, "application/json"))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, 401, do(a.h, "GET", controlHost, "/api/v1/me", nil, withCookie(bob)).Code, "OnUserChange invalidated the cache")
	rr, _ = a.login(t, "")
	require.Equal(t, 403, rr.Code, "and the disabled user cannot log in again")
	require.Contains(t, rr.Body.String(), "Your account has been turned off.", "the refusal says why")
}

// staleSession mints a session cookie value past half the one hour TTL buildOIDCApp configures, for
// the user the session cookie in hand names. It is minted rather than waited for, because a TTL short
// enough for a login's own cookie to age past its half-way point would expire before the next request
// ran. Forty minutes old against a one hour TTL is still valid and past the half-way point at which
// spec 9.3 says a fresh pair is issued.
func (a *oidcApp) staleSession(t *testing.T, session *http.Cookie) string {
	t.Helper()
	rr := do(a.h, "GET", controlHost, "/api/v1/me", nil, withCookie(session))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var me struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &me))

	codec, err := auth.NewCodec([]string{"0123456789abcdef0123456789abcdef"}, false, "drop.localhost")
	require.NoError(t, err)
	now := time.Now()
	stale, err := codec.Seal(auth.CookieSession, auth.SessionClaims{UserID: me.ID,
		IssuedAt: now.Add(-40 * time.Minute).Unix(), ExpiresAt: now.Add(20 * time.Minute).Unix()})
	require.NoError(t, err)
	return stale
}

// setCookies returns the cookies a response issued, by name, counting a clearing header too.
func setCookies(rr *httptest.ResponseRecorder) map[string]*http.Cookie {
	out := map[string]*http.Cookie{}
	for _, c := range rr.Result().Cookies() {
		out[c.Name] = c
	}
	return out
}

// TestSessionRenewalIsScopedToTheSessionRoutes pins the boundary renewal is mounted on. The API
// subtree and the dashboard use the session, so a request past half the TTL there replaces both
// cookies. The four discovery routes answer Cache-Control: public, and RFC 9111 section 7.3 is
// explicit that Set-Cookie does not stop a shared cache storing a response, so a renewal there would
// let a cache hand one user's session and visitor cookies to the next caller. Renewal must not be
// mounted over them, and the bodies must stay publicly cacheable, which is why they are public at all.
func TestSessionRenewalIsScopedToTheSessionRoutes(t *testing.T) {
	a := buildOIDCApp(t, nil)
	_, cookies := a.login(t, "")
	stale := a.staleSession(t, cookies["dropshelf_session"])
	withStale := map[string]string{"Cookie": "dropshelf_session=" + stale}

	// The dashboard page and the API both renew: the dashboard is a session-bearing page load and the
	// API is what a signed-in dashboard calls, so a live tab keeps its session alive.
	for _, path := range []string{"/", "/api/v1/me"} {
		rr := do(a.h, "GET", controlHost, path, nil, withStale)
		require.Equal(t, 200, rr.Code, "%s: %s", path, rr.Body.String())
		fresh := setCookies(rr)
		require.Contains(t, fresh, "dropshelf_session", path)
		require.Contains(t, fresh, "dropshelf_visitor", path)
		require.NotEqual(t, stale, fresh["dropshelf_session"].Value, path)
		// A response that can carry a credential must not be storable by a shared cache, whether or
		// not it says anything about freshness of its own.
		require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"), path)
	}

	// The discovery routes renew nothing, and stay publicly cacheable.
	for _, path := range []string{"/docs", "/docs/agents.md", "/openapi.json", "/llms.txt"} {
		rr := do(a.h, "GET", controlHost, path, nil, withStale)
		require.Equal(t, 200, rr.Code, path)
		require.Equal(t, "public, max-age=300", rr.Header().Get("Cache-Control"), path)
		require.Empty(t, rr.Header().Values("Set-Cookie"), "%s must not put a credential in a publicly cacheable response", path)
	}
}

// TestLogoutWithAStaleCookieOnlyClears drives the case renewal over the whole control tree made
// fragile: a logout past half the TTL used to re-issue both cookies on the way in and then clear
// them, leaving the outcome to the order a browser applies Set-Cookie headers in. The auth routes are
// outside the renewal wrapper now, so the response carries the two clearing headers and nothing else.
func TestLogoutWithAStaleCookieOnlyClears(t *testing.T) {
	a := buildOIDCApp(t, nil)
	_, cookies := a.login(t, "")
	stale := a.staleSession(t, cookies["dropshelf_session"])

	rr := do(a.h, "POST", controlHost, "/auth/logout", nil, map[string]string{
		"Origin": controlOrigin, "Cookie": "dropshelf_session=" + stale})
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Len(t, rr.Header().Values("Set-Cookie"), 3, "one clearing header per cookie and no renewal")
	for name, c := range setCookies(rr) {
		require.Equal(t, -1, c.MaxAge, name)
		require.Empty(t, c.Value, name)
	}
}

func TestLoginRefusesForeignReturnAndDomains(t *testing.T) {
	a := buildOIDCApp(t, func(c *config.Config) { c.Auth.OIDC.AllowedEmailDomains = []string{"example.com"} })
	rr, _ := a.login(t, "http://evil.example.com/")
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.Equal(t, controlOrigin+"/", rr.Header().Get("Location"), "foreign return URL dropped")

	a.iss.Claims["email"] = "arman@other.example"
	rr, cookies := a.login(t, "")
	require.Equal(t, 403, rr.Code)
	require.Contains(t, rr.Body.String(), "example.com")
	require.Empty(t, cookies, "no session for a refused login")
}

// TestDashboardKeepsTheCacheAndCookieBoundary pins where session renewal sits on the dashboard mount,
// which is the one mistake it can make. Only the exact root renews, and that response is
// private, no-store, so no shared cache may store the credential it carries. Every other dashboard
// path goes through the fallback, which is outside renewal, because the hashed assets it serves are
// publicly cacheable forever and RFC 9111 section 7.3 is explicit that a Set-Cookie does not stop a
// shared cache storing a response. This holds with or without a web build: it is the mount, not the
// build, that is being asserted.
func TestDashboardKeepsTheCacheAndCookieBoundary(t *testing.T) {
	a := buildOIDCApp(t, nil)
	_, cookies := a.login(t, "")
	stale := a.staleSession(t, cookies["dropshelf_session"])
	withStale := map[string]string{"Cookie": "dropshelf_session=" + stale}

	rr := do(a.h, "GET", controlHost, "/", nil, withStale)
	require.Equal(t, 200, rr.Code)
	require.NotEmpty(t, rr.Header().Values("Set-Cookie"), "a page load past half the TTL renews")
	require.Equal(t, "private, no-store", rr.Header().Get("Cache-Control"),
		"the index may carry a credential, so it must never be public")

	// Whatever the fallback answers, and whatever the handler set Cache-Control to, it carries no
	// credential: a client route, a file name that is not in the build, and a real file alike.
	for _, p := range []string{"/tokens", "/assets/gone-abc123.js", "/favicon.ico"} {
		rr = do(a.h, "GET", controlHost, p, nil, withStale)
		require.Empty(t, rr.Header().Values("Set-Cookie"), p)
	}
}

// TestDashboardHashedAssetIsImmutableAndCarriesNoCredential is the other half of that boundary: the
// asset response has to override api.SecurityHeaders' private, no-store deliberately, and whichever
// handler sets the header last wins, which is not obvious from the mount. Only a real build has a
// hashed asset to ask for, so this skips in a checkout where nobody has run make web; the boundary
// above does not.
func TestDashboardHashedAssetIsImmutableAndCarriesNoCredential(t *testing.T) {
	a := buildOIDCApp(t, nil)
	_, cookies := a.login(t, "")
	asset := hashedAsset(do(a.h, "GET", controlHost, "/", nil, nil).Body.String())
	if asset == "" {
		t.Skip("no web build in internal/web/dist; run make web")
	}
	stale := a.staleSession(t, cookies["dropshelf_session"])
	rr := do(a.h, "GET", controlHost, asset, nil, map[string]string{"Cookie": "dropshelf_session=" + stale})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "public, max-age=31536000, immutable", rr.Header().Get("Cache-Control"),
		"the hashed asset overrides the control plane's private, no-store")
	require.Empty(t, rr.Header().Values("Set-Cookie"),
		"an immutable, publicly cacheable response must never carry a credential")
}

// hashedAsset returns the first /assets/ URL an index document references, or "" when the document is
// the placeholder page a binary built without the dashboard serves.
func hashedAsset(index string) string {
	i := strings.Index(index, "/assets/")
	if i < 0 {
		return ""
	}
	end := strings.IndexAny(index[i:], `"'`)
	if end < 0 {
		return ""
	}
	return index[i : i+end]
}
