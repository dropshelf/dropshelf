package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

const (
	base       = "https://drop.example.com"
	testClient = "https://claude.ai/oauth/claude-code-client-metadata"
	callback   = "http://localhost:54311/callback"
	// The verifier and challenge pair from RFC 7636 appendix B.
	verifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
)

// sessions stands in for the dashboard's session cookie: whoever is set is signed in.
type sessions struct {
	mu sync.Mutex
	p  *auth.Principal
}

func (s *sessions) Authenticate(*http.Request) (*auth.Principal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.p == nil {
		return nil, auth.ErrUnauthenticated
	}
	return s.p, nil
}

func (s *sessions) signIn(u *store.User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u == nil {
		s.p = nil
		return
	}
	s.p = &auth.Principal{UserID: u.ID, Email: u.Email, Kind: auth.KindSession}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type harness struct {
	t        *testing.T
	srv      *Server
	mux      *http.ServeMux
	st       store.Store
	codec    *auth.Codec
	sessions *sessions
	clock    *clock
	user     *store.User
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st := lifecycletest.Postgres(t)
	codec, err := auth.NewCodec([]string{strings.Repeat("k", 32)}, true, "drop.example.com")
	require.NoError(t, err)
	c := &clock{t: time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)}
	u := &store.User{ID: "u1", Email: "ada@example.com", Name: "Ada", CreatedAt: c.now(), LastLoginAt: c.now()}
	require.NoError(t, st.Users().Create(context.Background(), u))
	clients := NewClients([]config.OAuthClient{{ID: testClient, Name: "Claude Code", RedirectURIs: []string{"http://localhost/callback", "http://127.0.0.1/callback"}}},
		nil, c.now, nil, nil)
	sess := &sessions{}
	srv, err := New(Config{PublicBaseURL: base, Store: st, Codec: codec, Sessions: sess, Clients: clients,
		AccessTokenTTL: time.Hour, IdleTTL: 30 * 24 * time.Hour, MaxTTL: 365 * 24 * time.Hour, Now: c.now})
	require.NoError(t, err)
	mux := http.NewServeMux()
	srv.Routes(mux)
	return &harness{t: t, srv: srv, mux: mux, st: st, codec: codec, sessions: sess, clock: c, user: u}
}

func (h *harness) do(req *http.Request) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, req)
	return rr
}

func authorizeURL(edit func(url.Values)) string {
	v := url.Values{"response_type": {"code"}, "client_id": {testClient}, "redirect_uri": {callback}, "state": {"st8"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "resource": {base + "/mcp"}}
	if edit != nil {
		edit(v)
	}
	return base + "/oauth/authorize?" + v.Encode()
}

// sealedRequest renders the consent page and pulls the sealed request out of its form.
func (h *harness) sealedRequest() string {
	h.t.Helper()
	rr := h.do(httptest.NewRequest(http.MethodGet, authorizeURL(nil), nil))
	require.Equal(h.t, http.StatusOK, rr.Code, rr.Body.String())
	body := rr.Body.String()
	i := strings.Index(body, `name="request" value="`)
	require.Positive(h.t, i)
	rest := body[i+len(`name="request" value="`):]
	return rest[:strings.Index(rest, `"`)]
}

func (h *harness) consent(request, decision, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, base+"/oauth/authorize", strings.NewReader(url.Values{"request": {request}, "decision": {decision}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return h.do(req)
}

// code runs the browser half for the signed-in member and returns the authorization code.
func (h *harness) code() string {
	h.t.Helper()
	h.sessions.signIn(h.user)
	rr := h.consent(h.sealedRequest(), "approve", base)
	require.Equal(h.t, http.StatusSeeOther, rr.Code, rr.Body.String())
	loc, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(h.t, err)
	require.Equal(h.t, "localhost:54311", loc.Host)
	require.Equal(h.t, "st8", loc.Query().Get("state"))
	require.Equal(h.t, base, loc.Query().Get("iss"), "RFC 9207: the issuer rides on every response")
	return loc.Query().Get("code")
}

func (h *harness) tokenRequest(form url.Values) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(http.MethodPost, base+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := h.do(req)
	var body map[string]any
	require.NoError(h.t, json.Unmarshal(rr.Body.Bytes(), &body), rr.Body.String())
	return rr, body
}

func (h *harness) exchange(code string) (*httptest.ResponseRecorder, map[string]any) {
	return h.tokenRequest(url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {testClient},
		"redirect_uri": {callback}, "code_verifier": {verifier}, "resource": {base + "/mcp"}})
}

func (h *harness) refresh(token string) (*httptest.ResponseRecorder, map[string]any) {
	return h.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {testClient}, "resource": {base + "/mcp"}})
}

