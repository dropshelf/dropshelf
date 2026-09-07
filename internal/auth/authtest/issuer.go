// Package authtest is an in-process OpenID Connect issuer for tests. It approves every login unless
// Deny is set, checks the PKCE verifier, and signs RS256 ID tokens with a key made per test.
package authtest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dropshelf/dropshelf/internal/config"
)

const (
	// ClientID and ClientSecret are the only credentials the token endpoint accepts.
	ClientID     = "test-client"
	ClientSecret = "test-secret"
	keyID        = "test-key-1"
)

// pending is one issued authorization code: what the authorize request promised, held until the token
// endpoint redeems it.
type pending struct {
	nonce, challenge, redirectURI string
}

// Issuer is the fake identity provider. Set Sub and Claims before the login you want them in.
type Issuer struct {
	Sub    string
	Claims map[string]any
	Deny   bool

	t       *testing.T
	srv     *httptest.Server
	key     *rsa.PrivateKey
	mu      sync.Mutex
	codes   map[string]pending
	logouts atomic.Int32
}

// New starts an issuer on a loopback address and shuts it down when the test ends.
func New(t *testing.T) *Issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	iss := &Issuer{Sub: "sub-1", Claims: map[string]any{}, t: t, key: key, codes: map[string]pending{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", iss.discovery)
	mux.HandleFunc("GET /jwks", iss.jwks)
	mux.HandleFunc("GET /authorize", iss.authorize)
	mux.HandleFunc("POST /token", iss.token)
	mux.HandleFunc("GET /logout", func(w http.ResponseWriter, r *http.Request) {
		iss.logouts.Add(1)
		http.Redirect(w, r, r.URL.Query().Get("post_logout_redirect_uri"), http.StatusFound)
	})
	iss.srv = httptest.NewServer(mux)
	t.Cleanup(iss.srv.Close)
	return iss
}

// URL is the issuer identifier, which is also the base URL of every endpoint.
func (i *Issuer) URL() string { return i.srv.URL }

// Client reaches the issuer. Give it to the driver through oidc.ClientContext: discovery, the JWKS
// fetch and the token exchange all go through the client on the context.
func (i *Issuer) Client() *http.Client { return i.srv.Client() }

// LogoutCalls is how many times the browser has been sent to the end_session_endpoint.
func (i *Issuer) LogoutCalls() int { return int(i.logouts.Load()) }

// Config is what the dropshelf config would carry for this issuer.
func (i *Issuer) Config() config.OIDCConfig {
	return config.OIDCConfig{Issuer: i.srv.URL, ClientID: ClientID, ClientSecret: ClientSecret,
		Scopes: []string{"openid", "profile", "email"}, RequireVerifiedEmail: true}
}

func (i *Issuer) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"issuer":                                i.srv.URL,
		"authorization_endpoint":                i.srv.URL + "/authorize",
		"token_endpoint":                        i.srv.URL + "/token",
		"jwks_uri":                              i.srv.URL + "/jwks",
		"end_session_endpoint":                  i.srv.URL + "/logout",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (i *Issuer) jwks(w http.ResponseWriter, _ *http.Request) {
	pub := i.key.Public().(*rsa.PublicKey)
	writeJSON(w, map[string]any{"keys": []map[string]any{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": keyID,
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

// authorize is the user's consent screen, collapsed to an immediate redirect.
func (i *Issuer) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("client_id") != ClientID {
		http.Error(w, "bad client or redirect_uri", http.StatusBadRequest)
		return
	}
	out := redirect.Query()
	out.Set("state", q.Get("state"))
	if i.Deny {
		out.Set("error", "access_denied")
		out.Set("error_description", "the user said no")
	} else {
		code := randomString()
		i.mu.Lock()
		i.codes[code] = pending{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri")}
		i.mu.Unlock()
		out.Set("code", code)
	}
	redirect.RawQuery = out.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

// token exchanges the code, checking the client secret (basic or post), the redirect URI and the PKCE
// verifier. Codes are single use: redeeming one deletes it.
func (i *Issuer) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != ClientID || secret != ClientSecret {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}
	i.mu.Lock()
	p, found := i.codes[r.PostForm.Get("code")]
	delete(i.codes, r.PostForm.Get("code"))
	i.mu.Unlock()
	if !found || r.PostForm.Get("grant_type") != "authorization_code" {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	if r.PostForm.Get("redirect_uri") != p.redirectURI {
		http.Error(w, `{"error":"invalid_grant","error_description":"redirect_uri"}`, http.StatusBadRequest)
		return
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
		http.Error(w, `{"error":"invalid_grant","error_description":"pkce"}`, http.StatusBadRequest)
		return
	}
	now := time.Now()
	claims := map[string]any{"iss": i.srv.URL, "sub": i.Sub, "aud": ClientID, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "nonce": p.nonce}
	for k, v := range i.Claims {
		claims[k] = v
	}
	idToken, err := i.sign(claims)
	if err != nil {
		// A fixture the issuer cannot serialize is a bug in the test, and it has to look like one. If
		// the error were dropped the issuer would mint a validly signed token with an empty payload,
		// and every assertion that a login is rejected would pass because the payload was empty rather
		// than because the code under test verified anything. t.Errorf is safe from the server's own
		// goroutine and fails the test; the 500 keeps the flow from continuing on a lie.
		i.t.Errorf("authtest: cannot sign the id token for this fixture: %v", err)
		http.Error(w, `{"error":"server_error","error_description":"authtest: id token"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"access_token": randomString(), "token_type": "Bearer", "expires_in": 3600, "id_token": idToken})
}

// sign produces a compact RS256 JWT. The claims include whatever the test put in Claims, so the
// serialization can genuinely fail and the error is returned rather than swallowed: a token signed
// over an empty payload would be worse than no token at all.
func (i *Issuer) sign(claims map[string]any) (string, error) {
	hdr, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": keyID})
	if err != nil {
		return "", fmt.Errorf("marshal header: %w", err)
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal claims: %w", err)
	}
	signing := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(body)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, i.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("rs256 sign: %w", err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func randomString() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		panic(fmt.Sprintf("authtest: encode: %v", err))
	}
}
