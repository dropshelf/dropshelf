package api

import (
	"errors"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/admin"
)

// Which servers a drop's calls sign its visitor in to, and whether the visitor asking is connected
// to each. Every call runs on the visitor's own connection, so this is what the visitor needs to
// load the drop's data. It is read on the dashboard's host only.

func init() {
	RegisterRoutes(
		Route{Method: "GET", Path: "/api/v1/drops/{slug}/access", OperationID: "getDropAccess", Handler: func(d Deps) http.HandlerFunc { return (&handlers{Deps: d}).getDropAccess }},
	)
}

// DropAccessRepr is the sources a drop's calls sign the caller in to.
type DropAccessRepr struct {
	Sources []DropAccessSourceRepr `json:"sources"`
}

// DropAccessSourceRepr is one source a drop's calls sign each visitor in to.
type DropAccessSourceRepr struct {
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
}

func (h *handlers) getDropAccess(w http.ResponseWriter, r *http.Request) {
	if !h.connectorsOn(w, r) {
		return
	}
	drop, ok := h.dropFor(w, r)
	if !ok {
		return
	}
	sources, err := h.Admin.DropSources(r.Context(), principal(r), drop)
	if errors.Is(err, admin.ErrNoSignIn) {
		WriteProblem(w, r, http.StatusNotFound, "No connections to make", "None of this drop's calls signs its visitor in to a server.")
		return
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := DropAccessRepr{Sources: make([]DropAccessSourceRepr, len(sources))}
	for i, s := range sources {
		out.Sources[i] = DropAccessSourceRepr{Name: s.Name, Connected: s.Connected}
	}
	writeJSON(w, http.StatusOK, out)
}