// tokens signs in and returns the access and refresh tokens of a fresh grant.
func (h *harness) tokens() (access, refresh string) {
	h.t.Helper()
	rr, body := h.exchange(h.code())
	require.Equal(h.t, http.StatusOK, rr.Code, rr.Body.String())
	return body["access_token"].(string), body["refresh_token"].(string)
}

// accessWorks reports whether a token authenticates the way /mcp checks one.
func (h *harness) accessWorks(access string) bool {
	ta := &auth.TokenAuth{Store: h.st, Now: h.clock.now}
	req := httptest.NewRequest(http.MethodGet, base+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+access)
	p, err := ta.Authenticate(req)
	return err == nil && p.UserID == h.user.ID
}

func TestMetadataDocument(t *testing.T) {
	h := newHarness(t)
	rr := h.do(httptest.NewRequest(http.MethodGet, base+MetadataPath, nil))
	require.Equal(t, http.StatusOK, rr.Code)
	var m map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &m))
	require.Equal(t, base, m["issuer"])
	require.Equal(t, base+"/oauth/authorize", m["authorization_endpoint"])
	require.Equal(t, base+"/oauth/token", m["token_endpoint"])
	require.Equal(t, []any{"S256"}, m["code_challenge_methods_supported"])
	require.Equal(t, []any{"none"}, m["token_endpoint_auth_methods_supported"])
	require.Equal(t, true, m["client_id_metadata_document_supported"], "what makes Claude Code and Codex pick CIMD")
	require.Equal(t, true, m["authorization_response_iss_parameter_supported"], "what makes Codex pick its shared document")
	require.NotContains(t, m, "registration_endpoint")
	require.NotContains(t, m, "jwks_uri")
}

func TestAuthorizeRefusesBeforeTheRedirectIsTrustedWithAPage(t *testing.T) {
	h := newHarness(t)
	h.sessions.signIn(h.user)
	for name, u := range map[string]string{
		"no client":           authorizeURL(func(v url.Values) { v.Del("client_id") }),
		"unknown client":      authorizeURL(func(v url.Values) { v.Set("client_id", "https://evil.example/client.json") }),
		"unregistered target": authorizeURL(func(v url.Values) { v.Set("redirect_uri", "https://evil.example/callback") }),
		"other path":          authorizeURL(func(v url.Values) { v.Set("redirect_uri", "http://localhost:54311/other") }),
		"other loopback host": authorizeURL(func(v url.Values) { v.Set("redirect_uri", "http://[::1]:54311/callback") }),
		"query smuggled":      authorizeURL(func(v url.Values) { v.Set("redirect_uri", callback+"?next=https://evil.example") }),
	} {
		rr := h.do(httptest.NewRequest(http.MethodGet, u, nil))
		require.Equal(t, http.StatusBadRequest, rr.Code, name)
		require.Empty(t, rr.Header().Get("Location"), name+": nothing redirects before the redirect URI is matched")
		require.Contains(t, rr.Header().Get("Content-Type"), "text/html", name)
		require.Equal(t, "DENY", rr.Header().Get("X-Frame-Options"), name)
	}
}

