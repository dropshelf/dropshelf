// Package oauth is the authorization server MCP clients sign in through (design 2026-10-03). It is
// deliberately narrow: public native clients only, identified by a Client ID Metadata Document from
// an operator allowlist, the authorization code grant with S256 PKCE, and the refresh token grant.
//
// It stores almost nothing. The consent form's request and the authorization code are sealed with
// the session codec; the access token it issues is an ordinary personal access token row carrying a
// grant id, so everything that authenticates a token today authenticates this one unchanged; and
// one table, oauth_grants, holds the refresh tokens.
package oauth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

const (
	// RefreshTokenPrefix marks every refresh token, as auth.TokenPrefix marks access tokens, so a
	// secret scanner can tell the two apart.
	RefreshTokenPrefix = "odr_"

	requestTTL = 10 * time.Minute // the consent form, from render to approval
	codeTTL    = 60 * time.Second // the authorization code, from approval to exchange
	// raceWindow is how long after a rotation the previous refresh token is still answered with the
	// current one, for a client refreshing from several processes at once (design section 5.6).
	raceWindow = 30 * time.Second
	// supersededTTL is how long an access token outlives the refresh that replaced it, so a request
	// already on its way with it still lands.
	supersededTTL = 60 * time.Second
	maxFormBytes  = 16 << 10
)

// Metrics is the two counters this package reports. A nil Metrics in Config counts nothing.
type Metrics interface {
	OAuthRequest(endpoint, outcome string)
	OAuthClientFetch(outcome string)
}

type noMetrics struct{}

func (noMetrics) OAuthRequest(string, string) {}
func (noMetrics) OAuthClientFetch(string)     {}

func orNoMetrics(m Metrics) Metrics {
	if m == nil {
		return noMetrics{}
	}
	return m
}

// Config is what the wiring hands New.
type Config struct {
	PublicBaseURL string
	Store         store.Store
	Codec         *auth.Codec
	// Sessions authenticates the dashboard's session cookie, and nothing else: a bearer token never
	// approves a sign-in.
	Sessions       auth.Authenticator
	Clients        *Clients
	AccessTokenTTL time.Duration
	IdleTTL        time.Duration
	MaxTTL         time.Duration // tokens.maxTTL: no sign-in outlives the longest token a member could make
	Now            func() time.Time
	Log            *slog.Logger
	Metrics        Metrics
}

// Server serves the four routes of design section 6.
type Server struct {
	cfg      Config
	issuer   string // the public base URL, which is also the issuer identifier
	resource string // the canonical MCP endpoint, the only resource this server issues tokens for
	metadata []byte
	metrics  Metrics
}

// New builds the server. It fails only if the metadata document cannot be encoded.
func New(cfg Config) (*Server, error) {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	base := strings.TrimSuffix(cfg.PublicBaseURL, "/")
	meta, err := metadataDocument(base)
	if err != nil {
		return nil, err
	}
	return &Server{cfg: cfg, issuer: base, resource: base + "/mcp", metadata: meta, metrics: orNoMetrics(cfg.Metrics)}, nil
}

// Routes mounts the authorization server on the control-plane mux.
func (s *Server) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+MetadataPath, s.serveMetadata)
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/authorize", s.consent)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /oauth/revoke", s.revokeToken)
	mux.HandleFunc("GET "+CLIClientPath, s.serveCLIClient)
}

// Issuer is the authorization server's identifier, for the protected-resource metadata.
func (s *Server) Issuer() string { return s.issuer }

// resourceMatches reports whether a resource parameter names this instance's MCP endpoint. Both
// clients send the URL the member configured (design section 4), so scheme and host are compared
// without case and one trailing slash is forgiven.
func (s *Server) resourceMatches(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false
	}
	want, _ := url.Parse(s.resource)
	return strings.EqualFold(u.Scheme, want.Scheme) && strings.EqualFold(u.Host, want.Host) &&
		strings.TrimSuffix(u.Path, "/") == want.Path
}

// newRefreshToken mints a refresh token: the prefix and 32 random bytes.
func newRefreshToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return RefreshTokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// event writes one audit line for a change to a sign-in.
func (s *Server) event(r *http.Request, name, userID, grantID string, details map[string]any) {
	obs.LogEvent(s.cfg.Log, obs.Event{Name: name, ActorKind: obs.ActorUser, ActorID: userID, Source: obs.SourceMCP,
		TargetKind: "oauth_grant", Target: grantID, RequestID: obs.RequestIDFrom(r.Context()), UserAgent: r.UserAgent(), Details: details})
}

// pageHeaders are what every HTML page here sends: never cached, never framed, never sniffed, and no
// Referer to another origin.
//
// Two values here are load-bearing for the consent form, and both broke it once. The referrer policy
// is same-origin and not no-referrer, because a page under no-referrer submits its forms with
// Origin: null (Fetch, "append a request Origin header"), which the Origin check refuses. And the
// policy has no form-action: browsers apply form-action to the redirect that follows a submission,
// and the approval's redirect goes to the client's loopback port, which no fixed list can name.
func pageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "same-origin")
}

// userUsable is the one statement of who may hold a sign-in: a member whose row exists and who is
// not disabled. errUnusable means no; any other error is the store failing to answer.
func (s *Server) userUsable(r *http.Request, userID string) error {
	u, err := s.cfg.Store.Users().Get(r.Context(), userID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && u.DisabledAt != nil) {
		return errUnusable
	}
	return err
}

var errUnusable = errors.New("oauth: the member is gone or disabled")
