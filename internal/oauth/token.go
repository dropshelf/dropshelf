package oauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// tokenResponse is RFC 6749 section 5.1. No scope is returned because none is issued.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
}

// tokenError is RFC 6749 section 5.2.
type tokenError struct {
	Error       string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

// token is POST /oauth/token. It reads no cookie and is mounted outside the CSRF middleware: its
// callers are CLIs, which send no Origin.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/x-www-form-urlencoded" {
		s.tokenFail(w, "token", http.StatusBadRequest, "invalid_request", "the body must be application/x-www-form-urlencoded")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.tokenFail(w, "token", http.StatusBadRequest, "invalid_request", "the body could not be read")
		return
	}
	f := r.PostForm
	if !s.clientAllowed(f.Get("client_id")) {
		s.tokenFail(w, "token", http.StatusUnauthorized, "invalid_client", "client_id is not an allowed client")
		return
	}
	if res := f.Get("resource"); res != "" && !s.resourceAllowed(f.Get("client_id"), res) {
		s.tokenFail(w, "token", http.StatusBadRequest, "invalid_target", "this server issues tokens for "+s.resource+" only")
		return
	}
	switch f.Get("grant_type") {
	case "authorization_code":
		s.exchange(w, r)
	case "refresh_token":
		s.refresh(w, r)
	default:
		s.tokenFail(w, "token", http.StatusBadRequest, "unsupported_grant_type", "authorization_code and refresh_token are supported")
	}
}

// exchange is the authorization code grant (design section 5.6).
func (s *Server) exchange(w http.ResponseWriter, r *http.Request) {
	const ep = "token_code"
	f := r.PostForm
	var c authCode
	now := s.cfg.Now()
	if s.cfg.Codec.Open(auth.SealOAuthCode, f.Get("code"), &c) != nil || !now.Before(timeOf(c.Exp)) {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "the code is invalid or has expired")
		return
	}
	if f.Get("client_id") != c.ClientID || f.Get("redirect_uri") != c.RedirectURI {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "client_id or redirect_uri does not match the code")
		return
	}
	if !verifierMatches(f.Get("code_verifier"), c.Challenge) {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "code_verifier does not match the code_challenge")
		return
	}
	if err := s.userUsable(r, c.UserID); err != nil {
		s.storeOrGrantFail(w, ep, err)
		return
	}
	refresh, err := newRefreshToken()
	if err != nil {
		s.serverFail(w, ep, "mint refresh token", err)
		return
	}
	sealed, err := s.cfg.Codec.Seal(auth.SealOAuthRefresh, refresh)
	if err != nil {
		s.serverFail(w, ep, "seal refresh token", err)
		return
	}
	expires := now.Add(s.cfg.MaxTTL)
	g := &store.OAuthGrant{ID: c.JTI, UserID: c.UserID, ClientID: c.ClientID, ClientName: c.ClientName,
		RefreshHash: auth.HashToken(refresh), RefreshSealed: sealed, IdleExpiresAt: earlier(now.Add(s.cfg.IdleTTL), expires),
		ExpiresAt: expires, CreatedAt: now, Kind: store.GrantKindMCP}
	if c.ClientID == s.CLIClientID() {
		g.Kind = store.GrantKindCLI
	}
	access, tok, err := s.accessToken(g, now)
	if err != nil {
		s.serverFail(w, ep, "mint access token", err)
		return
	}
	// The code is spent in a record of its own that outlives the grant: were the grant's id the only
	// record, revoking the grant (a replay below, or the member in the dashboard) would make the code
	// exchangeable again for the rest of its lifetime. Spending it and creating the grant commit
	// together, so a second exchange racing this one waits on the code's row until this commits and
	// then finds the grant to revoke, rather than finding the code spent and nothing yet to revoke.
	err = s.cfg.Store.Tx(r.Context(), func(tx store.Store) error {
		if err := tx.OAuthGrants().ConsumeCode(r.Context(), c.JTI, timeOf(c.Exp)); err != nil {
			return err
		}
		return tx.OAuthGrants().Create(r.Context(), g, tok)
	})
	if errors.Is(err, store.ErrConflict) {
		s.replayed(w, r, ep, c)
		return
	}
	if err != nil {
		s.serverFail(w, ep, "create grant", err)
		return
	}
	s.event(r, "oauth.grant.create", c.UserID, g.ID, map[string]any{"client": c.ClientName, "client_id": c.ClientID})
	s.tokenOK(w, ep, access, tok, now, refresh)
}

