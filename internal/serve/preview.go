package serve

import (
	"context"
	"errors"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/store"
)

// previewable reads a deploy and says whether this drop may show it: it is this drop's, it finished
// (live, ready or superseded) and its objects are still there. A deploy that is missing is not an
// error, it is a no.
func (h *Handler) previewable(ctx context.Context, drop *store.Drop, version int) (*store.Deploy, bool, error) {
	dep, err := h.rows.DeployByVersion(ctx, drop.ID, version)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if dep == nil {
		// A nil deploy with a nil error breaks DropReader's contract, and reading a drop id off the nil
		// would panic. It is the fault the caller answers 503 to, like errNoPrincipal in handler.go.
		return nil, false, errors.New("serve: deploy reader answered with no deploy and no error")
	}
	// The lookup is already scoped to this drop, so this can no longer fail. It stays because it is
	// the rule, stated where a reader looks for it, and it costs nothing.
	if dep.DropID != drop.ID || dep.PurgedAt != nil {
		return nil, false, nil
	}
	switch dep.Status {
	case store.DeployLive, store.DeployReady, store.DeploySuperseded:
		return dep, true, nil
	}
	return nil, false, nil
}

// hostPreview is the deploy a request's host names, when it may be served to this visitor: an
// editor, this drop's deploy, objects present. It answers (0-version, true) for a drop's own
// address, which is the ordinary case and the reason that address can only ever serve the live
// version.
//
// The second result is whether serving should go on. A refusal is written here and answers false,
// because a version's address is guessable and the refusals have to stay indistinguishable from an
// address that names nothing: a non-editor, and an editor naming a version this drop has never had
// or whose objects are gone, all get the unknown-address page, so none of them learns which versions
// exist.
func (h *Handler) hostPreview(w http.ResponseWriter, r *http.Request, userID, slug string, drop *store.Drop) (string, bool) {
	version := PreviewVersionFromContext(r.Context())
	if version == 0 {
		return "", true
	}
	editor, err := h.access.CanEdit(r.Context(), userID, drop)
	if err != nil {
		h.log.Error("preview access could not be decided", "slug", slug, "user", userID, "error", err)
		h.unavailable(w)
		return "", false
	}
	if !editor {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return "", false
	}
	dep, ok, err := h.previewable(r.Context(), drop, version)
	if err != nil {
		h.log.Error("preview deploy could not be read", "slug", slug, "version", version, "error", err)
		h.unavailable(w)
		return "", false
	}
	if !ok {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return "", false
	}
	return dep.ID, true
}
