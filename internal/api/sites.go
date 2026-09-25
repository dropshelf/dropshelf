package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
)

// maxLimit is the largest page a client may ask for, matching the store's own clamp.
const maxLimit = 200

// suggestionTimeout is the budget the suggestion lookup gets, and it is deliberately its own rather
// than the request's. The dashboard calls the availability route while a person types a name, so
// this is the one place in the API where latency is watched directly, and by the time the suggester
// runs the answer the caller came for is already known. Without a deadline of its own a slow
// ExistingSlugs would hold that answer back for as long as the request context allows, which is the
// whole upload timeout.
//
// 250 ms is the value because it sits between the two numbers that matter. ExistingSlugs is one
// indexed lookup over a dozen names, so a healthy store answers it in single-digit milliseconds and
// never comes near the budget; a person typing notices a quarter of a second barely, and a whole
// second plainly. So a store answering normally always produces suggestions, and a store in trouble
// costs a keystroke a quarter of a second and then degrades to an answer without them.
const suggestionTimeout = 250 * time.Millisecond

// pageOptions reads the cursor and limit every listing route takes. It writes the answer and returns
// false when the limit is out of range; a cursor this store did not issue is the store's to refuse,
// which MapError turns into the same 400.
func pageOptions(w http.ResponseWriter, r *http.Request) (store.ListOptions, bool) {
	q := r.URL.Query()
	opts := store.ListOptions{Cursor: q.Get("cursor")}
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > maxLimit {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid limit", "limit must be between 1 and "+strconv.Itoa(maxLimit))
			return opts, false
		}
		opts.Limit = n
	}
	return opts, true
}

// slugAvailability answers the dashboard's name check. It is a 200 either way: an unavailable name
// is an answer, not an error. A taken name carries suggestions when the store could produce them in
// time; a failure or a timeout there is logged and the answer goes out without, because the
// availability is the point of the route and the suggestions are a courtesy.
func (h *handlers) slugAvailability(w http.ResponseWriter, r *http.Request) {
	s := r.PathValue("slug")
	if reason := h.Slugs.Reason(s); reason != "" {
		writeJSON(w, http.StatusOK, SlugAvailabilityRepr{Available: false, Reason: reason})
		return
	}
	_, err := h.Store.Sites().GetBySlug(r.Context(), s)
	switch {
	case err == nil:
		repr := SlugAvailabilityRepr{Available: false, Reason: "taken"}
		// A timeout arrives as an error from Suggest, so it degrades down the same branch a store
		// failure already does and needs no case of its own.
		suggCtx, cancel := context.WithTimeout(r.Context(), suggestionTimeout)
		defer cancel()
		sugg, suggErr := slug.Suggest(suggCtx, s, h.Slugs, h.Store.Sites().ExistingSlugs, rand.Reader)
		if suggErr != nil {
			h.logger().Warn("slug suggestions failed", "slug", s, "error", suggErr)
		} else {
			repr.Suggestions = sugg
		}
		writeJSON(w, http.StatusOK, repr)
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusOK, SlugAvailabilityRepr{Available: true})
	default:
		writeErr(w, r, err)
	}
}

func (h *handlers) listSites(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	q := r.URL.Query()
	opts, ok := pageOptions(w, r)
	if !ok {
		return
	}
	opts.Query = q.Get("q")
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
	// The whole page's social blocks come from one query, not one per site.
	writeJSON(w, http.StatusOK, PageRepr[SiteRepr]{Items: h.repr(r).sites(r.Context(), page.Items), NextCursor: page.NextCursor})
}

// siteFor resolves the request's slug and applies the visibility rule (design 2026-09-14 section
// 5.4). A site the caller may not see is answered as an unknown name, so an unauthorised member
// learns nothing about a site they may not see (D22). Not that no name exists: slugAvailability
// answers on the slug namespace and still says taken, deliberately. It writes the answer when it
// returns false.
//
// A CanView that returns an error is a server failure, not a denial. access.CanView already answers
// (false, nil) for every case it can decide, so an error means the grants table could not be read at
// all and the decision was never made. Turning that into the 404 a denial gets would tell a grantee
// their site had been deleted every time the store hiccupped, and would hide the outage from
// whoever has to fix it; 500 is the honest answer and the one that shows up in the logs.
func (h *handlers) siteFor(w http.ResponseWriter, r *http.Request) (*store.Site, bool) {
	site, err := h.Store.Sites().GetBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		writeErr(w, r, err)
		return nil, false
	}
	return site, h.viewable(w, r, site)
}