// replayed answers a code that was exchanged before. OAuth 2.1 says to refuse it and to revoke what
// the first exchange issued, because one of the two holders stole it. The grant may already be gone,
// revoked by an earlier replay or by its member, which is no reason to answer differently.
func (s *Server) replayed(w http.ResponseWriter, r *http.Request, ep string, c authCode) {
	switch derr := s.cfg.Store.OAuthGrants().Delete(r.Context(), c.JTI); {
	case derr == nil:
		s.event(r, "oauth.grant.revoke", c.UserID, c.JTI, map[string]any{"client": c.ClientName, "reason": "replay"})
	case errors.Is(derr, store.ErrNotFound):
		// Revoked already, by an earlier replay or by its member: nothing to revoke and nothing to log
		// as a revocation.
	default:
		s.cfg.Log.Error("oauth: revoke the grant of a replayed code", "grant_id", c.JTI, "error", derr)
	}
	s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "the code has already been used")
}

// refresh is the refresh token grant (design section 5.6): rotate on every use, answer a racing
// process of the same client with the current token, and treat a superseded token presented after
// the race window as stolen.
func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	const ep = "token_refresh"
	f := r.PostForm
	presented := f.Get("refresh_token")
	if presented == "" {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}
	hash := auth.HashToken(presented)
	ctx := r.Context()
	g, previous, err := s.cfg.Store.OAuthGrants().GetByRefreshHash(ctx, hash)
	if err != nil {
		s.storeOrGrantFail(w, ep, err)
		return
	}
	now := s.cfg.Now()
	if f.Get("client_id") != g.ClientID {
		// Another client holding this client's refresh token got it from somewhere it should not.
		s.revoke(r, g, "client_mismatch")
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "the refresh token belongs to another client")
		return
	}
	if !now.Before(earlier(g.IdleExpiresAt, g.ExpiresAt)) {
		s.revoke(r, g, "expired")
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "this sign-in has expired; sign in again")
		return
	}
	if err := s.userUsable(r, g.UserID); err != nil {
		if errors.Is(err, errUnusable) {
			s.revoke(r, g, "disabled")
		}
		s.storeOrGrantFail(w, ep, err)
		return
	}
	if previous {
		if g.RotatedAt == nil || now.Sub(*g.RotatedAt) > raceWindow {
			s.revoke(r, g, "reuse")
			s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "the refresh token has already been used")
			return
		}
		s.answerRace(w, r, g, now)
		return
	}

	next, err := newRefreshToken()
	if err != nil {
		s.serverFail(w, ep, "mint refresh token", err)
		return
	}
	sealed, err := s.cfg.Codec.Seal(auth.SealOAuthRefresh, next)
	if err != nil {
		s.serverFail(w, ep, "seal refresh token", err)
		return
	}
	access, tok, err := s.accessToken(g, now)
	if err != nil {
		s.serverFail(w, ep, "mint access token", err)
		return
	}
	err = s.cfg.Store.OAuthGrants().Rotate(ctx, store.OAuthRotation{ID: g.ID, Expect: hash, NewHash: auth.HashToken(next), NewSealed: sealed,
		IdleExpiresAt: earlier(now.Add(s.cfg.IdleTTL), g.ExpiresAt), Now: now, SupersedeAt: now.Add(supersededTTL), Next: tok})
	if errors.Is(err, store.ErrConflict) {
		// Another process of this client rotated between the read and the swap. Its refresh token is
		// now the current one, and this request is answered with it, as any racer is.
		g, _, err = s.cfg.Store.OAuthGrants().GetByRefreshHash(ctx, hash)
		if err != nil {
			s.storeOrGrantFail(w, ep, err)
			return
		}
		s.answerRace(w, r, g, now)
		return
	}
	if err != nil {
		s.storeOrGrantFail(w, ep, err)
		return
	}
	s.tokenOK(w, ep, access, tok, now, next)
}

