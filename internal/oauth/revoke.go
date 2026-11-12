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
		s.serverFail(w, ep, "find grant", err)
		return
	}
	if grantID == "" {
		if t, err := s.cfg.Store.Tokens().GetByHash(ctx, hash); err == nil && t.GrantID != nil {
			grantID = *t.GrantID
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.serverFail(w, ep, "find token", err)
			return
		}
	}
	if grantID != "" {
		if g, err := s.cfg.Store.OAuthGrants().Get(ctx, grantID); err == nil {
			s.revoke(r, g, "revoked")
		} else if !errors.Is(err, store.ErrNotFound) {
			s.serverFail(w, ep, "read grant", err)
			return
		}
	}
	s.metrics.OAuthRequest(ep, "ok")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}
