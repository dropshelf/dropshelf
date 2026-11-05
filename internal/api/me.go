package api

import (
	"errors"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

// me renders the caller, bio and uploaded picture included, with the limits that apply to them. The
// admin flag comes from the principal, which is what every authorisation decision this request
// could still make is based on.
func (h *handlers) me(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	u, err := h.Store.Users().Get(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	m, err := limits.ForMember(r.Context(), h.Store, p.UserID,
		limits.Member{MaxDrops: h.Instance.Limits.MaxDropsPerUser, MaxLiveBytes: h.Instance.Limits.MaxLiveBytesPerUser})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	agent := MeAgentRepr{HasReadComments: u.AgentReadCommentsAt != nil}
	g, err := h.Store.OAuthGrants().NewestLive(r.Context(), p.UserID, h.Now())
	switch {
	case err == nil:
		agent.Connected = true
		if g.ClientName != "" {
			agent.ClientName = &g.ClientName
		}
	case !errors.Is(err, store.ErrNotFound):
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, MeRepr{UserRepr: userRepr(u, p.Admin), Limits: meLimits(m, p.Admin), Agent: agent})
}

// meLimits is the member's effective limits as package limits answers them; null for unlimited, which
// is a zero (the way the configuration keys read) or an admin.
func meLimits(m limits.Member, admin bool) MeLimitsRepr {
	if admin {
		return MeLimitsRepr{}
	}
	var out MeLimitsRepr
	if m.MaxDrops > 0 {
		out.MaxDrops = &m.MaxDrops
	}
	if m.MaxLiveBytes > 0 {
		out.MaxLiveBytes = &m.MaxLiveBytes
	}
	return out
}
