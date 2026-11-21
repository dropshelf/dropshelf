package mcpkind_test

import (
	"context"
	"encoding/json"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
	"github.com/dropshelf/dropshelf/internal/store"
)

// signIn runs the whole flow for the fixture's member, approving as subject.
func (f *fixture) signIn(subject string) {
	f.t.Helper()
	ctx := context.Background()
	authURL, pending, err := f.c.Begin(ctx, f.src, f.user.ID, redirectURI, "/drops/sales")
	require.NoError(f.t, err)
	back, err := f.srv.Approve(authURL, subject)
	require.NoError(f.t, err)
	u, err := url.Parse(back)
	require.NoError(f.t, err)
	require.Equal(f.t, pending.State, u.Query().Get("state"))
	require.NoError(f.t, f.c.Finish(ctx, f.src, pending, f.user.ID, redirectURI, u.Query().Get("state"), u.Query().Get("code")))
}

func TestOAuthBeginFinish(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	ctx := context.Background()
	authURL, pending, err := f.c.Begin(ctx, f.src, f.user.ID, redirectURI, "/drops/sales")
	require.NoError(t, err)
	require.Equal(t, f.src.ID, pending.SourceID)
	require.Equal(t, f.user.ID, pending.UserID)
	require.Equal(t, "/drops/sales", pending.ReturnTo)
	require.NotEmpty(t, pending.Verifier)
	require.True(t, pending.Expires.Equal(t0.Add(10*time.Minute)), "a sign-in is good for ten minutes")
	u, err := url.Parse(authURL)
	require.NoError(t, err)
	require.NotContains(t, authURL, pending.Verifier, "the verifier never leaves the server")
	require.Equal(t, redirectURI, u.Query().Get("redirect_uri"))

	// Approve checks the request as an authorization server would: S256, state, the resource.
	back, err := f.srv.Approve(authURL, "kari")
	require.NoError(t, err)
	bu, err := url.Parse(back)
	require.NoError(t, err)
	require.NoError(t, f.c.Finish(ctx, f.src, pending, f.user.ID, redirectURI, bu.Query().Get("state"), bu.Query().Get("code")))

	require.Equal(t, store.ConnConnected, f.state())
	out, err := f.c.Call(ctx, f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.NoError(t, err)
	require.JSONEq(t, `{"subject":"kari"}`, string(out))
}

func TestOAuthWithConfiguredClient(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.NoRegistration = true
	f.srv.ClientID, f.srv.ClientSecret = "dropshelf-client", "s3cret"
	_ = f.srv.Handler() // registers the configured client
	ctx := context.Background()

	_, _, err := f.c.Begin(ctx, f.src, f.user.ID, redirectURI, "")
	require.Error(t, err, "a server that registers no clients needs a client id on the source")
	require.Contains(t, err.Error(), "client id")

	sealed, err := f.c.Sealer.Seal([]byte("s3cret"))
	require.NoError(t, err)
	withClient := f.source("with-client", mcpkind.AuthOAuth, "dropshelf-client")
	withClient.SecretSealed = sealed
	require.NoError(t, f.st.Connectors().UpdateSource(ctx, withClient))
	f.src = withClient
	f.signIn("kari")
	out, err := f.c.Call(ctx, f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.NoError(t, err)
	require.JSONEq(t, `{"subject":"kari"}`, string(out))
}

func TestFinishRejectsWrongState(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	ctx := context.Background()
	authURL, pending, err := f.c.Begin(ctx, f.src, f.user.ID, redirectURI, "")
	require.NoError(t, err)
	back, err := f.srv.Approve(authURL, "kari")
	require.NoError(t, err)
	bu, _ := url.Parse(back)
	code := bu.Query().Get("code")

	require.Error(t, f.c.Finish(ctx, f.src, pending, f.user.ID, redirectURI, "another-state", code))
	_, err = f.st.Connectors().GetConnection(ctx, f.src.ID, f.user.ID)
	require.ErrorIs(t, err, store.ErrNotFound)

	late := t0.Add(11 * time.Minute)
	f.now.Store(&late)
	require.Error(t, f.c.Finish(ctx, f.src, pending, f.user.ID, redirectURI, pending.State, code), "a sign-in older than ten minutes is refused")

	now := t0
	f.now.Store(&now)
	other := f.source("other-mcp", mcpkind.AuthOAuth, "")
	require.Error(t, f.c.Finish(ctx, other, pending, f.user.ID, redirectURI, pending.State, code), "a sign-in begun for one source does not finish on another")
}

// Eight calls find the access token stale at once. Refresh tokens rotate, so a second refresh with
// the same token would be refused and lose the connection: exactly one may run.
func TestRefreshIsSingleFlightAcrossTransactions(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.signIn("kari")
	later := t0.Add(2 * time.Hour)
	f.now.Store(&later)
	// Long enough that all eight are waiting on the token endpoint, or on the row, at once.
	f.srv.TokenDelay = 300 * time.Millisecond

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.srv.Refreshes())
	require.Equal(t, store.ConnConnected, f.state())
	require.Zero(t, f.lostCount())
}

func TestRefusedRefreshMarksNeedsReauth(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.signIn("kari")
	f.srv.Revoke("kari")
	later := t0.Add(2 * time.Hour)
	f.now.Store(&later)
	_, err := f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.ErrorIs(t, err, mcpkind.ErrNeedsReauth)
	require.Equal(t, store.ConnNeedsReauth, f.state())
	require.Equal(t, 1, f.lostCount())
}

func TestSignInAgainRestoresAConnection(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.signIn("kari")
	f.srv.Revoke("kari")
	_, err := f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.ErrorIs(t, err, mcpkind.ErrNeedsReauth)
	f.srv.Restore("kari")
	f.signIn("kari")
	require.Equal(t, store.ConnConnected, f.state())
	_, err = f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.NoError(t, err)
}

func TestBeginOnTokenSourceRefused(t *testing.T) {
	f := newFixture(t, mcpkind.AuthToken)
	_, _, err := f.c.Begin(context.Background(), f.src, f.user.ID, redirectURI, "")
	require.Error(t, err)
	oauth := f.source("oauth-mcp", mcpkind.AuthOAuth, "")
	require.Error(t, f.c.UseToken(context.Background(), oauth, f.user.ID, "tok"), "a source that signs in with OAuth takes no pasted token")
}

// A sign-in begun by one member cannot be finished as another: whoever returns from the server must
// be the member who left for it, or one member's approval would land on another's account.
func TestFinishRejectsAnotherMember(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	ctx := context.Background()
	authURL, pending, err := f.c.Begin(ctx, f.src, f.user.ID, redirectURI, "")
	require.NoError(t, err)
	back, err := f.srv.Approve(authURL, "victim")
	require.NoError(t, err)
	bu, _ := url.Parse(back)
	other := f.member("other@example.com")
	err = f.c.Finish(ctx, f.src, pending, other.ID, redirectURI, bu.Query().Get("state"), bu.Query().Get("code"))
	require.Error(t, err)
	for _, id := range []string{f.user.ID, other.ID} {
		_, err = f.st.Connectors().GetConnection(ctx, f.src.ID, id)
		require.ErrorIs(t, err, store.ErrNotFound)
	}
}

// What answers at the server's well-known address decides where a member's code, the verifier and
// a client secret are sent. So its metadata must name itself as issuer, and every endpoint
// dropshelf posts to or sends the member to must be on that issuer's own origin.
func TestSignInHoldsTheServersMetadataToItsIssuer(t *testing.T) {
	for name, lie := range map[string]func(s *fixture){
		"an issuer that is not the one named":     func(f *fixture) { f.srv.MetaIssuer = "https://idp.example.com" },
		"a token endpoint on another host":        func(f *fixture) { f.srv.MetaToken = "https://evil.example.com/token" },
		"an authorize endpoint on another host":   func(f *fixture) { f.srv.MetaAuthorize = "https://idp.example.com/authorize" },
		"a registration endpoint on another host": func(f *fixture) { f.srv.MetaRegister = "https://evil.example.com/register" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, mcpkind.AuthOAuth)
			lie(f)
			_, _, err := f.c.Begin(context.Background(), f.src, f.user.ID, redirectURI, "")
			require.Error(t, err)
			require.Contains(t, err.Error(), "sign-in server")
		})
	}
}

