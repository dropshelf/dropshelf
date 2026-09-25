package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// GrantRepr is one viewer of a restricted site. User is nil until the address has logged in.
type GrantRepr struct {
	Email   string     `json:"email"`
	User    *OwnerRepr `json:"user"`
	AddedAt time.Time  `json:"addedAt"`
}

func (b *reprBuilder) grant(ctx context.Context, g *store.Grant) GrantRepr {
	r := GrantRepr{Email: g.Email, AddedAt: g.AddedAt}
	if g.UserID != nil {
		u := b.owner(ctx, *g.UserID)
		r.User = &u
	}
	return r
}

func (h *handlers) listViewers(w http.ResponseWriter, r *http.Request) {
	site, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	grants, err := h.Store.Grants().ListBySite(r.Context(), site.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	b := h.repr(r)
	out := PageRepr[GrantRepr]{Items: make([]GrantRepr, 0, len(grants))}
	for i := range grants {
		out.Items = append(out.Items, b.grant(r.Context(), &grants[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// addViewer stores an address. It does not have to belong to anyone yet: the grant resolves at that
// person's first login (design 2026-09-14 section 5.2). The shape check is mail.ParseAddress, so a
// typo without an @ is refused here rather than stored as an invitation nobody can ever redeem.
func (h *handlers) addViewer(w http.ResponseWriter, r *http.Request) {
	site, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected {"email": "colleague@example.com"}.`)
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(body.Email))
	if err != nil || addr.Name != "" {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid email", "email must be a bare address such as colleague@example.com.")
		return
	}
	g := &store.Grant{SiteID: site.ID, Email: addr.Address, AddedBy: principal(r).UserID, AddedAt: h.Now()}
	if err := h.Store.Grants().Add(r.Context(), g); err != nil {
		writeErr(w, r, err)
		return
	}
	canonical := store.CanonicalEmail(addr.Address)
	h.event(r, "grant.add", "grant", canonical, map[string]any{"site": site.Slug})
	// Re-read for the answer: Add resolved the user id in the store and left g alone.
	grants, err := h.Store.Grants().ListBySite(r.Context(), site.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	b := h.repr(r)
	for i := range grants {
		if grants[i].Email == canonical {
			writeJSON(w, http.StatusCreated, b.grant(r.Context(), &grants[i]))
			return
		}
	}
	writeErr(w, r, store.ErrNotFound)
}

// removeViewer withdraws one address, and one only: Remove is keyed by site and email, so a caller
// cannot empty a site's list through this route.
func (h *handlers) removeViewer(w http.ResponseWriter, r *http.Request) {
	site, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	if err := h.Store.Grants().Remove(r.Context(), site.ID, r.PathValue("email")); err != nil {
		writeErr(w, r, err)
		return
	}
	// Canonical, as Remove matched it, so the add and the remove of one address name the same target.
	h.event(r, "grant.remove", "grant", store.CanonicalEmail(r.PathValue("email")), map[string]any{"site": site.Slug})
	w.WriteHeader(http.StatusNoContent)
}
