package api

import (
	"context"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/store"
)

// VersionRepr is one deploy as the versions table shows it: the deploy, who made it, whether its
// objects are gone, whether it is the live one, and where to preview it when it can be.
type VersionRepr struct {
	DeployRepr
	CreatedBy  OwnerRepr `json:"createdBy"`
	Purged     bool      `json:"purged"`
	Live       bool      `json:"live"`
	PreviewURL string    `json:"previewUrl,omitempty"`
}

// previewable reports whether a deploy has objects a manager can look at. A purged one has none,
// and neither does a pending or a failed one: pending has not finished writing them and failed had
// its own cleanup remove them.
func previewable(d *store.Deploy) bool {
	if d.PurgedAt != nil {
		return false
	}
	return d.Status == store.DeployLive || d.Status == store.DeployReady || d.Status == store.DeploySuperseded
}

func (b *reprBuilder) version(ctx context.Context, site *store.Site, d *store.Deploy) VersionRepr {
	v := VersionRepr{DeployRepr: *deployRepr(d), CreatedBy: b.owner(ctx, d.CreatedBy), Purged: d.PurgedAt != nil,
		Live: site.CurrentDeployID != nil && *site.CurrentDeployID == d.ID}
	if previewable(d) {
		// A version has an address of its own, "v<n>--<slug>.<baseDomain>". The site's own address is
		// deliberately not it: that one always serves the live version, so nothing a manager opens
		// here can change what they see at the site itself. The builder answers "" when no such
		// address can be built, and then this version carries no preview link at all, the same as a
		// purged one.
		//
		// A nil builder is deliberately not guarded against. siteURL, its neighbour in reprBuilder,
		// is called unconditionally wherever a site is rendered, and a Deps that forgot to wire
		// PreviewURL should fail as loudly rather than quietly drop the Preview control from every
		// site of a running instance, which is the silent feature loss this change exists to remove.
		v.PreviewURL = b.previewURL(site.Slug, d.Version)
	}
	return v
}

// listVersions is every deploy of a site, newest first, for anyone who may see the site. It is a
// read of the site rather than of the site's management, so a viewer of a restricted site sees the
// history; what to do with it is publishVersion's decision and not this one's.
func (h *handlers) listVersions(w http.ResponseWriter, r *http.Request) {
	site, ok := h.siteFor(w, r)
	if !ok {
		return
	}
	deps, err := h.Store.Deploys().ListBySite(r.Context(), site.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	b := h.repr(r)
	out := PageRepr[VersionRepr]{Items: make([]VersionRepr, 0, len(deps))}
	for i := range deps {
		out.Items = append(out.Items, b.version(r.Context(), site, &deps[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// publishVersion makes one kept version the live one (design 2026-09-14 section 6.3). The answer is
// the site re-read by id, so it describes what is live now.
//
// The site is resolved from the slug and run through managedSite before anything else, and that
// order is the whole of the authorisation: deploy.Service.Publish takes no principal and checks
// nothing, by design, so a handler that reached it first would publish for whoever asked. The id in
// the path is never what selects the site either. It is handed to Publish, which looks for it among
// that site's own deploys and answers store.ErrNotFound when it is not there, so a caller who names
// a deploy of a site they manage nothing of moves nothing and learns nothing: the answer is the 404
// an id that does not exist gets.
//
// Every refusal below that is the service's. ErrPending, ErrSiteDeleted and store.ErrNotFound reach
// it as well as the four publish errors, and MapError has a case for each, so none of them arrives
// at the client as a bare 500.
func (h *handlers) publishVersion(w http.ResponseWriter, r *http.Request) {
	site, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	deployID := r.PathValue("id")
	if err := h.Deploys.Publish(r.Context(), site, deployID); err != nil {
		writeErr(w, r, err)
		return
	}
	// Publish found the deploy among the site's own, so this read names a row that exists. It is
	// for the event's version number alone, and a failure of it costs the event that detail rather
	// than the answer: the publish has committed.
	details := map[string]any{"deploy": deployID}
	if d, err := h.Store.Deploys().Get(r.Context(), deployID); err == nil {
		details["version"] = d.Version
	}
	h.event(r, "site.publish", "site", site.Slug, details)
	// By id, not by slug, for the reason patchSite reads it that way: the answer has to describe the
	// site this request changed, and a slug is only that site's name for as long as the row lives.
	fresh, err := h.Store.Sites().Get(r.Context(), site.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.repr(r).site(r.Context(), fresh))
}