// viewable applies the visibility rule to a site that has already been read, and writes the answer
// when it returns false. siteFor is the slug half of it; getDeploy resolves its site by id and comes
// here directly.
func (h *handlers) viewable(w http.ResponseWriter, r *http.Request, site *store.Site) bool {
	ok, err := access.CanView(r.Context(), h.Store.Grants(), principal(r), site)
	if err != nil {
		h.logger().Error("visibility could not be decided", "slug", site.Slug, "error", err)
		writeErr(w, r, err)
		return false
	}
	if !ok {
		writeErr(w, r, store.ErrNotFound)
		return false
	}
	return true
}

// managedSite is siteFor followed by the management rule: a site the caller can see but not manage
// is a 403, which is what the routes here have always answered a non-owner.
func (h *handlers) managedSite(w http.ResponseWriter, r *http.Request) (*store.Site, bool) {
	site, ok := h.siteFor(w, r)
	if !ok {
		return nil, false
	}
	if !access.CanManage(principal(r), site) {
		writeErr(w, r, deploy.ErrForbidden)
		return nil, false
	}
	return site, true
}

// getSite reads one site's metadata. Any member may read a public site, which is the organisation
// trust model of spec section 10; a private or restricted one is siteFor's to decide.
func (h *handlers) getSite(w http.ResponseWriter, r *http.Request) {
	site, ok := h.siteFor(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, h.repr(r).site(r.Context(), site))
}

// requireZip is the upload gate. The CSRF middleware has already narrowed the media type to json or
// zip, so this is what makes an upload route zip-only. The Content-Length check is deliberately here,
// before anything reads the body: a declared size over the limit is refused without spooling a byte.
// A request that declares nothing, or lies, is still bounded by the MaxBytesReader below and by the
// deploy service's own copy limit.
func (h *handlers) requireZip(w http.ResponseWriter, r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/zip" {
		WriteProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported media type", "Upload the site as application/zip.")
		return false
	}
	if r.ContentLength > h.MaxZipBytes {
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Zip too large", fmt.Sprintf("The limit is %d bytes.", h.MaxZipBytes))
		return false
	}
	return true
}

// uploadRequest hands the body to the deploy service unread, wrapped so it cannot exceed the limit.
// The deadlines come from time.Now, never from h.Now: they are socket deadlines the runtime compares
// against the real clock, so an injected clock that is behind or ahead of the wall clock would set
// them in the past and kill every upload mid-body.
func (h *handlers) uploadRequest(w http.ResponseWriter, r *http.Request) deploy.Request {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(h.UploadTimeout))
	_ = rc.SetWriteDeadline(time.Now().Add(h.UploadTimeout))
	p := principal(r)
	source := clientSource(r, p)
	// publish=false, and only that spelling, uploads a draft: the deploy finishes as ready and the
	// site row is not touched. Anything else, the parameter's absence included, publishes as before,
	// so a client that has never heard of drafts cannot produce one by accident.
	return deploy.Request{Principal: p, Body: http.MaxBytesReader(w, r.Body, h.MaxZipBytes), ContentLength: r.ContentLength,
		Source: source, Draft: r.URL.Query().Get("publish") == "false"}
}

// writeDeployError renders a failed deploy attempt. The MaxBytesReader case is separate because it is
// the one error that arrives with the connection mid-body: the rest of the upload is never read, so
// the connection is closed rather than left desynchronised for the next request on it.
func (h *handlers) writeDeployError(w http.ResponseWriter, r *http.Request, err error) {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		w.Header().Set("Connection", "close")
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Zip too large", fmt.Sprintf("The limit is %d bytes.", h.MaxZipBytes))
		return
	}
	// A full replica and a draining one are both "not here, not now", so both carry the header that
	// tells a client when to come back.
	if errors.Is(err, deploy.ErrBusy) || errors.Is(err, deploy.ErrDraining) {
		w.Header().Set("Retry-After", "5")
	}
	writeErr(w, r, err)
}

