package api

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type AdminUserRepr struct {
	ID          string     `json:"id"`
	Email       string     `json:"email"`
	Name        string     `json:"name"`
	Admin       bool       `json:"admin"`
	DisabledAt  *time.Time `json:"disabledAt"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt time.Time  `json:"lastLoginAt"`
}

// patchUser disables or re-enables a user (spec 10). Disabling is what makes a departed person's
// sessions and tokens stop working: the session authenticator re-reads the row, and OnUserChange drops
// its cached copy so the change is immediate on this replica.
func (h *handlers) patchUser(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if !p.Admin {
		WriteProblem(w, r, http.StatusForbidden, "Forbidden", "Only admins may change users.")
		return
	}
	var body struct {
		Disabled *bool `json:"disabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.Disabled == nil {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected {"disabled": true | false}.`)
		return
	}
	id := r.PathValue("id")
	if *body.Disabled && id == p.UserID {
		// The last admin locking themselves out has no way back in; refuse rather than explain later.
		WriteProblem(w, r, http.StatusBadRequest, "Cannot disable yourself", "Ask another admin to disable your account.")
		return
	}
	u, err := h.Store.Users().Get(r.Context(), id)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// The event is decided before the row changes: a body that asks for the state the user is
	// already in is still written, and still answered, but is not an event.
	event := ""
	switch {
	case *body.Disabled && u.DisabledAt == nil:
		now := h.Now()
		u.DisabledAt = &now
		event = "user.disable"
	case !*body.Disabled:
		if u.DisabledAt != nil {
			event = "user.enable"
		}
		u.DisabledAt = nil
	}
	// SetDisabled, not Update: this endpoint owns disabled_at alone. The profile fields in u are only
	// as fresh as the Get above, and a login committing in between recomputes is_admin and the email
	// from the identity provider; a whole-row write would carry this handler's stale copies back and
	// undo that. It also cuts the other direction, which is the one that matters: the login's own
	// write no longer carries a stale disabled_at, so the disable below cannot be reverted.
	if err := h.Store.Users().SetDisabled(r.Context(), u.ID, u.DisabledAt); err != nil {
		writeErr(w, r, err)
		return
	}
	// The row is committed before the cache is told. The session cache's generation guard assumes it:
	// invalidating first would let a read already in flight seed the cache with the old row.
	if h.OnUserChange != nil {
		h.OnUserChange(u.ID)
	}
	if event != "" {
		h.event(r, event, "user", u.ID, map[string]any{"email": u.Email})
	}
	writeJSON(w, http.StatusOK, AdminUserRepr{ID: u.ID, Email: u.Email, Name: u.Name, Admin: u.IsAdmin, DisabledAt: u.DisabledAt,
		CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt})
}
