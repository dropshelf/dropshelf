package api

import "net/http"

// me renders the caller. The admin flag comes from the principal, which is what every authorisation
// decision this request could still make is based on.
func (h *handlers) me(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	u, err := h.Store.Users().Get(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, UserRepr{ID: u.ID, Email: u.Email, Name: u.Name, Picture: u.Picture, Admin: p.Admin})
}