// createSite takes a zip and answers 202: the rows exist and the upload runs in the background, so the
// client polls GET /deploys/{id} for the outcome rather than being told the site is already live.
func (h *handlers) createSite(w http.ResponseWriter, r *http.Request) {
	if !h.requireZip(w, r) {
		return
	}
	req := h.uploadRequest(w, r)
	req.Slug = r.URL.Query().Get("slug")
	req.Retention = r.URL.Query().Get("retention")
	req.Visibility = r.URL.Query().Get("visibility")
	res, err := h.Deploys.Create(r.Context(), req)
	if err != nil {
		h.writeDeployError(w, r, err)
		return
	}
	h.changed(res.Site.Slug)
	h.event(r, eventForUpload(req.Draft, true), "site", res.Site.Slug, map[string]any{"deploy": res.Deploy.ID, "version": res.Deploy.Version})
	b := h.repr(r)
	writeJSON(w, http.StatusAccepted, map[string]any{"deploy": deployRepr(res.Deploy), "site": b.site(r.Context(), res.Site)})
}

// redeploy replaces the contents of an existing site. Ownership is checked before the media type so a
// stranger learns nothing about the site from the shape of the rejection.
func (h *handlers) redeploy(w http.ResponseWriter, r *http.Request) {
	site, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	if !h.requireZip(w, r) {
		return
	}
	req := h.uploadRequest(w, r)
	res, err := h.Deploys.Redeploy(r.Context(), site, req)
	if err != nil {
		h.writeDeployError(w, r, err)
		return
	}
	h.event(r, eventForUpload(req.Draft, false), "site", site.Slug, map[string]any{"deploy": res.Deploy.ID, "version": res.Deploy.Version})
	b := h.repr(r)
	writeJSON(w, http.StatusAccepted, map[string]any{"deploy": deployRepr(res.Deploy), "site": b.site(r.Context(), site)})
}

// eventForUpload names an upload's event: a draft is site.draft whether the site is new or not, a
// published upload is site.create for a new site and site.deploy for a redeploy.
func eventForUpload(draft, isNew bool) string {
	switch {
	case draft:
		return "site.draft"
	case isNew:
		return "site.create"
	default:
		return "site.deploy"
	}
}

