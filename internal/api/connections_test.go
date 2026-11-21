package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind/mcptest"
)

// mcpAPI is the API fixture with connectors on, a test MCP server, and a source over it that signs
// members in with auth ("token" or "oauth"). The admin has added it; nobody is connected.
type mcpAPI struct {
	*fixture
	srv      *mcptest.Server
	sourceID string
}

// withMCPSource gives a fixture that has connectors on a test MCP server and a source over it named
// name, as an admin would have added it. Nobody is connected.
func withMCPSource(t *testing.T, f *fixture, name, auth string) (*mcptest.Server, string) {
	t.Helper()
	srv := mcptest.New()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { srv.Handler().ServeHTTP(w, r) }))
	t.Cleanup(hs.Close)
	srv.Base = hs.URL
	hs.Config.Handler = srv.Handler()
	c := &mcpkind.Client{Store: f.st, Sealer: f.deps.Admin.Connectors.Sealer(), Now: f.deps.Admin.Now, AllowHTTP: true, OnLost: f.deps.Admin.ConnectionLost}
	mcpkind.Setup(mcpkind.Options{Client: c, PublicURL: origin, AllowHTTP: true})
	t.Cleanup(func() { mcpkind.Setup(mcpkind.Options{}) })
	f.deps.Admin.MCP, f.deps.Admin.PublicURL = c, origin
	// The handler was built over the service as it was: build it again over the one with a client.
	f.h = New(f.deps)
	for token, subject := range map[string]string{"tok-admin": "admin", "tok-alice": "alice", "tok-bob": "bob"} {
		srv.AddToken(token, subject)
	}
	body, _ := json.Marshal(map[string]any{"name": name, "driver": "mcp", "config": map[string]any{"url": srv.URL(), "auth": auth, "tools": []string{}}})
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/admin/connectors", user: "admin", body: string(body)})
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	return srv, out["id"].(string)
}

func newMCPAPI(t *testing.T, auth string) *mcpAPI {
	t.Helper()
	f := newFixture(t)
	withConnectors(t, f)
	srv, id := withMCPSource(t, f, "company-mcp", auth)
	return &mcpAPI{fixture: f, srv: srv, sourceID: id}
}

func (m *mcpAPI) connect(t *testing.T, user string) {
	t.Helper()
	rr, _ := m.do(t, call{method: "POST", path: "/api/v1/connections/company-mcp/connect", user: user, body: `{"token":"tok-` + user + `"}`})
	require.Equal(t, http.StatusNoContent, rr.Code, rr.Body.String())
}

func (m *mcpAPI) allow(t *testing.T, tools ...string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"config": map[string]any{"url": m.srv.URL(), "auth": "token", "tools": tools}})
	rr, _ := m.do(t, call{method: "PATCH", path: "/api/v1/admin/connectors/" + m.sourceID, user: "admin", body: string(body)})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
}

func TestMCPSourceAsTheAdminSeesIt(t *testing.T) {
	m := newMCPAPI(t, "token")
	rr, out := m.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + m.sourceID, user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Equal(t, "mcp", out["kind"])
	require.Equal(t, "", out["secret"], "an MCP source with no client secret has none to report")
	require.EqualValues(t, 0, out["connections"])

	// The server's tools are read with the admin's own connection.
	rr, out = m.do(t, call{method: "POST", path: "/api/v1/admin/connectors/" + m.sourceID + "/test", user: "admin", body: "{}"})
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Equal(t, "connect_required", out["code"])
	m.connect(t, "admin")
	rr, out = m.do(t, call{method: "POST", path: "/api/v1/admin/connectors/" + m.sourceID + "/test", user: "admin", body: "{}"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, true, out["ok"])
	names := map[string]map[string]any{}
	for _, tl := range out["tools"].([]any) {
		names[tl.(map[string]any)["name"].(string)] = tl.(map[string]any)
	}
	require.Equal(t, true, names["sales_by_day"]["readOnly"])
	require.Equal(t, true, names["create_note"]["writes"])

	body, _ := json.Marshal(map[string]any{"config": map[string]any{"url": m.srv.URL(), "auth": "token", "tools": []string{"create_note"}}})
	rr, _ = m.do(t, call{method: "PATCH", path: "/api/v1/admin/connectors/" + m.sourceID, user: "admin", body: string(body)})
	require.Equal(t, http.StatusBadRequest, rr.Code, "a tool that may write cannot be allowed")
	m.allow(t, "sales_by_day", "whoami")

	rr, out = m.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + m.sourceID, user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.EqualValues(t, 1, out["connections"])

	rr, _ = m.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + m.sourceID + "/catalog", user: "admin"})
	require.Equal(t, http.StatusConflict, rr.Code, "an MCP source has tools, not tables")
}

