package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/config"
)

// e2eClient is the client the OIDC app allowlists for these tests, pinned so nothing is fetched.
const e2eClient = "https://client.example/dropshelf-test.json"

func buildOAuthApp(t *testing.T) *oidcApp {
	return buildOIDCApp(t, func(c *config.Config) {
		c.Auth.OAuth.Clients = []config.OAuthClient{{ID: e2eClient, Name: "Test Agent", RedirectURIs: []string{"http://127.0.0.1/callback"}}}
	})
}

const (
	tlsHost   = "drop.localhost:8443"
	tlsOrigin = "https://drop.localhost:8443"
)

// buildTLSOAuthApp is buildOAuthApp on https. An MCP client refuses OAuth discovery over plain http
// to anything but a loopback address, as Claude Code does, so the client end to end needs one.
func buildTLSOAuthApp(t *testing.T) *oidcApp {
	a := buildOIDCApp(t, func(c *config.Config) {
		c.Server.PublicBaseURL = tlsOrigin
		c.Auth.OAuth.Clients = []config.OAuthClient{{ID: e2eClient, Name: "Test Agent", RedirectURIs: []string{"http://127.0.0.1/callback"}}}
	})
	a.host = tlsHost
	return a
}

// serveTLS puts the app behind a TLS listener and returns an HTTP client that reaches it under the
// control host's name, which is how the app tells the control plane from a drop. The test
// certificate is issued for example.com, so the client verifies against that name.
func serveTLS(t *testing.T, h http.Handler) *http.Client {
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.ServerName = "example.com"
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	tr.DialTLSContext = nil
	return &http.Client{Transport: tr}
}

// browser plays the member's browser for an authorization URL: signed in with session, it opens the
// consent page, approves, and reads the code off the redirect to the client's loopback port.
func (a *oidcApp) browser(t *testing.T, session *http.Cookie) auth.AuthorizationCodeFetcher {
	return func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
		u, err := url.Parse(args.URL)
		if err != nil {
			return nil, err
		}
		rr := do(a.h, "GET", a.controlHost(), u.RequestURI(), nil, withCookie(session))
		if rr.Code != http.StatusOK {
			return nil, fmt.Errorf("consent page: %d %s", rr.Code, rr.Body.String())
		}
		body := rr.Body.String()
		i := strings.Index(body, `name="request" value="`)
		if i < 0 {
			return nil, fmt.Errorf("no sealed request on the consent page")
		}
		rest := body[i+len(`name="request" value="`):]
		form := url.Values{"request": {rest[:strings.Index(rest, `"`)]}, "decision": {"approve"}}.Encode()
		rr = do(a.h, "POST", a.controlHost(), "/oauth/authorize", strings.NewReader(form), map[string]string{
			"Origin": "https://" + a.controlHost(), "Cookie": session.Name + "=" + session.Value, "Content-Type": "application/x-www-form-urlencoded"})
		if rr.Code != http.StatusSeeOther {
			return nil, fmt.Errorf("consent: %d %s", rr.Code, rr.Body.String())
		}
		loc, err := url.Parse(rr.Header().Get("Location"))
		if err != nil {
			return nil, err
		}
		q := loc.Query()
		return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
	}
}