func TestAuthorizeRedirectsErrorsOnceTheRedirectIsTrusted(t *testing.T) {
	h := newHarness(t)
	h.sessions.signIn(h.user)
	for want, u := range map[string]string{
		"unsupported_response_type": authorizeURL(func(v url.Values) { v.Set("response_type", "token") }),
		"invalid_request":           authorizeURL(func(v url.Values) { v.Set("code_challenge_method", "plain") }),
		"invalid_target":            authorizeURL(func(v url.Values) { v.Set("resource", "https://other.example.com/mcp") }),
	} {
		rr := h.do(httptest.NewRequest(http.MethodGet, u, nil))
		require.Equal(t, http.StatusSeeOther, rr.Code, want)
		loc, err := url.Parse(rr.Header().Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "localhost:54311", loc.Host, want)
		require.Equal(t, want, loc.Query().Get("error"))
		require.Equal(t, "st8", loc.Query().Get("state"))
		require.Equal(t, base, loc.Query().Get("iss"))
	}
	// 127.0.0.1 on any port is accepted for a client that registered it, and so is a resource with a
	// trailing slash and an upper-case host.
	rr := h.do(httptest.NewRequest(http.MethodGet, authorizeURL(func(v url.Values) {
		v.Set("redirect_uri", "http://127.0.0.1:61000/callback")
		v.Set("resource", "https://DROP.example.com/mcp/")
	}), nil))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
}

func TestAuthorizeSendsASignedOutMemberToSignInAndBack(t *testing.T) {
	h := newHarness(t)
	u := authorizeURL(nil)
	rr := h.do(httptest.NewRequest(http.MethodGet, u, nil))
	require.Equal(t, http.StatusSeeOther, rr.Code)
	loc, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "/auth/login", loc.Path)
	require.Equal(t, u, loc.Query().Get("return_to"), "the login comes back to this exact request")
	require.Equal(t, base+"/oauth/authorize?"+strings.SplitN(u, "?", 2)[1], auth.ValidReturnTo(loc.Query().Get("return_to"), base, "drop.example.com"),
		"and the login accepts it as a place to return to")
}

