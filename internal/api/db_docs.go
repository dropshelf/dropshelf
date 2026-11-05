package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/dropshelf/dropshelf/internal/docfilter"
	"github.com/dropshelf/dropshelf/internal/store"
)

// maxDeleteTargets bounds one delete by ids (data migration design section 7).
const maxDeleteTargets = 1000

// listDocuments is the paged read of design section 8: the drop host's query, with cursor and
// nextCursor as the other control-plane lists name them, for callers that cannot take a stream.
func (h *handlers) listDocuments(w http.ResponseWriter, r *http.Request) {
	drop, c, ok := h.dbDrop(w, r, true)
	if !ok {
		return
	}
	q := r.URL.Query()
	// The drop host's list says after; here it is cursor, and a caller who sends after would
	// otherwise get the first page forever.
	if q.Has("after") {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid query", "Pass the nextCursor of the previous page as cursor, not after.")
		return
	}
	var fe *docfilter.Error
	badQuery := func(err error) {
		if errors.As(err, &fe) {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid filter", fe.Msg)
			return
		}
		writeErr(w, r, err)
	}
	conds, err := docfilter.Parse(q["where"])
	if err != nil {
		badQuery(err)
		return
	}
	orderBy, desc, err := docfilter.ParseOrder(q.Get("orderBy"), q.Get("order"))
	if err != nil {
		badQuery(err)
		return
	}
	limit := 50
	if l := q.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 200 {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid limit", "limit is 1 to 200.")
			return
		}
		limit = n
	}
	page, err := h.Store.Docs().List(r.Context(), drop.ID, c, store.DocQuery{Where: conds, OrderBy: orderBy, Desc: desc, Limit: limit, After: q.Get("cursor")})
	if err != nil {
		badQuery(err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, page.Items[i].Repr())
	}
	writeJSON(w, http.StatusOK, PageRepr[map[string]any]{Items: items, NextCursor: page.Next})
}

// DeleteReportRepr is a delete by ids' answer.
type DeleteReportRepr struct {
	Deleted   int               `json:"deleted"`
	Missing   []string          `json:"missing"`
	Conflicts []DocConflictRepr `json:"conflicts"`
}

// deleteDocuments is design section 7.
func (h *handlers) deleteDocuments(w http.ResponseWriter, r *http.Request) {
	drop, c, ok := h.dbDrop(w, r, true)
	if !ok {
		return
	}
	refuse := func(detail string) { WriteProblem(w, r, http.StatusBadRequest, "Invalid request", detail) }
	force, okForce := boolQuery(r, "force")
	var body struct {
		IDs       []string          `json:"ids"`
		Documents []store.DocTarget `json:"documents"`
	}
	if !okForce {
		refuse("force is true or false.")
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	err := dec.Decode(&body)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Request too large", "A delete is at most 1 MB.")
		return
	case err != nil || dec.More():
		refuse(`Send one object, {"ids": [...]} or {"documents": [{"id": ..., "rev": ...}]}.`)
		return
	}
	if len(body.IDs) > 0 && len(body.Documents) > 0 {
		refuse("Send ids or documents, not both.")
		return
	}
	targets := body.Documents
	for _, id := range body.IDs {
		targets = append(targets, store.DocTarget{ID: id})
	}
	if len(targets) == 0 || len(targets) > maxDeleteTargets {
		refuse("Name 1 to 1000 documents.")
		return
	}
	seen := map[string]bool{}
	for i, t := range targets {
		if !store.ValidDocID(t.ID) || seen[t.ID] {
			refuse(fmt.Sprintf("Entry %d is not a valid document id named once.", i+1))
			return
		}
		seen[t.ID] = true
	}
	res, err := h.Store.Docs().DeleteDocs(r.Context(), drop.ID, c, targets, force)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	status := http.StatusOK
	if len(res.Conflicts) > 0 {
		status = http.StatusConflict
	} else if res.Deleted > 0 {
		h.dropEvent(r, "drop.db.delete", drop, drop.Slug, map[string]any{"collection": c, "docs": res.Deleted})
	}
	missing := res.Missing
	if missing == nil {
		missing = []string{}
	}
	// A delete is bounded at maxDeleteTargets, so every conflict is listed, unlike an import's.
	conflicts := make([]DocConflictRepr, 0, len(res.Conflicts))
	for _, c := range res.Conflicts {
		conflicts = append(conflicts, DocConflictRepr{ID: c.ID, Read: c.Read, Stored: c.Stored})
	}
	writeJSON(w, status, DeleteReportRepr{Deleted: res.Deleted, Missing: missing, Conflicts: conflicts})
}
