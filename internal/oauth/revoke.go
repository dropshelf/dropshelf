package oauth

import (
	"errors"
	"mime"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// revokeToken is RFC 7009 token revocation: the grant behind a refresh token or an access token
// ends, with every access token it issued. The answer is 200 whether or not the token was known,
// so it says nothing about which tokens exist (RFC 7009 section 2.2). The CLI's logout calls it.
func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) {
	const ep = "revoke"
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/x-www-form-urlencoded" {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_request", "the body must be application/x-www-form-urlencoded")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_request", "the body could not be read")
		return
	}
	presented := r.PostForm.Get("token")
	if presented == "" {
		s.tokenFail(w, ep, http.StatusBadRequest, "invalid_request", "token is required")
		return
	}
	hash := auth.HashToken(presented)
	ctx := r.Context()
	var grantID string
	if g, _, err := s.cfg.Store.OAuthGrants().GetByRefreshHash(ctx, hash); err == nil {
		grantID = g.ID
	} else if !errors.Is(err, store.ErrNotFound) {
		s.unavailable(w, ep, "find grant", err)
		return
	}
	if grantID == "" {
		if t, err := s.cfg.Store.Tokens().GetByHash(ctx, hash); err == nil && t.GrantID != nil {
			grantID = *t.GrantID
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.unavailable(w, ep, "find token", err)
			return
		}
	}
	if grantID != "" {
		g, err := s.cfg.Store.OAuthGrants().Get(ctx, grantID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.unavailable(w, ep, "read grant", err)
			return
		}
		if err == nil {
			// The delete must land before the answer says it did: a CLI that is told 200 throws its
			// credentials away (RFC 7009 section 2.2.1 has the client retry a 503).
			if err := s.cfg.Store.OAuthGrants().Delete(ctx, g.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				s.unavailable(w, ep, "revoke grant", err)
				return
			}
			s.event(r, "oauth.grant.revoke", g.UserID, g.ID, map[string]any{"client": g.ClientName, "reason": "revoked", "kind": g.Kind})
		}
	}
	s.metrics.OAuthRequest(ep, "ok")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// unavailable answers a revocation the store could not complete: 503, which tells the client to
// retry (RFC 7009 section 2.2.1).
func (s *Server) unavailable(w http.ResponseWriter, ep, what string, err error) {
	s.cfg.Log.Error("oauth revoke: "+what, "error", err)
	w.Header().Set("Retry-After", "5")
	s.tokenFail(w, ep, http.StatusServiceUnavailable, "temporarily_unavailable", "the token could not be revoked; try again")
}
