package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/docfilter"
	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

var (
	collectionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// docRepr is the flat representation every surface answers, the store's own (design section 4).
func docRepr(d *store.Doc) map[string]any { return d.Repr() }

func (p *Platform) collection(w http.ResponseWriter, r *http.Request) (string, bool) {
	c := r.PathValue("collection")
	if !collectionPattern.MatchString(c) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid collection", "A collection is 1 to 64 lowercase letters, digits, hyphens and underscores, not starting with _.")
		return "", false
	}
	return c, true
}

// id is the route's document id, refused with 400 on every method when it is not one (design
// section 5.3): an id is 1 to 128 letters, digits, hyphens and underscores, not starting with _.
func (p *Platform) id(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !store.ValidDocID(id) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid id", "An id is 1 to 128 letters, digits, hyphens and underscores, not starting with _.")
		return "", false
	}
	return id, true
}

// readObject reads a write's body: at most MaxDocBytes, refused at 413 before the excess is read,
// a JSON object with no reserved key.
func (p *Platform) readObject(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	max := p.Cfg.Limits.MaxDocBytes
	tooLarge := func() {
		p.refused(http.StatusRequestEntityTooLarge)
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Document too large", "A document is at most maxDocBytes ("+strconv.FormatInt(max, 10)+" bytes) as sent.")
	}
	if r.ContentLength > max {
		tooLarge()
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		WriteProblem(w, r, http.StatusBadRequest, "Unreadable body", "")
		return nil, false
	}
	if int64(len(b)) > max {
		tooLarge()
		return nil, false
	}
	t := bytes.TrimSpace(b)
	if len(t) == 0 || t[0] != '{' {
		WriteProblem(w, r, http.StatusUnprocessableEntity, "Not an object", "a document is a JSON object")
		return nil, false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		WriteProblem(w, r, http.StatusBadRequest, "Malformed JSON", "malformed JSON body")
		return nil, false
	}
	for k := range m {
		if store.ReservedDocKey(k) {
			WriteProblem(w, r, http.StatusBadRequest, "Reserved key", k+" is reserved: id, rev, createdBy, updatedBy, createdAt and updatedAt are set by the server.")
			return nil, false
		}
	}
	return json.RawMessage(t), true
}

// writeDocError maps the store's answers to the statuses of design section 5.3.
func (p *Platform) writeDocError(w http.ResponseWriter, r *http.Request, err error) {
	var qe *store.QuotaExceeded
	var fe *docfilter.Error
	switch {
	case errors.Is(err, store.ErrNotFound):
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
	case errors.Is(err, store.ErrForbidden):
		WriteProblem(w, r, http.StatusForbidden, "Forbidden", "Only the creator, the drop's owner, an editor or an admin may change this document.")
	case errors.Is(err, store.ErrReservedID):
		WriteProblem(w, r, http.StatusForbidden, "Forbidden", "That id belongs to a member; only they may create a document under it.")
	case errors.Is(err, store.ErrConflict):
		WriteProblem(w, r, http.StatusConflict, "Conflict", "A document with this id exists.")
	case errors.Is(err, store.ErrDocTooLarge):
		p.refused(http.StatusRequestEntityTooLarge)
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Document too large", "The document as stored would exceed maxDocBytes.")
	case errors.As(err, &qe):
		p.refused(http.StatusInsufficientStorage)
		WriteProblem(w, r, http.StatusInsufficientStorage, "Quota full", "The "+qe.Quota+" quota is full. Delete documents, or ask the owner to wipe a collection.")
	case errors.As(err, &fe):
		WriteProblem(w, r, http.StatusBadRequest, "Invalid filter", fe.Msg)
	case errors.Is(err, store.ErrInvalidCursor):
		WriteProblem(w, r, http.StatusBadRequest, "Invalid cursor", "The cursor is not one this drop issued for this query.")
	default:
		p.storeFailure(w, r, err)
	}
}

func (p *Platform) refused(status int) {
	if p.Metrics != nil {
		p.Metrics.PlatformRefusal(status)
	}
}

// wrote counts one write the store answered: ok, refused for an answer the caller caused (a quota,
// an owner, a conflict, a missing document), error for a store that failed.
func (p *Platform) wrote(op string, err error) {
	if p.Metrics == nil {
		return
	}
	var qe *store.QuotaExceeded
	result := "error"
	switch {
	case err == nil:
		result = "ok"
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrForbidden), errors.Is(err, store.ErrReservedID),
		errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrDocTooLarge), errors.As(err, &qe):
		result = "refused"
	}
	p.Metrics.PlatformWrite(op, result)
}

// actor is who is writing, with the edit flag the drop host decided.
func actorOf(pr platformRequest) store.Actor {
	return store.Actor{UserID: pr.principal.UserID, Editor: pr.editor}
}

