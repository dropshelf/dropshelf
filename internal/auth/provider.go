package auth

import (
	"context"
	"errors"
	"net/http"
)

// Identity is what a login yields, before it is resolved to a user row.
type Identity struct {
	Subject       string // issuer + "|" + sub, or "none|local"
	Email         string
	EmailVerified bool // false when the claim is absent
	Name          string
	Picture       string
	// Groups are the identity provider's groups, when a claims mapper reads them; empty (never nil)
	// otherwise.
	Groups []string
	Claims map[string]any
}

// A ClaimsMapper reads an ID token's claims into the identity a login yields. The OIDC driver runs
// the registered mappers in order once it has verified the token; the first reads the standard
// claims.
type ClaimsMapper func(claims map[string]any, id *Identity)

var claimsMappers []ClaimsMapper

// RegisterClaims adds a claims mapper. It is called from init, before any login.
func RegisterClaims(m ClaimsMapper) { claimsMappers = append(claimsMappers, m) }

func init() { RegisterClaims(standardClaims) }

// ClaimStrings reads a claim that may be a string or a list of strings, as a list.
func ClaimStrings(claims map[string]any, name string) []string { return claimStrings(claims, name) }

// Provider is the login flow (spec section 6). Begin returns the URL to send the browser to and the
// state the callback needs; an empty URL means the provider needs no redirect and the caller should
// call Complete at once, which is how the none driver works. Complete verifies the callback against
// the state. LogoutURL is optional; empty means local logout only.
type Provider interface {
	Begin(ctx context.Context, returnTo string) (redirectURL string, state *AuthState, err error)
	Complete(ctx context.Context, r *http.Request, state *AuthState) (*Identity, error)
	LogoutURL(returnTo string) string
}

var (
	// ErrStateMismatch means the callback's state did not match the state in the login cookie: a
	// stale login, a cookie from another browser tab, or a forged callback.
	ErrStateMismatch = errors.New("auth: login state does not match")
	// ErrNonceMismatch means the ID token was minted for a different login than the one in progress.
	ErrNonceMismatch = errors.New("auth: id token nonce does not match")
	// ErrProviderDenied is the identity provider answering the callback with an error, which is what
	// a refused consent screen or a blocked user looks like.
	ErrProviderDenied = errors.New("auth: the identity provider refused the login")
)

// NoneProvider is the open-access driver of spec section 7.1: one fixed local identity, no redirect.
// The rest of the system never checks which provider is active.
type NoneProvider struct{}

// Begin returns an empty redirect URL, which tells the caller to call Complete at once.
func (NoneProvider) Begin(_ context.Context, returnTo string) (string, *AuthState, error) {
	return "", &AuthState{ReturnTo: returnTo}, nil
}

// Complete ignores the request and the state: there is nothing to verify, because nothing went out
// to a third party to come back.
func (NoneProvider) Complete(_ context.Context, _ *http.Request, _ *AuthState) (*Identity, error) {
	return &Identity{Subject: LocalSubject, Email: LocalEmail, EmailVerified: true, Name: "Local user", Groups: []string{}, Claims: map[string]any{}}, nil
}

// LogoutURL is empty: there is no upstream session to end.
func (NoneProvider) LogoutURL(string) string { return "" }
