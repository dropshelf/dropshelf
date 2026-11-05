package auth

import (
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

	"github.com/dropshelf/dropshelf/internal/auth/authtest"
	"github.com/dropshelf/dropshelf/internal/config"
)

// completeLogin drives the browser half of the flow against the fake issuer: follow Begin's redirect,
// the issuer auto-approves and redirects back, and Complete gets that callback request.
func completeLogin(t *testing.T, iss *authtest.Issuer, p *OIDC, ctx context.Context) (*Identity, error) {
	t.Helper()
	redirect, st, err := p.Begin(ctx, "https://drop.example.com/after")
	require.NoError(t, err)
	require.NotEmpty(t, redirect)
	require.Equal(t, "https://drop.example.com/after", st.ReturnTo)
	u, err := url.Parse(redirect)
	require.NoError(t, err)
	require.Equal(t, "S256", u.Query().Get("code_challenge_method"))
	require.NotEmpty(t, u.Query().Get("nonce"))
	require.Equal(t, st.State, u.Query().Get("state"))

	client := iss.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(redirect)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusFound, resp.StatusCode)
	cb := httptest.NewRequest("GET", resp.Header.Get("Location"), nil)
	return p.Complete(ctx, cb, st)
}

func TestOIDCLoginRoundTrip(t *testing.T) {
	iss := authtest.New(t)
	iss.Sub = "auth0|abc"
	iss.Claims = map[string]any{"email": "arman@example.com", "email_verified": true, "name": "Arman", "picture": "https://p/x.png",
		"https://drop.example.com/roles": []any{"dropshelf-admin"}}
	ctx := oidc.ClientContext(context.Background(), iss.Client())
	p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
	require.NoError(t, err)

	id, err := completeLogin(t, iss, p, ctx)
	require.NoError(t, err)
	require.Equal(t, iss.URL()+"|auth0|abc", id.Subject)
	require.Equal(t, "arman@example.com", id.Email)
	require.True(t, id.EmailVerified)
	require.Equal(t, "Arman", id.Name)
	require.Equal(t, "https://p/x.png", id.Picture)
	require.Equal(t, []any{"dropshelf-admin"}, id.Claims["https://drop.example.com/roles"])
}

func TestOIDCMissingEmailVerifiedCountsAsUnverified(t *testing.T) {
	iss := authtest.New(t)
	iss.Claims = map[string]any{"email": "x@example.com"}
	ctx := oidc.ClientContext(context.Background(), iss.Client())
	p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
	require.NoError(t, err)
	id, err := completeLogin(t, iss, p, ctx)
	require.NoError(t, err)
	require.False(t, id.EmailVerified)
}

// assumeEmailVerified is for a directory that controls every address it admits and does not say
// so. It fills in an absent claim and never overrides one that is there.
func TestOIDCAssumeEmailVerifiedFillsInOnlyAnAbsentClaim(t *testing.T) {
	for name, tc := range map[string]struct {
		claims map[string]any
		want   bool
	}{
		"absent":        {map[string]any{"email": "x@example.com"}, true},
		"stated false":  {map[string]any{"email": "x@example.com", "email_verified": false}, false},
		"stated true":   {map[string]any{"email": "x@example.com", "email_verified": true}, true},
		"not a boolean": {map[string]any{"email": "x@example.com", "email_verified": "true"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			iss := authtest.New(t)
			iss.Claims = tc.claims
			ctx := oidc.ClientContext(context.Background(), iss.Client())
			cfg := iss.Config()
			cfg.AssumeEmailVerified = true
			p, err := NewOIDC(ctx, cfg, "https://drop.example.com/auth/callback")
			require.NoError(t, err)
			id, err := completeLogin(t, iss, p, ctx)
			require.NoError(t, err)
			require.Equal(t, tc.want, id.EmailVerified)
		})
	}
}

func TestOIDCRejectsStateAndNonceMismatch(t *testing.T) {
	iss := authtest.New(t)
	ctx := oidc.ClientContext(context.Background(), iss.Client())
	p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
	require.NoError(t, err)

	redirect, st, err := p.Begin(ctx, "")
	require.NoError(t, err)
	client := iss.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(redirect)
	require.NoError(t, err)
	resp.Body.Close()
	loc := resp.Header.Get("Location")

	other := *st
	other.State = "someone-elses-state"
	_, err = p.Complete(ctx, httptest.NewRequest("GET", loc, nil), &other)
	require.ErrorIs(t, err, ErrStateMismatch)

	// A callback with no state at all, against a login cookie that never got one: the two are equal,
	// and equality is not enough.
	empty := *st
	empty.State = ""
	_, err = p.Complete(ctx, httptest.NewRequest("GET", "/auth/callback", nil), &empty)
	require.ErrorIs(t, err, ErrStateMismatch, "an empty state must never match")

	wrongNonce := *st
	wrongNonce.Nonce = "not-the-nonce"
	_, err = p.Complete(ctx, httptest.NewRequest("GET", loc, nil), &wrongNonce)
	require.ErrorIs(t, err, ErrNonceMismatch)
}

