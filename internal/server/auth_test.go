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
	"github.com/dropshelf/dropshelf/internal/serve"
)

const (
	controlHost   = "drop.localhost:8080"
	controlOrigin = "http://drop.localhost:8080"
)

type oidcApp struct {
	app *App
	h   http.Handler
	iss *authtest.Issuer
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
	rr := do(a.h, "GET", controlHost, target, nil, nil)
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	state := rr.Result().Cookies()
	require.Len(t, state, 1)
	require.Equal(t, "dropshelf_auth", state[0].Name, "no __Host- prefix over http")

	client := *a.iss.Client() // a copy: the driver shares the original through oidc.ClientContext
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(rr.Header().Get("Location"))
	require.NoError(t, err)
	resp.Body.Close()
	cb := httptest.NewRequest("GET", resp.Header.Get("Location"), nil)
	cb.Host = controlHost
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
// the logger this process configured, and on the bearer path there is nowhere else the failure shows
// up at all: auth.Require and serve.Handler both drop the authenticator's error and answer 401.
func TestBuildAuthPopulatesTheLoggers(t *testing.T) {
	newWiring := func(t *testing.T, ctx context.Context, c *config.Config) *authWiring {
		t.Helper()
		st, err := OpenStore(c)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, st.Close()) })
		require.NoError(t, st.Migrate(context.Background()))
		w, err := buildAuth(ctx, c, st, publicBaseURL(c), time.Now, quietLogger())
		require.NoError(t, err)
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
		require.NotNil(t, w.visitor.(*serve.CookieVisitor).Log)
		require.NotNil(t, w.login.Log)
		require.NotNil(t, w.onUserChange)
	})
}

func TestOIDCLoginSessionAndSites(t *testing.T) {
	a := buildOIDCApp(t, nil)

	// Before login: the API is 401 problem+json, a site navigation is a 302 to login, an XHR is 401.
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
	// mux's own fallback, which answers problem+json.
	rr = do(a.h, "GET", controlHost, "/docs/nope", nil, nil)
	require.Equal(t, 404, rr.Code)
	require.Equal(t, "application/problem+json", rr.Header().Get("Content-Type"))

	rr, cookies := a.login(t, "http://demo.drop.localhost:8080/menu")
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	require.Equal(t, "http://demo.drop.localhost:8080/menu", rr.Header().Get("Location"))
	session, visitor := cookies["dropshelf_session"], cookies["dropshelf_visitor"]
	require.NotNil(t, session)
	require.NotNil(t, visitor)
	require.True(t, session.HttpOnly)
	require.False(t, session.Secure, "plain http in dev")
	require.Equal(t, "", session.Domain, "host-only")
	require.Equal(t, "drop.localhost", visitor.Domain, "shared with the site hosts")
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

	// Renewal wraps the control tree in this mode and must hand the request on unchanged: a copy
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
	rr = do(a.h, "POST", controlHost, "/api/v1/sites?slug=demo", bytes.NewReader(body), sessionHeaders(session, "application/zip"))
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

	// Logout clears both and sends the browser to the issuer.
	rr = do(a.h, "POST", controlHost, "/auth/logout", nil, sessionHeaders(session, ""))
	require.Equal(t, http.StatusSeeOther, rr.Code)
	require.True(t, strings.HasPrefix(rr.Header().Get("Location"), a.iss.URL()+"/logout?"))
	cleared := 0
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge == -1 {
			cleared++
		}
	}
	require.Equal(t, 2, cleared)
	rr = do(a.h, "POST", controlHost, "/auth/logout", nil, map[string]string{"Origin": "http://evil.drop.localhost:8080"})
	require.Equal(t, 403, rr.Code, "a site host cannot log the user out")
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
	rr = do(a.h, "POST", controlHost, "/api/v1/sites?slug=agent", bytes.NewReader(body), map[string]string{
		"Content-Type": "application/zip", "Authorization": "Bearer " + tok.Token})
	require.Equal(t, 202, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"source":"api"`)
	a.app.deploys.Wait()
	require.Equal(t, 200, do(a.h, "GET", "agent.drop.localhost:8080", "/", nil, bearer).Code, "a token opens a site too")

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
	require.Contains(t, rr.Body.String(), "disabled")
}

// TestSessionRenewalWrapsTheControlTree pins that renewal is mounted over the whole control tree and
// not only the API subtree: any control-plane request past half the session TTL replaces both
// cookies. The stale cookie is minted here rather than waited for, because a TTL short enough for a
// login's own cookie to age past its half-way point would expire before the next request ran.
func TestSessionRenewalWrapsTheControlTree(t *testing.T) {
	a := buildOIDCApp(t, nil)
	_, cookies := a.login(t, "")
	rr := do(a.h, "GET", controlHost, "/api/v1/me", nil, withCookie(cookies["dropshelf_session"]))
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var me struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &me))

	codec, err := auth.NewCodec([]string{"0123456789abcdef0123456789abcdef"}, false, "drop.localhost")
	require.NoError(t, err)
	// Issued forty minutes ago against the one hour TTL buildOIDCApp configures: still valid, and
	// past the half-way point at which spec 9.3 says a fresh pair is issued.
	now := time.Now()
	stale, err := codec.Seal(auth.CookieSession, auth.SessionClaims{UserID: me.ID,
		IssuedAt: now.Add(-40 * time.Minute).Unix(), ExpiresAt: now.Add(20 * time.Minute).Unix()})
	require.NoError(t, err)

	// The dashboard page rather than the API, which is what makes this about the whole tree.
	rr = do(a.h, "GET", controlHost, "/", nil, map[string]string{"Cookie": "dropshelf_session=" + stale})
	require.Equal(t, 200, rr.Code)
	fresh := map[string]*http.Cookie{}
	for _, c := range rr.Result().Cookies() {
		fresh[c.Name] = c
	}
	require.Contains(t, fresh, "dropshelf_session")
	require.Contains(t, fresh, "dropshelf_visitor")
	require.NotEqual(t, stale, fresh["dropshelf_session"].Value)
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