// patchSite changes retention, name and visibility, in any combination. A retention value goes
// through the instance rules, so a client cannot pin a site on an instance that forbids pinning or
// ask for more days than maxCustom allows.
//
// Each field is written by its own field-scoped statement, which is a guarantee and not an
// implementation note: SetRetention names retention_days, expires_at and updated_at by site id,
// SetSlug names slug and SetVisibility names visibility, so no other column of the row it read above
// can be carried into any of them. That matters because the row is read
// before a request body arrives off the network and written after, and a deploy of the same site can
// flip inside that window. This handler used to write the row back whole, which reverted the flip's
// deploy pointer: a first deploy going live had its pointer written back to null, leaving a published
// site telling every visitor that nothing was published, and a redeploy going live had the site put
// back on the deploy it had just superseded, whose objects the reaper purges once its grace elapses.
// store.SiteRepo is where that ownership is written down; TestARetentionChangeNeverWritesTheDeployPointer
// is the demonstration.
//
// The row is re-read for the answer, so the client is told the site as it now stands, deploy pointer
// included, rather than the copy this request read before the flip.
func (h *handlers) patchSite(w http.ResponseWriter, r *http.Request) {
	site, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	var body struct {
		Retention  *string `json:"retention"`
		Slug       *string `json:"slug"`
		Visibility *string `json:"visibility"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || (body.Retention == nil && body.Slug == nil && body.Visibility == nil) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected one or more of {"retention": "30d" | "pinned", "slug": "new-name", "visibility": "public" | "private" | "restricted"}.`)
		return
	}
	// Every field is validated before anything is written, so a request that is half right changes
	// nothing.
	var policy *retention.Policy
	if body.Retention != nil {
		p, err := h.Retention.Parse(*body.Retention)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		policy = &p
	}
	if body.Slug != nil {
		if err := h.Slugs.Check(*body.Slug); err != nil {
			writeErr(w, r, err)
			return
		}
	}
	if body.Visibility != nil && !store.ValidVisibility(*body.Visibility) {
		writeErr(w, r, deploy.ErrInvalidVisibility)
		return
	}
	now := h.Now()
	// The event names the site by the name it has once this request is done, so a rename's later
	// events and the rename's own agree on what to search for.
	name := site.Slug
	// Each field goes through its own field-scoped write, so none of them can carry a stale copy
	// of another column, the deploy pointer above all (store.SiteRepo says why). Each write that
	// changed something is followed directly by its event; a field sent at the value it already has
	// is still written but is not an event.
	if body.Slug != nil && *body.Slug != site.Slug {
		if err := h.Store.Sites().SetSlug(r.Context(), site.ID, *body.Slug, now); err != nil {
			if errors.Is(err, store.ErrConflict) {
				err = deploy.ErrSlugTaken
			}
			writeErr(w, r, err)
			return
		}
		// Both names leave the slug cache: the old one so it stops resolving, the new one in case a
		// deleted row's entry for it is still cached.
		h.changed(*body.Slug)
		name = *body.Slug
		h.event(r, "site.rename", "site", name, map[string]any{"from": site.Slug, "to": name})
	}
	if body.Visibility != nil {
		if err := h.Store.Sites().SetVisibility(r.Context(), site.ID, *body.Visibility, now); err != nil {
			writeErr(w, r, err)
			return
		}
		// An empty stored visibility reads as public, as it does in the representation.
		from := site.Visibility
		if from == "" {
			from = store.VisibilityPublic
		}
		if from != *body.Visibility {
			h.event(r, "site.visibility", "site", name, map[string]any{"from": from, "to": *body.Visibility})
		}
	}
	if policy != nil {
		if err := h.Store.Sites().SetRetention(r.Context(), site.ID, policy.Days, policy.ExpiresAt(now), now); err != nil {
			writeErr(w, r, err)
			return
		}
		// A number of days is a change even when it is the number the site had: the write restarts
		// the clock, so the site now expires later. Only pinned to pinned leaves the row as it was.
		if from := retention.FromDays(site.RetentionDays).String(); policy.Days != nil || from != policy.String() {
			h.event(r, "site.retention", "site", name, map[string]any{"from": from, "to": policy.String()})
		}
	}
	h.changed(site.Slug)
	// By id, not by slug: the answer has to describe the site this request changed, and a slug is
	// only that site's name for as long as the row lives. The retention change itself has already
	// committed by here, so this read reports rather than decides; a row purged out from under it is
	// the one case that fails, and ErrNotFound is then the truth about the site.
	fresh, err := h.Store.Sites().Get(r.Context(), site.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.repr(r).site(r.Context(), fresh))
}

// deleteSite is a soft delete: the row is marked and the reaper purges the objects and rows later.
// A deploy still in flight refuses the delete rather than racing it. The upload would go on writing
// objects under a site the caller has been told is gone, and the reaper would have to defer the purge
// until it finished, so the honest answer is that the site is busy.
func (h *handlers) deleteSite(w http.ResponseWriter, r *http.Request) {
	site, ok := h.managedSite(w, r)
	if !ok {
		return
	}
	deps, err := h.Store.Deploys().ListBySite(r.Context(), site.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	for _, d := range deps {
		if d.Status == store.DeployPending {
			writeErr(w, r, deploy.ErrPending)
			return
		}
	}
	if err := h.Store.Sites().SoftDelete(r.Context(), site.ID, store.ReasonDeleted, h.Now()); err != nil {
		writeErr(w, r, err)
		return
	}
	h.event(r, "site.delete", "site", site.Slug, nil)
	h.changed(site.Slug)
	w.WriteHeader(http.StatusNoContent)
}

// changed tells the slug cache the site host reads that this name's answer is stale.
func (h *handlers) changed(slug string) {
	if h.OnChange != nil {
		h.OnChange(slug)
	}
}