func TestConsentPage(t *testing.T) {
	h := newHarness(t)
	h.sessions.signIn(h.user)
	rr := h.do(httptest.NewRequest(http.MethodGet, authorizeURL(nil), nil))
	require.Equal(t, http.StatusOK, rr.Code)
	body := rr.Body.String()
	require.Contains(t, body, "Claude Code")
	require.Contains(t, body, "claude.ai")
	require.Contains(t, body, "ada@example.com")
	require.Contains(t, body, "an app on this computer")
	require.Contains(t, rr.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	// A browser computes the consent POST's Origin from this page's referrer policy, and under
	// no-referrer it sends Origin: null, which the Origin check refuses: the approval never lands.
	require.Equal(t, "same-origin", rr.Header().Get("Referrer-Policy"))
	// form-action also governs the redirect after the submission, which goes to the client's
	// loopback port; any form-action here blocks the approval's last hop.
	require.NotContains(t, rr.Header().Get("Content-Security-Policy"), "form-action")
}

func TestConsentAnswers(t *testing.T) {
	h := newHarness(t)
	h.sessions.signIn(h.user)
	req := h.sealedRequest()

	rr := h.consent(req, "approve", "https://evil.example")
	require.Equal(t, http.StatusForbidden, rr.Code, "a form from another origin approves nothing")
	require.Empty(t, rr.Header().Get("Location"))
	rr = h.consent(req, "approve", "")
	require.Equal(t, http.StatusForbidden, rr.Code, "nor does one with no Origin and no Sec-Fetch-Site")

	rr = h.consent(req, "deny", base)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	loc, _ := url.Parse(rr.Header().Get("Location"))
	require.Equal(t, "access_denied", loc.Query().Get("error"))
	require.Empty(t, loc.Query().Get("code"))

	other := &store.User{ID: "u2", Email: "bob@example.com", CreatedAt: h.clock.now(), LastLoginAt: h.clock.now()}
	require.NoError(t, h.st.Users().Create(context.Background(), other))
	h.sessions.signIn(other)
	rr = h.consent(req, "approve", base)
	require.Equal(t, http.StatusForbidden, rr.Code, "a page rendered for Ada does not approve for Bob")

	h.sessions.signIn(h.user)
	h.clock.add(requestTTL + time.Second)
	rr = h.consent(req, "approve", base)
	require.Equal(t, http.StatusBadRequest, rr.Code, "an approval page expires")

	rr = h.consent("garbage", "approve", base)
	require.Equal(t, http.StatusBadRequest, rr.Code)
}

func TestCodeExchange(t *testing.T) {
	h := newHarness(t)
	code := h.code()
	rr, body := h.exchange(code)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	access := body["access_token"].(string)
	require.True(t, strings.HasPrefix(access, auth.TokenPrefix))
	require.True(t, strings.HasPrefix(body["refresh_token"].(string), RefreshTokenPrefix))
	require.Equal(t, "Bearer", body["token_type"])
	require.EqualValues(t, 3600, body["expires_in"])
	require.NotContains(t, body, "scope")
	require.True(t, h.accessWorks(access), "the access token is a token like any other")

	list, err := h.st.Tokens().ListByUser(context.Background(), h.user.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "Claude Code", list[0].Name)
	require.NotNil(t, list[0].Grant)

	// The same code again is a replay: refused, and what the first exchange issued is revoked.
	rr, body = h.exchange(code)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Equal(t, "invalid_grant", body["error"])
	require.False(t, h.accessWorks(access), "a replayed code revokes the grant the first exchange made")

	// The revocation deleted the grant whose id the code carries. The code stays spent all the same:
	// a third exchange within its lifetime is refused rather than issuing a fresh grant.
	rr, body = h.exchange(code)
	require.Equal(t, http.StatusBadRequest, rr.Code, "a code stays spent after its grant is revoked")
	require.Equal(t, "invalid_grant", body["error"])
	list, err = h.st.Tokens().ListByUser(context.Background(), h.user.ID)
	require.NoError(t, err)
	require.Empty(t, list, "no exchange after the replay issued anything")
}

// A member revoking a sign-in in the dashboard deletes its grant. The code that made it must not
// make another one.
func TestCodeExchangeAfterRevocationIsRefused(t *testing.T) {
	h := newHarness(t)
	code := h.code()
	rr, _ := h.exchange(code)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	list, err := h.st.Tokens().ListByUser(context.Background(), h.user.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.NoError(t, h.st.OAuthGrants().Delete(context.Background(), *list[0].GrantID))

	rr, body := h.exchange(code)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Equal(t, "invalid_grant", body["error"])
}

func TestCodeExchangeRefusals(t *testing.T) {
	h := newHarness(t)
	ok := func() url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {h.code()}, "client_id": {testClient},
			"redirect_uri": {callback}, "code_verifier": {verifier}}
	}
	for name, tc := range map[string]struct {
		edit   func(url.Values)
		status int
		err    string
	}{
		"wrong verifier":     {func(v url.Values) { v.Set("code_verifier", strings.Repeat("a", 43)) }, 400, "invalid_grant"},
		"short verifier":     {func(v url.Values) { v.Set("code_verifier", "abc") }, 400, "invalid_grant"},
		"other port":         {func(v url.Values) { v.Set("redirect_uri", "http://localhost:1/callback") }, 400, "invalid_grant"},
		"unknown client":     {func(v url.Values) { v.Set("client_id", "https://evil.example/c.json") }, 401, "invalid_client"},
		"forged code":        {func(v url.Values) { v.Set("code", "forged") }, 400, "invalid_grant"},
		"other resource":     {func(v url.Values) { v.Set("resource", "https://other.example/mcp") }, 400, "invalid_target"},
		"unknown grant type": {func(v url.Values) { v.Set("grant_type", "client_credentials") }, 400, "unsupported_grant_type"},
	} {
		v := ok()
		tc.edit(v)
		rr, body := h.tokenRequest(v)
		require.Equal(t, tc.status, rr.Code, name)
		require.Equal(t, tc.err, body["error"], name)
	}

	v := ok()
	h.clock.add(codeTTL + time.Second)
	rr, body := h.tokenRequest(v)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Equal(t, "invalid_grant", body["error"], "a code lives a minute")

	v = ok()
	now := h.clock.now()
	require.NoError(t, h.st.Users().SetDisabled(context.Background(), h.user.ID, &now))
	_, body = h.tokenRequest(v)
	require.Equal(t, "invalid_grant", body["error"], "a member disabled between approval and exchange gets nothing")

	req := httptest.NewRequest(http.MethodPost, base+"/oauth/token", strings.NewReader(`{"grant_type":"authorization_code"}`))
	req.Header.Set("Content-Type", "application/json")
	rr = h.do(req)
	require.Equal(t, http.StatusBadRequest, rr.Code, "the body is a form")
}

