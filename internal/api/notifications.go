package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/store"
)

// listNotifications is the caller's own notifications, newest first, on drops they may still see,
// with the whole unread count beside the page, and how many of those are change requests (design
// 2026-10-24 section 3.5). The bell polls it
// with limit=1 for the count alone. 20 to a page unless asked otherwise.
func (h *handlers) listNotifications(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	opts, ok := pageOptions(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("limit") == "" {
		opts.Limit = 20
	}
	// An admin sees every drop, so filtering their listing would only cost a clause.
	if !p.Admin {
		opts.VisibleTo = p.UserID
	}
	page, err := h.Store.Notifications().List(r.Context(), p.UserID, opts)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	unread, err := h.Store.Notifications().CountUnread(r.Context(), p.UserID, opts.VisibleTo)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	b := h.repr(r)
	actorIDs := make([]string, 0, len(page.Items))
	for _, n := range page.Items {
		actorIDs = append(actorIDs, n.ActorID)
	}
	b.loadUsers(r.Context(), actorIDs)
	out := NotificationPageRepr{Items: make([]NotificationRepr, 0, len(page.Items)), NextCursor: page.NextCursor, Unread: unread.All, UnreadChangeRequests: unread.ChangeRequests}
	drops := map[string]*store.Drop{}
	threadAuthor := map[string]string{}
	sources := map[string]string{}
	for _, n := range page.Items {
		author, ok := threadAuthor[n.CommentID]
		if !ok && n.CommentID != "" {
			c, err := h.Store.Social().GetComment(r.Context(), n.CommentID)
			if err != nil {
				writeErr(w, r, err)
				return
			}
			author = c.UserID
			threadAuthor[n.CommentID] = author
		}
		d, ok := drops[n.DropID]
		if !ok {
			if d, err = h.Store.Drops().Get(r.Context(), n.DropID); err != nil {
				writeErr(w, r, err)
				return
			}
			drops[n.DropID] = d
		}
		var name *string
		if d.Name != nil && *d.Name != "" {
			name = d.Name
		}
		item := NotificationRepr{ID: n.ID, Kind: n.Kind, Drop: NotificationDropRepr{Slug: d.Slug, Name: name},
			CommentID: n.CommentID, Actor: b.owner(r.Context(), n.ActorID), Count: n.Count, Excerpt: n.Excerpt, CreatedAt: n.CreatedAt, Read: n.ReadAt != nil,
			ThreadIsMine: n.CommentID != "" && author == p.UserID}
		// A query line names its query (connectors design 2026-10-26 section 8.6). A deleted source
		// leaves its name out rather than failing the bell.
		if n.QueryName != "" {
			srcName, ok := sources[n.QuerySourceID]
			if !ok {
				if src, err := h.Store.Connectors().GetSource(r.Context(), n.QuerySourceID); err == nil {
					srcName = src.Name
				}
				sources[n.QuerySourceID] = srcName
			}
			item.Query = &NotificationQueryRepr{Source: srcName, Name: n.QueryName}
		}
		out.Items = append(out.Items, item)
	}
	writeJSON(w, http.StatusOK, out)
}

// markNotificationsRead marks the caller's own notifications read: {"ids": [...]} for some, or
// {"all": true} for every unread one. Ids that are not the caller's are ignored rather than refused,
// so the answer says nothing about anyone else's rows.
func (h *handlers) markNotificationsRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	err := dec.Decode(&body)
	if err == nil && dec.More() {
		err = errors.New("trailing data")
	}
	if err != nil || (body.All == (body.IDs != nil)) || (body.IDs != nil && (len(body.IDs) == 0 || len(body.IDs) > 200)) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected {"ids": ["one to 200 notification ids"]} or {"all": true}.`)
		return
	}
	ids := body.IDs
	if body.All {
		ids = nil
	}
	if err := h.Store.Notifications().MarkRead(r.Context(), principal(r).UserID, ids, h.Now()); err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
