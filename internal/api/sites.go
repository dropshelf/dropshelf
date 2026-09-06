package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/dropshelf/dropshelf/internal/store"
)

// maxLimit is the largest page a client may ask for, matching the store's own clamp.
const maxLimit = 200

// slugAvailability answers the dashboard's name check. It is a 200 either way: an unavailable name
// is an answer, not an error.
func (h *handlers) slugAvailability(w http.ResponseWriter, r *http.Request) {
	s := r.PathValue("slug")
	if reason := h.Slugs.Reason(s); reason != "" {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": reason})
		return
	}
	_, err := h.Store.Sites().GetBySlug(r.Context(), s)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": "taken"})
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusOK, map[string]any{"available": true})
	default:
		writeErr(w, r, err)
	}
}

func (h *handlers) listSites(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	q := r.URL.Query()
	opts := store.ListOptions{Cursor: q.Get("cursor"), Query: q.Get("q")}
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > maxLimit {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid limit", "limit must be between 1 and "+strconv.Itoa(maxLimit))
			return
		}
		opts.Limit = n
	}
	var page store.Page[store.Site]
	var err error
	if q.Get("all") == "true" {
		if !p.Admin {
			WriteProblem(w, r, http.StatusForbidden, "Forbidden", "Only admins may list all sites.")
			return
		}
		page, err = h.Store.Sites().ListAll(r.Context(), opts)
	} else {
		page, err = h.Store.Sites().ListByOwner(r.Context(), p.UserID, opts)
	}
	if err != nil {
		// A cursor the store did not issue arrives as store.ErrInvalidCursor, which MapError turns
		// into a 400. Everything else here is a genuine store failure and stays a 500.
		writeErr(w, r, err)
		return
	}
	b := newReprBuilder(h.Store, h.SiteURL)
	out := PageRepr[SiteRepr]{Items: make([]SiteRepr, 0, len(page.Items)), NextCursor: page.NextCursor}
	for i := range page.Items {
		out.Items = append(out.Items, b.site(r.Context(), &page.Items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// getSite reads one site's metadata. Any authenticated user may, which is the organisation trust
// model of spec section 10.
func (h *handlers) getSite(w http.ResponseWriter, r *http.Request) {
	site, err := h.Store.Sites().GetBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newReprBuilder(h.Store, h.SiteURL).site(r.Context(), site))
}

// The write paths arrive in task 24. They are mounted now so the router is complete and the routes
// answer something honest in the meantime.

func (h *handlers) createSite(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, http.StatusNotImplemented, "Not implemented", "This route is not available yet.")
}

func (h *handlers) patchSite(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, http.StatusNotImplemented, "Not implemented", "This route is not available yet.")
}

func (h *handlers) deleteSite(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, http.StatusNotImplemented, "Not implemented", "This route is not available yet.")
}

func (h *handlers) redeploy(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, http.StatusNotImplemented, "Not implemented", "This route is not available yet.")
}

func (h *handlers) getDeploy(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, http.StatusNotImplemented, "Not implemented", "This route is not available yet.")
}
