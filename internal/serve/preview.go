package serve

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// previewPrefix is the reserved path the preview lives under. Uploads may not contain _dropshelf/,
// so nothing a site holds can shadow it, and Resolve never serves a path under it either.
const previewPrefix = "/_dropshelf/preview/"

// previewTTL is how long a preview cookie lasts. Long enough to look around, short enough that a
// manager who forgets it is back on the live version within the hour.
const previewTTL = time.Hour

// PreviewCookieName follows auth.CookieName's rule: __Host- prefixed over https, so no sibling host
// can plant it (a browser refuses a __Host- cookie carrying a Domain), and bare over plain http,
// where browsers refuse prefixed cookies altogether.
func PreviewCookieName(secure bool) string {
	if secure {
		return "__Host-dropshelf_preview"
	}
	return "dropshelf_preview"
}

func (h *Handler) previewCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: PreviewCookieName(h.cfg.Secure), Value: value, Path: "/", HttpOnly: true,
		Secure: h.cfg.Secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge}
}

// isPreviewPath reports whether the request is one of the two preview paths.
func isPreviewPath(p string) bool { return strings.HasPrefix(p, previewPrefix) }

// preview handles the two reserved paths (design 2026-09-14 section 6.4). Both are managers only:
// anyone else is told what an unknown address is told, and learns nothing about the deploy id they
// tried. off clears the cookie; a deploy id sets it when the deploy is this site's and still has its
// objects. Both redirect to the site root, where the cookie takes effect.
func (h *Handler) preview(w http.ResponseWriter, r *http.Request, userID, slug string, site *store.Site) {
	manager, err := h.access.CanManage(r.Context(), userID, site)
	if err != nil {
		h.log.Error("preview access could not be decided", "slug", slug, "user", userID, "error", err)
		h.unavailable(w)
		return
	}
	if !manager {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return
	}
	target := strings.TrimPrefix(r.URL.Path, previewPrefix)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if target == "off" {
		http.SetCookie(w, h.previewCookie("", -1))
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	dep, ok, err := h.previewable(r.Context(), site, target)
	if err != nil {
		h.log.Error("preview deploy could not be read", "slug", slug, "deploy", target, "error", err)
		h.unavailable(w)
		return
	}
	if !ok {
		h.notFoundPage(w, NotFoundData{Slug: slug, Reason: "unknown", DashboardURL: h.cfg.DashboardURL})
		return
	}
	http.SetCookie(w, h.previewCookie(dep.ID, int(previewTTL/time.Second)))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// previewable reads a deploy and says whether this site may show it: it is this site's, it finished
// (live, ready or superseded) and its objects are still there. A deploy that is missing is not an
// error, it is a no.
func (h *Handler) previewable(ctx context.Context, site *store.Site, id string) (*store.Deploy, bool, error) {
	dep, err := h.rows.Deploy(ctx, id)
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
	if dep.SiteID != site.ID || dep.PurgedAt != nil {
		return nil, false, nil
	}
	switch dep.Status {
	case store.DeployLive, store.DeployReady, store.DeploySuperseded:
		return dep, true, nil
	}
	return nil, false, nil
}

// previewedDeploy is the deploy a request's preview cookie names, when it may be served to this
// visitor: a manager, this site's deploy, objects present. Anything else answers "", and the cookie
// is cleared in the response so an inert cookie does not cost a deploy read on every request.
func (h *Handler) previewedDeploy(w http.ResponseWriter, r *http.Request, userID string, site *store.Site) (string, error) {
	ck, err := r.Cookie(PreviewCookieName(h.cfg.Secure))
	if err != nil || ck.Value == "" {
		return "", nil
	}
	manager, err := h.access.CanManage(r.Context(), userID, site)
	if err != nil {
		return "", err
	}
	if manager {
		dep, ok, err := h.previewable(r.Context(), site, ck.Value)
		if err != nil {
			return "", err
		}
		if ok {
			return dep.ID, nil
		}
	}
	http.SetCookie(w, h.previewCookie("", -1))
	return "", nil
}