func TestConnectByTokenAndListOverTheAPI(t *testing.T) {
	m := newMCPAPI(t, "token")
	rr, out := m.do(t, call{method: "GET", path: "/api/v1/connections", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	conns := out["connections"].([]any)
	require.Len(t, conns, 1)
	first := conns[0].(map[string]any)
	require.Equal(t, "company-mcp", first["source"])
	require.Equal(t, "token", first["auth"])
	require.Equal(t, "", first["state"])

	rr, _ = m.do(t, call{method: "POST", path: "/api/v1/connections/company-mcp/connect", user: "alice", body: `{"token":"wrong"}`})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	m.connect(t, "alice")
	_, out = m.do(t, call{method: "GET", path: "/api/v1/connections", user: "alice"})
	require.Equal(t, "connected", out["connections"].([]any)[0].(map[string]any)["state"])
	_, out = m.do(t, call{method: "GET", path: "/api/v1/connections", user: "bob"})
	require.Equal(t, "", out["connections"].([]any)[0].(map[string]any)["state"], "one member's connection is not another's")

	rr, _ = m.do(t, call{method: "DELETE", path: "/api/v1/connections/company-mcp", user: "alice"})
	require.Equal(t, http.StatusNoContent, rr.Code)
	rr, _ = m.do(t, call{method: "DELETE", path: "/api/v1/connections/company-mcp", user: "alice"})
	require.Equal(t, http.StatusNotFound, rr.Code)
	rr, _ = m.do(t, call{method: "POST", path: "/api/v1/connections/no-such/connect", user: "alice", body: `{"token":"x"}`})
	require.Equal(t, http.StatusNotFound, rr.Code)
}

// oauthStart begins a sign-in and returns the authorize address and the cookie that holds it.
func (m *mcpAPI) oauthStart(t *testing.T, user, body string) (string, *http.Cookie) {
	t.Helper()
	rr, out := m.do(t, call{method: "POST", path: "/api/v1/connections/company-mcp/connect", user: user, body: body})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var cookie *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == connectCookie {
			cookie = c
		}
	}
	require.NotNil(t, cookie, "the sign-in is held in a cookie")
	require.True(t, cookie.HttpOnly)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	return out["authorizeUrl"].(string), cookie
}

func (m *mcpAPI) callback(user, query string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", origin+"/api/v1/connections/callback?"+query, nil)
	req.Header.Set("X-Test-User", user)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rr := httptest.NewRecorder()
	m.h.ServeHTTP(rr, req)
	return rr
}

func TestConnectOAuthRoundTrip(t *testing.T) {
	m := newMCPAPI(t, "oauth")
	authURL, cookie := m.oauthStart(t, "alice", `{"returnTo":"/drops/sales"}`)
	u, err := url.Parse(authURL)
	require.NoError(t, err)
	require.Equal(t, origin+"/api/v1/connections/callback", u.Query().Get("redirect_uri"))
	require.NotContains(t, cookie.Value, u.Query().Get("state"), "the cookie is sealed, not readable")

	back, err := m.srv.Approve(authURL, "alice")
	require.NoError(t, err)
	bu, _ := url.Parse(back)
	rr := m.callback("alice", bu.RawQuery, cookie)
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	require.Equal(t, "/drops/sales", rr.Header().Get("Location"))
	cleared := false
	for _, c := range rr.Result().Cookies() {
		cleared = cleared || (c.Name == connectCookie && c.MaxAge < 0)
	}
	require.True(t, cleared, "the sign-in cookie is cleared once used")
	_, out := m.do(t, call{method: "GET", path: "/api/v1/connections", user: "alice"})
	require.Equal(t, "connected", out["connections"].([]any)[0].(map[string]any)["state"])
}

func TestCallbackRefusals(t *testing.T) {
	m := newMCPAPI(t, "oauth")
	authURL, cookie := m.oauthStart(t, "alice", `{}`)
	back, err := m.srv.Approve(authURL, "alice")
	require.NoError(t, err)
	bu, _ := url.Parse(back)

	connected := func(user string) string {
		_, out := m.do(t, call{method: "GET", path: "/api/v1/connections", user: user})
		return out["connections"].([]any)[0].(map[string]any)["state"].(string)
	}
	// Each refusal sends the member back to the Connections page with a reason, and connects nobody.
	for name, rr := range map[string]*httptest.ResponseRecorder{
		"no cookie":          m.callback("alice", bu.RawQuery, nil),
		"another member":     m.callback("bob", bu.RawQuery, cookie),
		"another state":      m.callback("alice", "code="+bu.Query().Get("code")+"&state=other", cookie),
		"the server said no": m.callback("alice", "error=access_denied&state="+bu.Query().Get("state"), cookie),
	} {
		require.Equal(t, http.StatusSeeOther, rr.Code, name)
		loc, err := url.Parse(rr.Header().Get("Location"))
		require.NoError(t, err, name)
		require.Equal(t, "/connections", loc.Path, name)
		require.NotEmpty(t, loc.Query().Get("error"), name)
	}
	require.Equal(t, "", connected("alice"))
	require.Equal(t, "", connected("bob"))

	// The same code, cookie and state, as the member who began it: only now does it connect. So
	// each refusal above was for its own reason, not because the sign-in was already spent.
	rr := m.callback("alice", bu.RawQuery, cookie)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	loc, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "company-mcp", loc.Query().Get("connected"), rr.Header().Get("Location"))
	require.Equal(t, "connected", connected("alice"))
}

