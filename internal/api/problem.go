// Package api is the REST API under /api/v1 (spec section 10).
package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Two other places write a problem+json body by hand: obs.Recover's 500 and the router's unknown-host
// 404. Both sit below this package in the import graph, internal/api imports internal/obs and the
// router mounts this handler, so neither can call WriteProblem without a cycle. The duplication is
// deliberate: three small copies of a five-field struct are cheaper than a package that exists only
// to hold it.

// Problem is an RFC 9457 body.
type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

// WriteProblem writes a problem+json response. Callers pass a detail that is safe to show a client:
// no host path, no SQL, no driver name.
func WriteProblem(w http.ResponseWriter, r *http.Request, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	// The status is already on the wire, so a write that fails here cannot be answered, only
	// reported, and this signature has nowhere to report it: every caller is a handler that has
	// finished. The encoding itself cannot fail, because Problem is four strings and an int.
	_ = json.NewEncoder(w).Encode(Problem{Type: "about:blank", Title: title, Status: status, Detail: detail, Instance: r.URL.Path})
}

// MapError converts domain errors to HTTP status, title and detail. Every detail here is either a
// constant or the text of a validation sentinel, so nothing internal reaches the client. Anything
// unrecognised is a server fault and says only that.
func MapError(err error) (int, string, string) {
	var ve *deploy.ValidationError
	switch {
	// A rejected archive is the client's mistake, so it is matched first and its own message, which
	// names the offending entry, is what the client gets.
	case errors.As(err, &ve):
		return http.StatusUnprocessableEntity, "Zip rejected", ve.Msg
	case errors.Is(err, deploy.ErrTooLarge):
		return http.StatusRequestEntityTooLarge, "Zip too large", err.Error()
	case errors.Is(err, deploy.ErrBusy):
		return http.StatusServiceUnavailable, "Too many deploys in flight", "Retry shortly."
	// A replica that is draining is also a 503 with a Retry-After, and for the same reason: the
	// client's move is to retry, which behind more than one replica lands on one that is staying.
	case errors.Is(err, deploy.ErrDraining):
		return http.StatusServiceUnavailable, "Server is shutting down", "This replica is draining. Retry."
	case errors.Is(err, deploy.ErrSlugTaken):
		return http.StatusConflict, "Slug taken", "Another live site uses this name."
	case errors.Is(err, deploy.ErrPending):
		return http.StatusConflict, "Deploy in progress", "Wait for the current deploy to finish."
	case errors.Is(err, deploy.ErrSiteLimit):
		return http.StatusForbidden, "Site limit reached", "Delete a site before creating another."
	case errors.Is(err, deploy.ErrForbidden):
		return http.StatusForbidden, "Forbidden", "Only the owner or an admin may do this."
	case errors.Is(err, slug.ErrReserved):
		return http.StatusConflict, "Slug reserved", slug.ErrReserved.Error()
	case errors.Is(err, slug.ErrInvalid):
		return http.StatusBadRequest, "Invalid slug", slug.ErrInvalid.Error()
	case errors.Is(err, retention.ErrInvalid):
		return http.StatusBadRequest, "Invalid retention", err.Error()
	// A cursor this store did not issue is caller error. Without this case a client's mangled
	// cursor= would fall through to the 500 below.
	case errors.Is(err, store.ErrInvalidCursor):
		return http.StatusBadRequest, "Invalid cursor", "The cursor is not one this API issued."
	case errors.Is(err, deploy.ErrInvalidVisibility):
		return http.StatusBadRequest, "Invalid visibility", err.Error()
	// The four refusals a publish can meet. Three of them are 409s and each keeps its own title,
	// because "wait for the deploy to finish" and "that version is already live" are different moves
	// and a client told the wrong one waits for nothing.
	case errors.Is(err, deploy.ErrVersionGone):
		return http.StatusGone, "Version purged", err.Error()
	case errors.Is(err, deploy.ErrAlreadyLive):
		return http.StatusConflict, "Already live", err.Error()
	case errors.Is(err, deploy.ErrNotAVersion):
		return http.StatusConflict, "Not a version", err.Error()
	case errors.Is(err, deploy.ErrMoved):
		return http.StatusConflict, "Site changed", err.Error()
	// deploy.ErrSiteDeleted wraps store.ErrNotFound and lands here, which is the right answer: the
	// slug no longer names a site.
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "Not found", ""
	case errors.Is(err, store.ErrConflict):
		return http.StatusConflict, "Conflict", ""
	default:
		return http.StatusInternalServerError, "Internal error", ""
	}
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	status, title, detail := MapError(err)
	if status == http.StatusInternalServerError {
		detail = ""
	}
	WriteProblem(w, r, status, title, detail)
}

// writeJSON writes v as the body of a success response. The status is committed before v is
// encoded, so as in WriteProblem a failed write has nowhere to be reported. Every v that reaches
// here is a repr type built from plain fields, so the encoding cannot fail either; a future one
// holding a channel, a func or a NaN would need this to buffer first and answer 500 instead.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
