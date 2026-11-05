package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/dropshelf/dropshelf/internal/config"
)

// OIDC is the authorization code flow with PKCE against any OpenID Connect issuer (spec 9.3).
type OIDC struct {
	issuer     string
	clientID   string
	verifier   *oidc.IDTokenVerifier
	oauth      oauth2.Config
	endSession *url.URL // nil when the issuer advertises no end_session_endpoint
	now        func() time.Time
	// assumeVerified is auth.oidc.assumeEmailVerified: an absent email_verified claim counts as true.
	assumeVerified bool
}

// NewOIDC discovers the issuer. It is called once at startup, so an unreachable issuer fails the
// process rather than the first login. The HTTP client used for discovery, for the JWKS fetch and for
// the token exchange is the one on ctx (see oidc.ClientContext), which is what lets tests point the
// driver at an in-process issuer.
func NewOIDC(ctx context.Context, cfg config.OIDCConfig, redirectURL string) (*OIDC, error) {
	p, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("auth: oidc discovery for %s: %w", cfg.Issuer, err)
	}
	// end_session_endpoint is optional and not part of go-oidc's own struct, so it is read from the
	// raw discovery document. An issuer that omits it gets local-only logout, which is the zero value
	// here, but one that advertises it as something other than a string has invalid discovery metadata
	// and must fail startup rather than be quietly demoted to local-only logout.
	var extra struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := p.Claims(&extra); err != nil {
		return nil, fmt.Errorf("auth: oidc discovery for %s: end_session_endpoint: %w", cfg.Issuer, err)
	}
	// The endpoint is parsed here rather than at logout time, for the same reason the decode above is
	// surfaced from here: an endpoint the issuer advertises but that will not parse is invalid
	// discovery metadata, and parsing it at the first logout would demote that instance to local-only
	// logout silently, for the life of the process. An endpoint the issuer does not advertise at all
	// stays the nil below, which is local-only logout by design.
	var endSession *url.URL
	if extra.EndSession != "" {
		endSession, err = url.Parse(extra.EndSession)
		if err != nil {
			return nil, fmt.Errorf("auth: oidc discovery for %s: end_session_endpoint %q: %w", cfg.Issuer, extra.EndSession, err)
		}
	}
	return &OIDC{
		issuer:         cfg.Issuer,
		clientID:       cfg.ClientID,
		assumeVerified: cfg.AssumeEmailVerified,
		verifier:       p.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		oauth: oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: p.Endpoint(),
			RedirectURL: redirectURL, Scopes: cfg.Scopes},
		endSession: endSession,
		now:        time.Now,
	}, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Begin builds the authorization URL. prompt is left unset so an existing IdP session completes
// silently. The PKCE verifier stays private: only its S256 challenge goes in the URL. State and nonce
// are in the URL by design, which is what makes them useful; all three also travel back to the caller
// in the AuthState it seals into the encrypted login cookie, and Complete compares the callback and
// the ID token against that copy.
func (o *OIDC) Begin(_ context.Context, returnTo string) (string, *AuthState, error) {
	state, err := randomToken()
	if err != nil {
		return "", nil, fmt.Errorf("auth: login state: %w", err)
	}
	nonce, err := randomToken()
	if err != nil {
		return "", nil, fmt.Errorf("auth: login nonce: %w", err)
	}
	verifier := oauth2.GenerateVerifier()
	u := o.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
	return u, &AuthState{State: state, Verifier: verifier, Nonce: nonce, ReturnTo: returnTo, IssuedAt: o.now().Unix()}, nil
}

// Complete exchanges the code and validates the ID token, including the nonce. A missing
// email_verified claim counts as unverified, unless auth.oidc.assumeEmailVerified is set.
func (o *OIDC) Complete(ctx context.Context, r *http.Request, st *AuthState) (*Identity, error) {
	q := r.URL.Query()
	// An empty state in the cookie is never a match: without this, a callback carrying no state at all
	// would pass against a zero-valued AuthState.
	if st.State == "" || q.Get("state") != st.State {
		return nil, ErrStateMismatch
	}
	if e := q.Get("error"); e != "" {
		return nil, fmt.Errorf("%w: %s: %s", ErrProviderDenied, e, q.Get("error_description"))
	}
	tok, err := o.oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return nil, fmt.Errorf("auth: code exchange: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, fmt.Errorf("auth: token response carried no id_token")
	}
	idt, err := o.verifier.Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("auth: id token: %w", err)
	}
	if idt.Nonce != st.Nonce {
		return nil, ErrNonceMismatch
	}
	claims := map[string]any{}
	if err := idt.Claims(&claims); err != nil {
		return nil, fmt.Errorf("auth: id token claims: %w", err)
	}
	verified, _ := claims["email_verified"].(bool)
	if _, stated := claims["email_verified"]; !stated && o.assumeVerified {
		verified = true
	}
	id := &Identity{Subject: o.issuer + "|" + idt.Subject, EmailVerified: verified, Groups: []string{}, Claims: claims}
	for _, m := range claimsMappers {
		m(claims, id)
	}
	return id, nil
}

// standardClaims is the first claims mapper: the address, name and picture every OIDC provider sends.
func standardClaims(claims map[string]any, id *Identity) {
	id.Email = stringClaim(claims, "email")
	id.Name = stringClaim(claims, "name")
	id.Picture = stringClaim(claims, "picture")
}

func stringClaim(claims map[string]any, name string) string {
	s, _ := claims[name].(string)
	return s
}

// LogoutURL is RP-initiated logout when the issuer advertises end_session_endpoint. For Auth0 the
// post_logout_redirect_uri must be allow-listed in the tenant. An issuer that advertises no endpoint
// gets local-only logout, which is the empty string; there is no other way for this to answer one,
// because NewOIDC has already refused a value that would not parse.
func (o *OIDC) LogoutURL(returnTo string) string {
	if o.endSession == nil {
		return ""
	}
	// A copy, so the discovered endpoint keeps its own query across calls.
	u := *o.endSession
	q := u.Query()
	q.Set("client_id", o.clientID)
	q.Set("post_logout_redirect_uri", returnTo)
	u.RawQuery = q.Encode()
	return u.String()
}