// A token acts as its member for connecting with a token and for disconnecting, as it does for
// publishing. A sign-in through the browser needs the browser's own session at both ends.
func TestOAuthSignInNeedsASession(t *testing.T) {
	m := newMCPAPI(t, "oauth")
	m.users["alice"].Kind = auth.KindToken
	rr, _ := m.do(t, call{method: "POST", path: "/api/v1/connections/company-mcp/connect", user: "alice", body: `{}`})
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
}

func TestReturnToMustBeLocal(t *testing.T) {
	m := newMCPAPI(t, "oauth")
	for _, bad := range []string{"https://evil.example.com/", "//evil.example.com", `/\evil.example.com`, "drops/x", "/a\nb"} {
		body, _ := json.Marshal(map[string]string{"returnTo": bad})
		rr, _ := m.do(t, call{method: "POST", path: "/api/v1/connections/company-mcp/connect", user: "alice", body: string(body)})
		require.Equal(t, http.StatusBadRequest, rr.Code, bad)
	}
}

func TestMemberSeesAnMCPSourceAndItsTools(t *testing.T) {
	m := newMCPAPI(t, "token")
	m.connect(t, "admin")
	m.allow(t, "sales_by_day", "whoami")

	_, out := m.do(t, call{method: "GET", path: "/api/v1/connectors", user: "bob"})
	srcs := out["sources"].([]any)
	require.Len(t, srcs, 1)
	src := srcs[0].(map[string]any)
	require.Equal(t, "mcp", src["kind"])
	require.Equal(t, false, src["connected"])
	require.ElementsMatch(t, []any{"sales_by_day", "whoami"}, src["tools"])

	rr, out := m.do(t, call{method: "GET", path: "/api/v1/connectors/company-mcp", user: "bob"})
	require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
	require.Equal(t, "connect_required", out["code"])
	require.Contains(t, out["detail"], "/connections")
	m.connect(t, "bob")
	rr, out = m.do(t, call{method: "GET", path: "/api/v1/connectors/company-mcp", user: "bob"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	tools := out["tools"].([]any)
	require.Len(t, tools, 2, "a member is shown the tools drops may call, not everything the server offers")
	require.NotNil(t, tools[0].(map[string]any)["inputSchema"])

	rr, out = m.do(t, call{method: "POST", path: "/api/v1/connectors/company-mcp/run", user: "bob", body: `{"tool":"whoami","args":{}}`})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, map[string]any{"subject": "bob"}, out["result"])
	require.NotEmpty(t, out["fetchedAt"])
	rr, _ = m.do(t, call{method: "POST", path: "/api/v1/connectors/company-mcp/run", user: "bob", body: `{"tool":"create_note","args":{}}`})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr, _ = m.do(t, call{method: "POST", path: "/api/v1/connectors/company-mcp/run", user: "bob", body: `{"sql":"SELECT 1"}`})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr, out = m.do(t, call{method: "POST", path: "/api/v1/connectors/company-mcp/run", user: "alice", body: `{"tool":"whoami"}`})
	require.Equal(t, http.StatusConflict, rr.Code)
	require.Equal(t, "connect_required", out["code"])
}

func TestTokenNeverInAnswers(t *testing.T) {
	m := newMCPAPI(t, "token")
	m.connect(t, "admin")
	m.allow(t, "whoami")
	m.connect(t, "alice")
	for _, c := range []call{
		{method: "GET", path: "/api/v1/connections", user: "alice"},
		{method: "GET", path: "/api/v1/connectors", user: "alice"},
		{method: "GET", path: "/api/v1/connectors/company-mcp", user: "alice"},
		{method: "GET", path: "/api/v1/admin/connectors", user: "admin"},
		{method: "GET", path: "/api/v1/admin/connectors/" + m.sourceID, user: "admin"},
	} {
		rr, _ := m.do(t, c)
		require.Equal(t, http.StatusOK, rr.Code, c.path)
		require.False(t, strings.Contains(rr.Body.String(), "tok-"), c.path)
	}
}

// An admin checks an address before adding it as a source: the answer is the three steps and what
// to save. It is the admins' alone, and it saves nothing.
func TestProbeMCPServer(t *testing.T) {
	m := newMCPAPI(t, "oauth")
	body := `{"url":"` + m.srv.URL() + `"}`
	rr, out := m.do(t, call{method: "POST", path: "/api/v1/admin/connectors/probe", user: "admin", body: body})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "oauth", out["auth"])
	require.Equal(t, true, out["registersClients"])
	steps := out["steps"].([]any)
	require.Len(t, steps, 3)
	require.Equal(t, "connect", steps[0].(map[string]any)["id"])
	require.Equal(t, "ok", steps[0].(map[string]any)["state"])

	rr, _ = m.do(t, call{method: "POST", path: "/api/v1/admin/connectors/probe", user: "alice", body: body})
	require.Equal(t, http.StatusForbidden, rr.Code)
	rr, _ = m.do(t, call{method: "POST", path: "/api/v1/admin/connectors/probe", user: "admin", body: `{}`})
	require.Equal(t, http.StatusBadRequest, rr.Code)
	rr, _ = m.do(t, call{method: "POST", path: "/api/v1/admin/connectors/probe", user: "admin", body: `{"url":"` + strings.Repeat("a", 3000) + `"}`})
	require.Equal(t, http.StatusBadRequest, rr.Code)
}
