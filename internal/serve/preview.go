package serve

import (
	"context"
	"errors"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/store"
)

// previewable reads a deploy and says whether this site may show it: it is this site's, it finished
// (live, ready or superseded) and its objects are still there. A deploy that is missing is not an
// error, it is a no.
func (h *Handler) previewable(ctx context.Context, site *store.Site, version int) (*store.Deploy, bool, error) {
	dep, err := h.rows.DeployByVersion(ctx, site.ID, version)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if dep == nil {
		// A nil deploy with a nil error breaks SiteReader's contract, and reading a site id off the nil
		// would panic. It is the fault the caller answers 503 to, like errNoPrincipal in handler.go.
		return nil, false, errors.New("serve: deploy reader answered with no deploy and no error")
	}
	// The lookup is already scoped to this site, so this can no longer fail. It stays because it is
	// the rule, stated where a reader looks for it, and it costs nothing.
	if dep.SiteID != site.ID || dep.PurgedAt != nil {
		return nil, false, nil
	}
	switch dep.Status {
	case store.DeployLive, store.DeployReady, store.DeploySuperseded:
		return dep, true, nil
	}
	return nil, false, nil
}

// hostPreview is the deploy a request's host names, when it may be served to this visitor: a
// manager, this site's deploy, objects present. It answers (0-version, true) for a site's own
// address, which is the ordinary case and the reason that address can only ever serve the live
// version.
//
// The second result is whether serving should go on. A refusal is written here and answers false,
// because a version's address is guessable and the refusals have to stay indistinguishable from an
// address that names nothing: a non-manager, and a manager naming a version this site has never had
// or whose objects are gone, all get the unknown-address page, so none of them learns which versions
// exist.
func (h *Handler) hostPreview(w http.ResponseWriter, r *http.Request, userID, slug string, site *store.Site) (string, bool) {
	version := PreviewVersionFromContext(r.Context())
	if version == 0 {
		return "", true
	}
	manager, err := h.access.CanManage(r.Context(), userID, site)
	if err != nil {
		h.log.Error("preview access could not be decided", "slug", slug, "user", userID, "error", err)
		h.unavailable(w)
		return "", false
	}
	if !manager {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return "", false
	}
	dep, ok, err := h.previewable(r.Context(), site, version)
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