// TestOIDCRejectsUnverifiableIDToken mints ID tokens that must not verify. The fake issuer merges
// Claims over the ones it would sign anyway, so a test can override iss, aud or exp. Every case here
// would come back as a successful login if Complete decoded the token instead of verifying it.
func TestOIDCRejectsUnverifiableIDToken(t *testing.T) {
	for _, tc := range []struct {
		name   string
		claims map[string]any
	}{
		{"minted for another client", map[string]any{"aud": "another-client"}},
		{"minted by another issuer", map[string]any{"iss": "https://evil.example.com"}},
		{"already expired", map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			iss := authtest.New(t)
			iss.Claims = tc.claims
			ctx := oidc.ClientContext(context.Background(), iss.Client())
			p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
			require.NoError(t, err)
			_, err = completeLogin(t, iss, p, ctx)
			require.ErrorContains(t, err, "auth: id token")
		})
	}
}

// discoveryOnly serves one handcrafted discovery document and nothing else, which is how a test
// reaches metadata the fake issuer would never advertise. extra is merged over the four required
// fields, so a case can drop end_session_endpoint or advertise a broken one.
func discoveryOnly(t *testing.T, extra map[string]any) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		doc := map[string]any{
			"issuer":                 srv.URL,
			"authorization_endpoint": srv.URL + "/authorize",
			"token_endpoint":         srv.URL + "/token",
			"jwks_uri":               srv.URL + "/jwks",
		}
		for k, v := range extra {
			doc[k] = v
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(doc); err != nil {
			t.Errorf("discoveryOnly: encode: %v", err)
		}
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestNewOIDCEndSessionEndpointDiscovery covers both halves of the optional endpoint. Absent is
// legitimate and means local-only logout. A value that is not a string is invalid discovery metadata,
// and reading it as absent would quietly downgrade logout for the life of the process instead of
// failing the startup that reads it.
func TestNewOIDCEndSessionEndpointDiscovery(t *testing.T) {
	cfg := func(issuer string) config.OIDCConfig {
		return config.OIDCConfig{Issuer: issuer, ClientID: authtest.ClientID, Scopes: []string{"openid"}}
	}

	t.Run("absent means local logout only", func(t *testing.T) {
		srv := discoveryOnly(t, nil)
		ctx := oidc.ClientContext(context.Background(), srv.Client())
		p, err := NewOIDC(ctx, cfg(srv.URL), "https://drop.example.com/auth/callback")
		require.NoError(t, err, "an issuer with no end_session_endpoint is valid")
		require.Empty(t, p.LogoutURL("https://drop.example.com/"))
	})

	t.Run("a non-string value fails startup", func(t *testing.T) {
		srv := discoveryOnly(t, map[string]any{"end_session_endpoint": 12345})
		ctx := oidc.ClientContext(context.Background(), srv.Client())
		_, err := NewOIDC(ctx, cfg(srv.URL), "https://drop.example.com/auth/callback")
		require.ErrorContains(t, err, "end_session_endpoint")
	})

	// An advertised endpoint that will not parse is the third case. Parsing it at logout time and
	// answering "" would leave the instance on local-only logout for the life of the process, and
	// the operator would learn of it the first time somebody signed out. It is a startup failure.
	t.Run("an unparseable value fails startup", func(t *testing.T) {
		srv := discoveryOnly(t, map[string]any{"end_session_endpoint": "https://iss.example.com:notaport/logout"})
		ctx := oidc.ClientContext(context.Background(), srv.Client())
		_, err := NewOIDC(ctx, cfg(srv.URL), "https://drop.example.com/auth/callback")
		require.ErrorContains(t, err, "end_session_endpoint")
		require.ErrorContains(t, err, "notaport", "the offending value is named, so the operator can fix it")
	})

	// A parseable endpoint is kept, and LogoutURL adds its parameters without consuming the value:
	// two calls answer the same URL, and neither loses the query the issuer advertised.
	t.Run("a parseable value is used for every logout", func(t *testing.T) {
		srv := discoveryOnly(t, map[string]any{"end_session_endpoint": "https://iss.example.com/logout?tenant=t1"})
		ctx := oidc.ClientContext(context.Background(), srv.Client())
		p, err := NewOIDC(ctx, cfg(srv.URL), "https://drop.example.com/auth/callback")
		require.NoError(t, err)
		first := p.LogoutURL("https://drop.example.com/")
		require.Equal(t, first, p.LogoutURL("https://drop.example.com/"))
		u, err := url.Parse(first)
		require.NoError(t, err)
		require.Equal(t, "t1", u.Query().Get("tenant"), "the issuer's own query survives")
		require.Equal(t, authtest.ClientID, u.Query().Get("client_id"))
		require.Equal(t, "https://drop.example.com/", u.Query().Get("post_logout_redirect_uri"))
	})
}

func TestOIDCProviderDenied(t *testing.T) {
	iss := authtest.New(t)
	iss.Deny = true
	ctx := oidc.ClientContext(context.Background(), iss.Client())
	p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
	require.NoError(t, err)
	_, err = completeLogin(t, iss, p, ctx)
	require.ErrorIs(t, err, ErrProviderDenied)
}

func TestOIDCLogoutURL(t *testing.T) {
	iss := authtest.New(t)
	ctx := oidc.ClientContext(context.Background(), iss.Client())
	p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
	require.NoError(t, err)
	lo := p.LogoutURL("https://drop.example.com/")
	require.True(t, strings.HasPrefix(lo, iss.URL()+"/logout?"), lo)
	u, _ := url.Parse(lo)
	require.Equal(t, "test-client", u.Query().Get("client_id"))
	require.Equal(t, "https://drop.example.com/", u.Query().Get("post_logout_redirect_uri"))

	// The URL has to work at the issuer, not just look right, and LogoutCalls has to see the visit.
	client := iss.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Get(lo)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusFound, resp.StatusCode)
	require.Equal(t, "https://drop.example.com/", resp.Header.Get("Location"))
	require.Equal(t, 1, iss.LogoutCalls())

	// An issuer that advertises no end_session_endpoint gets local logout only.
	require.Empty(t, (&OIDC{}).LogoutURL("https://drop.example.com/"))
}

