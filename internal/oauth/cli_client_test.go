package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// The CLI's sign-in (design 2026-11-11 section 7.2): a client the instance serves itself, which may
// ask for the instance as its resource, and RFC 7009 revocation.

const cliCallback = "http://127.0.0.1:53682/callback"

var cliClient = base + CLIClientPath

// cliCode runs the browser half for the CLI client with resource and returns the redirect.
func (h *harness) cliAuthorize(resource string) *httptest.ResponseRecorder {
	h.t.Helper()
	h.sessions.signIn(h.user)
	v := url.Values{"response_type": {"code"}, "client_id": {cliClient}, "redirect_uri": {cliCallback}, "state": {"st8"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "resource": {resource}}
	return h.do(httptest.NewRequest(http.MethodGet, base+"/oauth/authorize?"+v.Encode(), nil))
}

func (h *harness) cliTokens(resource string) (access, refresh string) {
	h.t.Helper()
	rr := h.cliAuthorize(resource)
	require.Equal(h.t, http.StatusOK, rr.Code, rr.Body.String())
	body := rr.Body.String()
	i := strings.Index(body, `name="request" value="`)
	require.Positive(h.t, i)
	rest := body[i+len(`name="request" value="`):]
	rr = h.consent(rest[:strings.Index(rest, `"`)], "approve", base)
	require.Equal(h.t, http.StatusSeeOther, rr.Code, rr.Body.String())
	loc, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(h.t, err)
	require.Equal(h.t, "127.0.0.1:53682", loc.Host)
	tr, tb := h.tokenRequest(url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "client_id": {cliClient},
		"redirect_uri": {cliCallback}, "code_verifier": {verifier}, "resource": {resource}})
	require.Equal(h.t, http.StatusOK, tr.Code, tr.Body.String())
	return tb["access_token"].(string), tb["refresh_token"].(string)
}

func (h *harness) revoke(form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, base+"/oauth/revoke", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return h.do(req)
}

func TestTheCLIClientDocumentIsServedAndAllowed(t *testing.T) {
	h := newHarness(t)
	rr := h.do(httptest.NewRequest(http.MethodGet, base+CLIClientPath, nil))
	require.Equal(t, http.StatusOK, rr.Code)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &doc))
	require.Equal(t, cliClient, doc["client_id"])
	require.Equal(t, "dropshelf CLI", doc["client_name"])
	require.Equal(t, []any{"http://127.0.0.1/callback"}, doc["redirect_uris"])
	require.Equal(t, "none", doc["token_endpoint_auth_method"])
	require.Equal(t, []any{"authorization_code", "refresh_token"}, doc["grant_types"])

	// Not on the configured allowlist, and never fetched: the instance knows its own client.
	rr = h.cliAuthorize(base + "/mcp")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), "dropshelf CLI")
}

func TestTheCLIMayAskForTheInstanceAsItsResource(t *testing.T) {
	h := newHarness(t)
	access, _ := h.cliTokens(base)
	require.True(t, h.accessWorks(access))
	access, _ = h.cliTokens(base + "/")
	require.True(t, h.accessWorks(access))
}

func TestAnotherClientMayNot(t *testing.T) {
	h := newHarness(t)
	h.sessions.signIn(h.user)
	rr := h.do(httptest.NewRequest(http.MethodGet, authorizeURL(func(v url.Values) { v.Set("resource", base) }), nil))
	require.Equal(t, http.StatusSeeOther, rr.Code, rr.Body.String())
	loc, err := url.Parse(rr.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "invalid_target", loc.Query().Get("error"))
	tr, body := h.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"x"}, "client_id": {testClient}, "resource": {base}})
	require.Equal(t, http.StatusBadRequest, tr.Code)
	require.Equal(t, "invalid_target", body["error"])
}

func TestACLIGrantDoesNotCountAsAnAgent(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.cliTokens(base)
	_, err := h.st.OAuthGrants().NewestLive(ctx, h.user.ID, h.clock.now())
	require.ErrorIs(t, err, store.ErrNotFound, "the CLI is not an agent connection")
	h.tokens()
	g, err := h.st.OAuthGrants().NewestLive(ctx, h.user.ID, h.clock.now())
	require.NoError(t, err)
	require.Equal(t, "mcp", g.Kind)
	require.Equal(t, testClient, g.ClientID)
}

func TestRevokeEndsTheGrant(t *testing.T) {
	h := newHarness(t)
	access, refresh := h.cliTokens(base)
	rr := h.revoke(url.Values{"token": {refresh}, "token_type_hint": {"refresh_token"}})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.False(t, h.accessWorks(access), "the grant's access tokens go with it")
	tr, _ := h.refresh(refresh)
	require.Equal(t, http.StatusBadRequest, tr.Code)

	// An access token revokes its grant too.
	access, refresh = h.cliTokens(base)
	rr = h.revoke(url.Values{"token": {access}})
	require.Equal(t, http.StatusOK, rr.Code)
	require.False(t, h.accessWorks(access))
	tr, _ = h.tokenRequest(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {cliClient}, "resource": {base}})
	require.Equal(t, http.StatusBadRequest, tr.Code)
}

func TestRevokeOfAnUnknownTokenIs200(t *testing.T) {
	h := newHarness(t)
	require.Equal(t, http.StatusOK, h.revoke(url.Values{"token": {"nope"}}).Code)
	require.Equal(t, http.StatusBadRequest, h.revoke(url.Values{}).Code, "a request with no token is malformed")
}

func TestTheMetadataNamesTheRevocationEndpoint(t *testing.T) {
	h := newHarness(t)
	rr := h.do(httptest.NewRequest(http.MethodGet, base+MetadataPath, nil))
	var doc map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &doc))
	require.Equal(t, base+"/oauth/revoke", doc["revocation_endpoint"])
}

// failingDeletes is the store with grant deletion failing, as a database blip would.
type failingDeletes struct{ store.Store }

func (f failingDeletes) OAuthGrants() store.OAuthGrantRepo {
	return failingDeleteRepo{OAuthGrantRepo: f.Store.OAuthGrants()}
}

type failingDeleteRepo struct{ store.OAuthGrantRepo }

func (failingDeleteRepo) Delete(context.Context, string) error {
	return errors.New("the store is down")
}

func TestARevocationThatCouldNotBeStoredIsNotASuccess(t *testing.T) {
	h := newHarness(t)
	_, refresh := h.cliTokens(base)
	h.srv.cfg.Store = failingDeletes{Store: h.st}
	rr := h.revoke(url.Values{"token": {refresh}})
	require.Equal(t, http.StatusServiceUnavailable, rr.Code, "RFC 7009 2.2.1: the client should retry")
}