func TestRefreshRotates(t *testing.T) {
	h := newHarness(t)
	access, refresh := h.tokens()
	h.clock.add(50 * time.Minute)
	rr, body := h.refresh(refresh)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	access2, refresh2 := body["access_token"].(string), body["refresh_token"].(string)
	require.NotEqual(t, refresh, refresh2, "every refresh rotates the refresh token")
	require.True(t, h.accessWorks(access2))
	require.True(t, h.accessWorks(access), "the old access token outlives the refresh by a minute")
	h.clock.add(supersededTTL + time.Second)
	require.False(t, h.accessWorks(access), "and then stops")

	// A refresh much later, after the race window, with the superseded token is a stolen copy: the
	// whole sign-in ends.
	h.clock.add(raceWindow)
	rr, body = h.refresh(refresh)
	require.Equal(t, http.StatusBadRequest, rr.Code)
	require.Equal(t, "invalid_grant", body["error"])
	require.False(t, h.accessWorks(access2), "reuse revokes the grant")
	_, body = h.refresh(refresh2)
	require.Equal(t, "invalid_grant", body["error"], "including for whoever held the current token")
}

// TestConcurrentRefreshesShareTheWinnersToken is Codex's behaviour from the spike: three processes
// present one refresh token at once. All three get an access token and the same refresh token.
func TestConcurrentRefreshesShareTheWinnersToken(t *testing.T) {
	h := newHarness(t)
	_, refresh := h.tokens()
	h.clock.add(time.Hour)
	var wg sync.WaitGroup
	results := make([]map[string]any, 3)
	codes := make([]int, 3)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr, body := h.refresh(refresh)
			codes[i], results[i] = rr.Code, body
		}()
	}
	wg.Wait()
	for i := range results {
		require.Equal(t, http.StatusOK, codes[i], "%v", results[i])
		require.Equal(t, results[0]["refresh_token"], results[i]["refresh_token"], "every racer holds the winner's refresh token")
		require.True(t, h.accessWorks(results[i]["access_token"].(string)))
	}
	// And the token they share keeps working.
	h.clock.add(time.Minute)
	rr, _ := h.refresh(results[0]["refresh_token"].(string))
	require.Equal(t, http.StatusOK, rr.Code)
}

func TestRefreshRefusals(t *testing.T) {
	h := newHarness(t)

	_, refresh := h.tokens()
	_, body := h.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {"https://chatgpt.com/oauth/codex/client.json"}})
	require.Equal(t, "invalid_client", body["error"], "a client that is not allowed here")

	_, body = h.refresh("odr_unknown")
	require.Equal(t, "invalid_grant", body["error"])

	h.clock.add(31 * 24 * time.Hour)
	_, body = h.refresh(refresh)
	require.Equal(t, "invalid_grant", body["error"], "a sign-in idle past idleTTL ends")
	_, _, err := h.st.OAuthGrants().GetByRefreshHash(context.Background(), auth.HashToken(refresh))
	require.ErrorIs(t, err, store.ErrNotFound, "and is deleted")

	access, refresh := h.tokens()
	now := h.clock.now()
	require.NoError(t, h.st.Users().SetDisabled(context.Background(), h.user.ID, &now))
	_, body = h.refresh(refresh)
	require.Equal(t, "invalid_grant", body["error"], "a disabled member's client cannot refresh")
	require.NoError(t, h.st.Users().SetDisabled(context.Background(), h.user.ID, nil))
	require.False(t, h.accessWorks(access), "and the sign-in is gone, not paused")

	// Revoked on the Tokens page: the refresh token stops too.
	access, refresh = h.tokens()
	list, err := h.st.Tokens().ListByUser(context.Background(), h.user.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.NoError(t, h.st.Tokens().Delete(context.Background(), list[0].ID, h.user.ID))
	require.False(t, h.accessWorks(access))
	_, body = h.refresh(refresh)
	require.Equal(t, "invalid_grant", body["error"])
}