// docLimits is the instance's document limits with the drop's effective byte cap (limits.For, design
// 2026-10-04 section 14.1). It is read before the write rather than under the usage lock: a cap that
// changes while a write is in flight decides that one write either way, which is harmless. Where
// package limits answers the defaults, MaxDocBytes is the instance's own cap (NewPlatform sees to it).
func (p *Platform) docLimits(ctx context.Context, dropID string) (store.DocLimits, error) {
	lim := p.Cfg.Limits
	e, err := limits.For(ctx, p.Store, dropID, p.Cfg.Defaults)
	if err != nil {
		return lim, err
	}
	lim.MaxBytesPerDrop = e.MaxDocBytes
	return lim, nil
}

func (p *Platform) rateLimited(w http.ResponseWriter, r *http.Request, pr platformRequest) bool {
	ok, wait := p.limiter.allow(pr.drop.ID + "|" + pr.principal.UserID)
	if ok {
		return false
	}
	p.refused(http.StatusTooManyRequests)
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	WriteProblem(w, r, http.StatusTooManyRequests, "Too many writes", "writesPerMinutePerMember is reached; wait for the next minute.")
	return true
}

func (p *Platform) list(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	c, ok := p.collection(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	conds, err := docfilter.Parse(q["where"])
	if err != nil {
		p.writeDocError(w, r, err)
		return
	}
	orderBy, desc, err := docfilter.ParseOrder(q.Get("orderBy"), q.Get("order"))
	if err != nil {
		p.writeDocError(w, r, err)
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
	page, err := p.Store.Docs().List(r.Context(), pr.drop.ID, c, store.DocQuery{Where: conds, OrderBy: orderBy, Desc: desc, Limit: limit, After: q.Get("after")})
	if err != nil {
		p.writeDocError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, docRepr(&page.Items[i]))
	}
	var next *string
	if page.Next != "" {
		next = &page.Next
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
}

func (p *Platform) get(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	c, ok := p.collection(w, r)
	if !ok {
		return
	}
	id, ok := p.id(w, r)
	if !ok {
		return
	}
	d, err := p.Store.Docs().Get(r.Context(), pr.drop.ID, c, id)
	if err != nil {
		p.writeDocError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, docRepr(d))
}

func (p *Platform) create(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	c, ok := p.collection(w, r)
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" {
		id = ulid.Make().String()
	} else if !store.ValidDocID(id) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid id", "An id is 1 to 128 letters, digits, hyphens and underscores, not starting with _.")
		return
	}
	data, ok := p.readObject(w, r)
	if !ok {
		return
	}
	if p.rateLimited(w, r, pr) {
		return
	}
	now := p.Now()
	lim, err := p.docLimits(r.Context(), pr.drop.ID)
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	d, err := p.Store.Docs().Create(r.Context(), &store.Doc{DropID: pr.drop.ID, Collection: c, ID: id, Data: data, CreatedBy: pr.principal.UserID, UpdatedBy: pr.principal.UserID, CreatedAt: now, UpdatedAt: now}, actorOf(pr), lim)
	p.wrote("create", err)
	if err != nil {
		p.writeDocError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, docRepr(d))
}

func (p *Platform) patch(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	c, ok := p.collection(w, r)
	if !ok {
		return
	}
	id, ok := p.id(w, r)
	if !ok {
		return
	}
	merge, ok := p.readObject(w, r)
	if !ok {
		return
	}
	if p.rateLimited(w, r, pr) {
		return
	}
	lim, err := p.docLimits(r.Context(), pr.drop.ID)
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	d, err := p.Store.Docs().Patch(r.Context(), pr.drop.ID, c, id, merge, actorOf(pr), p.Now(), lim)
	p.wrote("patch", err)
	if err != nil {
		p.writeDocError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, docRepr(d))
}

func (p *Platform) put(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	c, ok := p.collection(w, r)
	if !ok {
		return
	}
	id, ok := p.id(w, r)
	if !ok {
		return
	}
	data, ok := p.readObject(w, r)
	if !ok {
		return
	}
	if p.rateLimited(w, r, pr) {
		return
	}
	lim, err := p.docLimits(r.Context(), pr.drop.ID)
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	d, created, err := p.Store.Docs().Put(r.Context(), pr.drop.ID, c, id, data, actorOf(pr), p.Now(), lim)
	p.wrote("put", err)
	if err != nil {
		p.writeDocError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, docRepr(d))
}

func (p *Platform) delete(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	c, ok := p.collection(w, r)
	if !ok {
		return
	}
	id, ok := p.id(w, r)
	if !ok {
		return
	}
	if p.rateLimited(w, r, pr) {
		return
	}
	err := p.Store.Docs().Delete(r.Context(), pr.drop.ID, c, id, actorOf(pr))
	p.wrote("delete", err)
	if err != nil {
		p.writeDocError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
