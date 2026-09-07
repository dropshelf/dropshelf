package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// pollInterval is how often a waiting request re-reads the deploy row. It is a poll rather than a
// notification because a deploy may be running on another replica, whose completion this process
// never observes except in the row.
const pollInterval = 250 * time.Millisecond

// writeGrace is added to the write deadline of a waiting request so the response has time to leave
// after the wait is over.
const writeGrace = 10 * time.Second

// getDeploy returns the deploy, long-polling with ?wait= until it is terminal or the wait elapses.
// Three things bound the wait: the caller's own value, LongPollMax, and the client hanging up. A
// client that asks for more than LongPollMax gets LongPollMax and a non-terminal deploy, not an
// error, so a slow deploy is a matter of polling again rather than of the request failing.
func (h *handlers) getDeploy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var wait time.Duration
	if ws := r.URL.Query().Get("wait"); ws != "" {
		d, err := time.ParseDuration(ws)
		if err != nil || d < 0 {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid wait", "wait must be a duration such as 30s")
			return
		}
		if d > h.LongPollMax {
			d = h.LongPollMax
		}
		wait = d
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(wait + writeGrace))
	deadline := time.Now().Add(wait)
	for {
		d, err := h.Store.Deploys().Get(r.Context(), id)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		terminal := d.Status != store.DeployPending
		if terminal || time.Now().After(deadline) {
			repr := deployRepr(d)
			if d.Status == store.DeployLive || d.Status == store.DeploySuperseded {
				site, err := h.Store.Sites().Get(r.Context(), d.SiteID)
				switch {
				case err == nil:
					s := newReprBuilder(h.Store, h.SiteURL).site(r.Context(), site)
					repr.Site = &s
				case !errors.Is(err, store.ErrNotFound):
					// A store that cannot answer is a fault, not "this deploy has no site". Omitting the
					// field under a 200 would tell the CLI a deploy went live with nowhere to visit.
					writeErr(w, r, err)
					return
				}
			}
			writeJSON(w, http.StatusOK, repr)
			return
		}
		select {
		case <-r.Context().Done():
			// The client is gone. Returning frees the connection, the goroutine and the polling.
			return
		case <-h.Draining:
			// The process is draining. Answer now with the current state so the connection closes
			// inside the listener's drain window; the client polls again against the next replica.
			// A nil channel never fires, so wiring that leaves it unset polls as before.
			writeJSON(w, http.StatusOK, deployRepr(d))
			return
		case <-time.After(pollInterval):
		}
	}
}