// answerRace is a refresh that presented the token the grant held a moment ago. The answer is a new
// access token and the grant's current refresh token, so every racing process ends up holding what
// the winner holds and nothing is revoked (design section 4.1 shows Codex doing this).
func (s *Server) answerRace(w http.ResponseWriter, r *http.Request, g *store.OAuthGrant, now time.Time) {
	const ep = "token_refresh"
	var current string
	if err := s.cfg.Codec.Open(auth.SealOAuthRefresh, g.RefreshSealed, &current); err != nil {
		// The session secrets were rotated past the key this was sealed with. The racer cannot be
		// given the current token, so it is told to start over; the winner is unaffected.
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "the refresh token has already been used")
		return
	}
	access, tok, err := s.accessToken(g, now)
	if err != nil {
		s.serverFail(w, ep, "mint access token", err)
		return
	}
	if err := s.cfg.Store.OAuthGrants().AddToken(r.Context(), g.ID, earlier(now.Add(s.cfg.IdleTTL), g.ExpiresAt), now, tok); err != nil {
		s.storeOrGrantFail(w, ep, err)
		return
	}
	s.cfg.Log.Info("oauth refresh race answered with the current refresh token", "grant_id", g.ID, "client", g.ClientName)
	s.tokenOK(w, ep, access, tok, now, current)
}

// accessToken mints an access token for g: a personal access token row named for the client,
// expiring after AccessTokenTTL or with the grant, whichever is first.
func (s *Server) accessToken(g *store.OAuthGrant, now time.Time) (string, *store.Token, error) {
	plain, hash, prefix, err := auth.NewToken()
	if err != nil {
		return "", nil, err
	}
	return plain, &store.Token{ID: ulid.Make().String(), UserID: g.UserID, Name: g.ClientName, TokenHash: hash, Prefix: prefix,
		ExpiresAt: earlier(now.Add(s.cfg.AccessTokenTTL), g.ExpiresAt), CreatedAt: now, GrantID: &g.ID}, nil
}

// revoke ends a sign-in the token endpoint has decided is no longer good.
func (s *Server) revoke(r *http.Request, g *store.OAuthGrant, reason string) {
	if err := s.cfg.Store.OAuthGrants().Delete(r.Context(), g.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.cfg.Log.Error("oauth: revoke grant", "grant_id", g.ID, "reason", reason, "error", err)
		return
	}
	s.event(r, "oauth.grant.revoke", g.UserID, g.ID, map[string]any{"client": g.ClientName, "reason": reason})
}

func (s *Server) tokenOK(w http.ResponseWriter, ep, access string, tok *store.Token, now time.Time, refresh string) {
	s.metrics.OAuthRequest(ep, "ok")
	writeTokenJSON(w, http.StatusOK, tokenResponse{AccessToken: access, TokenType: "Bearer",
		ExpiresIn: int64(tok.ExpiresAt.Sub(now) / time.Second), RefreshToken: refresh})
}

func (s *Server) tokenFail(w http.ResponseWriter, ep string, status int, code, desc string) {
	s.metrics.OAuthRequest(ep, code)
	writeTokenJSON(w, status, tokenError{Error: code, Description: desc})
}

// storeOrGrantFail answers a store result: a grant or member that is gone is invalid_grant, and
// anything else is the store failing, which is the server's fault and not the client's.
func (s *Server) storeOrGrantFail(w http.ResponseWriter, ep string, err error) {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errUnusable) {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_grant", "this sign-in is no longer valid; sign in again")
		return
	}
	s.serverFail(w, ep, "store", err)
}

func (s *Server) serverFail(w http.ResponseWriter, ep, what string, err error) {
	s.cfg.Log.Error("oauth token endpoint: "+what, "error", err)
	s.tokenFail(w, ep, http.StatusInternalServerError, "server_error", "the request could not be completed; try again")
}

func writeTokenJSON(w http.ResponseWriter, status int, v any) {
	body, _ := json.Marshal(v) // two flat structs of strings and an integer
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// verifierMatches is the S256 check of RFC 7636 section 4.6, with the verifier held to the 43 to 128
// unreserved characters section 4.1 allows.
func verifierMatches(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, c := range verifier {
		if !alnum(c) && !strings.ContainsRune("-._~", c) {
			return false
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