// TestAnMCPClientSignsInWithOAuthAndCallsATool is the whole of design 2026-10-03 through the real
// app, driven by the MCP Go SDK's own OAuth client: a 401 from /mcp, discovery through both metadata
// documents, a browser sign-in and approval, the code exchange, and a tool call with the token.
func TestAnMCPClientSignsInWithOAuthAndCallsATool(t *testing.T) {
	a := buildTLSOAuthApp(t)
	_, cookies := a.login(t, "")
	session := cookies["__Host-dropshelf_session"]
	require.NotNil(t, session, "%v", cookies)
	httpClient := serveTLS(t, a.h)

	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		PreregisteredClient:      &oauthex.ClientCredentials{ClientID: e2eClient},
		RedirectURL:              "http://127.0.0.1:53682/callback",
		AuthorizationCodeFetcher: a.browser(t, session),
		Client:                   httpClient,
	})
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: tlsOrigin + "/mcp",
		HTTPClient: httpClient, OAuthHandler: handler, DisableStandaloneSSE: true}, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()

	tools, err := cs.ListTools(context.Background(), nil)
	require.NoError(t, err)
	require.NotEmpty(t, tools.Tools)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_drops", Arguments: map[string]any{}})
	require.NoError(t, err)
	require.False(t, res.IsError, "%+v", res.Content)

	// The sign-in is on the member's Tokens list once, under the client's name.
	rr := do(a.h, "GET", tlsHost, "/api/v1/tokens", nil, withCookie(session))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var list struct {
		Items []struct {
			Name  string         `json:"name"`
			OAuth map[string]any `json:"oauth"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &list))
	require.Len(t, list.Items, 1)
	require.Equal(t, "Test Agent", list.Items[0].Name)
	require.Equal(t, "Test Agent", list.Items[0].OAuth["client"])
	require.NotEmpty(t, list.Items[0].OAuth["renewsUntil"])
}

// TestOAuthDiscoveryDocuments pins what an MCP client reads before it signs in, in OIDC mode.
func TestOAuthDiscoveryDocuments(t *testing.T) {
	a := buildOAuthApp(t)
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		rr := do(a.h, "GET", controlHost, path, nil, nil)
		require.Equal(t, http.StatusOK, rr.Code, path)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &doc), path)
		require.Equal(t, controlOrigin+"/mcp", doc["resource"])
		require.Equal(t, []any{controlOrigin}, doc["authorization_servers"], "the instance is its own authorization server")
		require.Empty(t, rr.Result().Cookies(), path)
	}
	rr := do(a.h, "GET", controlHost, "/.well-known/oauth-authorization-server", nil, nil)
	require.Equal(t, http.StatusOK, rr.Code)
	var meta map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &meta))
	require.Equal(t, controlOrigin, meta["issuer"])
	require.Equal(t, controlOrigin+"/oauth/token", meta["token_endpoint"])

	rr = do(a.h, "POST", controlHost, "/mcp", strings.NewReader(`{}`), map[string]string{"Content-Type": "application/json"})
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	require.Equal(t, `Bearer resource_metadata="`+controlOrigin+`/.well-known/oauth-protected-resource"`, rr.Header().Get("WWW-Authenticate"))
	rr = do(a.h, "POST", controlHost, "/mcp", strings.NewReader(`{}`), map[string]string{"Content-Type": "application/json", "Authorization": "Bearer odp_gone"})
	require.Equal(t, `Bearer error="invalid_token", resource_metadata="`+controlOrigin+`/.well-known/oauth-protected-resource"`, rr.Header().Get("WWW-Authenticate"))

	_, cookies := a.login(t, "")
	rr = do(a.h, "GET", controlHost, "/api/v1/instance", nil, withCookie(cookies["dropshelf_session"]))
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var inst struct {
		MCP struct {
			URL   string `json:"url"`
			OAuth bool   `json:"oauth"`
		} `json:"mcp"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &inst))
	require.Equal(t, controlOrigin+"/mcp", inst.MCP.URL)
	require.True(t, inst.MCP.OAuth)
}

// A member who is not signed in is sent through the identity provider and lands back on the
// consent page for the same request.
func TestOAuthAuthorizeSignsTheMemberInFirst(t *testing.T) {
	a := buildOAuthApp(t)
	q := url.Values{"response_type": {"code"}, "client_id": {e2eClient}, "redirect_uri": {"http://127.0.0.1:5000/callback"},
		"code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"}, "code_challenge_method": {"S256"}, "state": {"s"}}
	target := "/oauth/authorize?" + q.Encode()
	rr := do(a.h, "GET", controlHost, target, nil, nil)
	require.Equal(t, http.StatusSeeOther, rr.Code)
	loc, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "/auth/login", loc.Path)

	rr, cookies := a.login(t, loc.Query().Get("return_to"))
	require.Equal(t, controlOrigin+target, rr.Header().Get("Location"), "the login returns to the authorize request")
	rr = do(a.h, "GET", controlHost, target, nil, withCookie(cookies["dropshelf_session"]))
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), "Test Agent")
}