func TestNoneProviderCompletesImmediately(t *testing.T) {
	var p Provider = NoneProvider{}
	redirect, st, err := p.Begin(context.Background(), "https://drop.localhost:8080/x")
	require.NoError(t, err)
	require.Empty(t, redirect, "no redirect means complete now")
	id, err := p.Complete(context.Background(), nil, st)
	require.NoError(t, err)
	require.Equal(t, LocalSubject, id.Subject)
	require.Equal(t, LocalEmail, id.Email)
	require.True(t, id.EmailVerified)
	require.NotNil(t, id.Groups, "Identity.Groups is empty, never nil")
	require.Empty(t, p.LogoutURL("x"))
}

// A registered claims mapper reads more of the ID token after the standard claims; ClaimStrings
// reads a claim that is a list or a single string. With no mapper beyond the standard one, Groups is
// empty, never nil.
func TestAClaimsMapperReadsMoreOfTheToken(t *testing.T) {
	for name, tc := range map[string]struct {
		mapped bool
		claims map[string]any
		want   []string
	}{
		"a list":              {true, map[string]any{"crews": []any{"sales", "marketing"}}, []string{"sales", "marketing"}},
		"a string":            {true, map[string]any{"crews": "sales"}, []string{"sales"}},
		"absent":              {true, map[string]any{}, []string{}},
		"no mapper":           {false, map[string]any{"crews": []any{"sales"}}, []string{}},
		"non-strings skipped": {true, map[string]any{"crews": []any{"sales", 7}}, []string{"sales"}},
	} {
		t.Run(name, func(t *testing.T) {
			saved := claimsMappers
			t.Cleanup(func() { claimsMappers = saved })
			if tc.mapped {
				RegisterClaims(func(claims map[string]any, id *Identity) { id.Groups = ClaimStrings(claims, "crews") })
			}
			iss := authtest.New(t)
			iss.Claims = map[string]any{"email": "x@example.com", "email_verified": true, "name": "X"}
			for k, v := range tc.claims {
				iss.Claims[k] = v
			}
			ctx := oidc.ClientContext(context.Background(), iss.Client())
			p, err := NewOIDC(ctx, iss.Config(), "https://drop.example.com/auth/callback")
			require.NoError(t, err)
			id, err := completeLogin(t, iss, p, ctx)
			require.NoError(t, err)
			require.Equal(t, "x@example.com", id.Email, "the standard claims are read first")
			require.Equal(t, "X", id.Name)
			require.NotNil(t, id.Groups)
			require.Equal(t, tc.want, id.Groups)
		})
	}
}