func TestRedirectAllowed(t *testing.T) {
	reg := []string{"http://localhost/callback", "http://127.0.0.1/callback", "https://claude.ai/api/mcp/auth_callback"}
	for uri, want := range map[string]bool{
		"http://localhost:54311/callback":              true,
		"http://localhost/callback":                    true,
		"http://127.0.0.1:1/callback":                  true,
		"http://LOCALHOST:8080/callback":               true,
		"https://claude.ai/api/mcp/auth_callback":      true,
		"http://[::1]:8080/callback":                   false, // not registered
		"http://localhost:54311/callback/":             false,
		"http://localhost:54311/Callback":              false,
		"http://localhost:54311/callback?x=1":          false,
		"http://localhost:54311/callback#f":            false,
		"http://user@localhost:54311/callback":         false,
		"https://localhost:54311/callback":             false,
		"https://claude.ai/api/mcp/auth_callback/":     false,
		"https://claude.ai.evil/api/mcp/auth_callback": false,
		"http://localhost.evil.example/callback":       false,
	} {
		require.Equal(t, want, redirectAllowed(reg, uri), uri)
	}
}

func TestVerifierMatches(t *testing.T) {
	require.True(t, verifierMatches(verifier, challenge))
	require.False(t, verifierMatches(verifier+"x", challenge))
	require.False(t, verifierMatches(strings.Repeat("a", 129), challenge), "over 128 characters")
	require.False(t, verifierMatches(strings.Repeat("!", 43), challenge), "outside the unreserved set")
	sum := sha256.Sum256([]byte(verifier))
	require.Equal(t, challenge, base64.RawURLEncoding.EncodeToString(sum[:]))
	require.True(t, validChallenge(challenge))
	require.False(t, validChallenge(challenge+"="))
}

// pausedGrants holds the first grant Create until release closes, and says when it has got there.
type pausedGrants struct {
	store.Store
	reached chan struct{}
	release chan struct{}
	once    *sync.Once
}

func (p pausedGrants) OAuthGrants() store.OAuthGrantRepo {
	return pausedGrantRepo{OAuthGrantRepo: p.Store.OAuthGrants(), p: p}
}

func (p pausedGrants) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	return p.Store.Tx(ctx, func(tx store.Store) error {
		return fn(pausedGrants{Store: tx, reached: p.reached, release: p.release, once: p.once})
	})
}

type pausedGrantRepo struct {
	store.OAuthGrantRepo
	p pausedGrants
}

func (r pausedGrantRepo) Create(ctx context.Context, g *store.OAuthGrant, first *store.Token) error {
	r.p.once.Do(func() {
		close(r.p.reached)
		<-r.p.release
	})
	return r.OAuthGrantRepo.Create(ctx, g, first)
}

// Two exchanges of one code racing: the second arrives after the first has spent the code and before
// it has created its grant. The second is the replay and is refused, and the revocation it owes must
// still land on the grant the first goes on to create rather than on a grant that is not there yet.
func TestAReplayRacingTheFirstExchangeStillRevokesIt(t *testing.T) {
	h := newHarness(t)
	code := h.code()
	paused := pausedGrants{Store: h.st, reached: make(chan struct{}), release: make(chan struct{}), once: &sync.Once{}}
	h.srv.cfg.Store = paused

	type result struct {
		rr   *httptest.ResponseRecorder
		body map[string]any
	}
	first, second := make(chan result, 1), make(chan result, 1)
	go func() { rr, body := h.exchange(code); first <- result{rr, body} }()
	<-paused.reached // the first exchange is between spending the code and creating its grant
	go func() { rr, body := h.exchange(code); second <- result{rr, body} }()
	select {
	case <-second: // finished without waiting for the first: the race this test is about
		t.Fatal("the replay was answered before the first exchange had committed, so its revocation found nothing")
	case <-time.After(300 * time.Millisecond):
	}
	close(paused.release)

	a := <-first
	require.Equal(t, http.StatusOK, a.rr.Code, a.rr.Body.String())
	b := <-second
	require.Equal(t, http.StatusBadRequest, b.rr.Code)
	require.Equal(t, "invalid_grant", b.body["error"])
	require.False(t, h.accessWorks(a.body["access_token"].(string)), "the replay revoked what the first exchange issued")
}