// A client secret goes only to the sign-in server the admin named, never to one the MCP server's
// own metadata points at.
func TestConfiguredClientUsesThePinnedIssuer(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.NoRegistration = true
	f.srv.ClientID, f.srv.ClientSecret = "dropshelf-client", "s3cret"
	_ = f.srv.Handler()
	_, err := mcpkind.ParseConfig(json.RawMessage(`{"url":"https://a.example/mcp","auth":"oauth","oauthClientId":"x","tools":[]}`))
	require.Error(t, err, "a client id without the sign-in server's address")
	require.Contains(t, err.Error(), "oauthIssuer")
}

// The caller that happened to start a refresh goes away, by closing the tab or running out of
// time. The refresh still finishes: the server has already rotated the token, and losing its
// answer would leave a stored token that no longer works.
func TestRefreshSurvivesACancelledCaller(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.signIn("kari")
	later := t0.Add(2 * time.Hour)
	f.now.Store(&later)
	f.srv.TokenDelay = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := f.c.Call(ctx, f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.Error(t, err, "the caller ran out of time")

	require.Eventually(t, func() bool { return f.srv.Refreshes() == 1 }, 3*time.Second, 20*time.Millisecond)
	f.srv.TokenDelay = 0
	out, err := f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.NoError(t, err, "the refreshed token was stored")
	require.JSONEq(t, `{"subject":"kari"}`, string(out))
	require.Equal(t, 1, f.srv.Refreshes())
	require.Equal(t, store.ConnConnected, f.state())
}

// The admin replaces the client's secret. Members who signed in before keep working: the secret is
// read from the source when it is needed, not copied into each member's connection.
func TestRotatedClientSecretStillRefreshes(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.NoRegistration = true
	f.srv.ClientID, f.srv.ClientSecret = "dropshelf-client", "s3cret"
	_ = f.srv.Handler()
	ctx := context.Background()
	sealed, err := f.c.Sealer.Seal([]byte("s3cret"))
	require.NoError(t, err)
	f.src = f.source("with-client", mcpkind.AuthOAuth, "dropshelf-client")
	f.src.SecretSealed = sealed
	require.NoError(t, f.st.Connectors().UpdateSource(ctx, f.src))
	f.signIn("kari")

	f.srv.ClientSecret = "rotated"
	f.src.SecretSealed, err = f.c.Sealer.Seal([]byte("rotated"))
	require.NoError(t, err)
	require.NoError(t, f.st.Connectors().UpdateSource(ctx, f.src))
	later := t0.Add(2 * time.Hour)
	f.now.Store(&later)
	_, err = f.c.Call(ctx, f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.NoError(t, err)
	require.Equal(t, store.ConnConnected, f.state())
}

// Two replicas, each with its own client, find the access token stale at once. Nothing in one
// process can hold the other back: only the row's lock does.
func TestRefreshIsOnceAcrossClients(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.signIn("kari")
	later := t0.Add(2 * time.Hour)
	f.now.Store(&later)
	f.srv.TokenDelay = 300 * time.Millisecond
	other := &mcpkind.Client{Store: f.c.Store, Sealer: f.c.Sealer, Now: f.c.Now, AllowHTTP: true}

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		c := f.c
		if i%2 == 1 {
			c = other
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, 1, f.srv.Refreshes())
	require.Equal(t, store.ConnConnected, f.state())
}

// The sign-in server refuses the client, not the member's grant: a wrong client secret on the
// source, say. That is the source's fault and mending it must be enough, so no member is signed out.
func TestRefreshRefusedForTheClientKeepsTheConnection(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.signIn("kari")
	later := t0.Add(2 * time.Hour)
	f.now.Store(&later)
	f.srv.RefreshError = "invalid_client"
	_, err := f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.Error(t, err)
	require.Equal(t, store.ConnConnected, f.state())
	require.Zero(t, f.lostCount())

	f.srv.RefreshError = ""
	_, err = f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.NoError(t, err, "once the source is mended the same connection works")
}

// A member begins a sign-in, and before they return an admin points the source at another server.
// The code was for the old server: it is not traded, and nothing of the old one is stored for the new.
func TestSignInDoesNotOutliveAMovedSource(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	ctx := context.Background()
	authURL, pending, err := f.c.Begin(ctx, f.src, f.user.ID, redirectURI, "")
	require.NoError(t, err)
	back, err := f.srv.Approve(authURL, "kari")
	require.NoError(t, err)
	u, err := url.Parse(back)
	require.NoError(t, err)

	cfg, err := mcpkind.StoredConfig(f.src.Config)
	require.NoError(t, err)
	cfg.URL = f.srv.Base + "/elsewhere/mcp"
	f.src.Config, err = json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, f.st.Connectors().UpdateSource(ctx, f.src))
	before := len(f.srv.Requests())

	err = f.c.Finish(ctx, f.src, pending, f.user.ID, redirectURI, u.Query().Get("state"), u.Query().Get("code"))
	require.ErrorContains(t, err, "changed")
	require.Len(t, f.srv.Requests(), before, "nothing is sent to the sign-in server")
	_, err = f.st.Connectors().GetConnection(ctx, f.src.ID, f.user.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
}

// A sign-in asks for the scopes the server says it supports, so a server that gives a refresh
// token only when asked for it gives one.
func TestSignInAsksForTheServersScopes(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.Scopes = []string{"mcp:read", "offline_access"}
	authURL, _, err := f.c.Begin(context.Background(), f.src, f.user.ID, redirectURI, "")
	require.NoError(t, err)
	u, err := url.Parse(authURL)
	require.NoError(t, err)
	require.Equal(t, "mcp:read offline_access", u.Query().Get("scope"))
}

// A source with a client an admin registered pins its sign-in server, and still asks for the scopes
// the MCP server says it supports.
func TestSignInAsksForScopesWithAPinnedIssuer(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.srv.NoRegistration = true
	f.srv.ClientID = "dropshelf-client"
	f.srv.Scopes = []string{"mcp:read", "offline_access"}
	src := f.source("pinned-mcp", mcpkind.AuthOAuth, "dropshelf-client")
	authURL, _, err := f.c.Begin(context.Background(), src, f.user.ID, redirectURI, "")
	require.NoError(t, err)
	u, err := url.Parse(authURL)
	require.NoError(t, err)
	require.Equal(t, "mcp:read offline_access", u.Query().Get("scope"))
}

// A sign-in server that answers a grant that is gone with a bare 401 names no error. That is still
// the grant: the member is told to sign in again, and is not left connected to nothing.
func TestRefreshRefusedWithoutAWordNeedsReauth(t *testing.T) {
	f := newFixture(t, mcpkind.AuthOAuth)
	f.signIn("kari")
	later := t0.Add(2 * time.Hour)
	f.now.Store(&later)
	f.srv.RefreshBare = true
	_, err := f.c.Call(context.Background(), f.src, f.user.ID, "whoami", json.RawMessage(`{}`), 1<<20)
	require.ErrorIs(t, err, connector.ErrNeedsReauth)
	require.Equal(t, store.ConnNeedsReauth, f.state())
}
