package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The reactions of spec section 8. Likes and comments are visible to everyone who can see the site;
// a bookmark is private to the member who made it and appears nowhere in anyone else's answer.
//
// Every route here resolves the site through siteFor first, and that is load-bearing twice over. It
// is what makes a site the caller may not see answer 404, the same as a site that never existed, and
// it is also what keeps a write against a site id that does not exist out of the store, where the
// foreign key would surface as a driver error rather than as an answer. A soft-deleted site is
// refused by the same call, because GetBySlug does not return deleted rows: reacting to a site that
// has been deleted is reacting to something no visitor can open, and the reaper takes the rows with
// the site anyway.

// reaction is the one shape the four like and bookmark routes share: resolve the site under the
// visibility rule, write idempotently, answer 204. A repeated write is not an error, so a client
// that retries after a dropped answer sees the same 204 as the first attempt.
func (h *handlers) reaction(w http.ResponseWriter, r *http.Request, write func(siteID, userID string, at time.Time) error) {
	site, ok := h.siteFor(w, r)
	if !ok {
		return
	}
	if err := write(site.ID, principal(r).UserID, h.Now()); err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) like(w http.ResponseWriter, r *http.Request) {
	h.reaction(w, r, func(siteID, userID string, at time.Time) error {
		return h.Store.Social().Like(r.Context(), siteID, userID, at)
	})
}

func (h *handlers) unlike(w http.ResponseWriter, r *http.Request) {
	h.reaction(w, r, func(siteID, userID string, _ time.Time) error {
		return h.Store.Social().Unlike(r.Context(), siteID, userID)
	})
}

func (h *handlers) bookmark(w http.ResponseWriter, r *http.Request) {
	h.reaction(w, r, func(siteID, userID string, at time.Time) error {
		return h.Store.Social().Bookmark(r.Context(), siteID, userID, at)
	})
}

func (h *handlers) unbookmark(w http.ResponseWriter, r *http.Request) {
	h.reaction(w, r, func(siteID, userID string, _ time.Time) error {
		return h.Store.Social().Unbookmark(r.Context(), siteID, userID)
	})
}

func (b *reprBuilder) comment(ctx context.Context, c *store.Comment) CommentRepr {
	return CommentRepr{ID: c.ID, Author: b.owner(ctx, c.UserID), Body: c.Body, CreatedAt: c.CreatedAt}
}

// listComments is a page of a site's comments, oldest first, for anyone who may see the site.
func (h *handlers) listComments(w http.ResponseWriter, r *http.Request) {
	site, ok := h.siteFor(w, r)
	if !ok {
		return
	}
	opts, ok := pageOptions(w, r)
	if !ok {
		return
	}
	page, err := h.Store.Social().ListComments(r.Context(), site.ID, opts)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	b := h.repr(r)
	out := PageRepr[CommentRepr]{Items: make([]CommentRepr, 0, len(page.Items)), NextCursor: page.NextCursor}
	for i := range page.Items {
		out.Items = append(out.Items, b.comment(r.Context(), &page.Items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// wireBytesPerTextByte bounds how much longer the JSON form of a piece of text can be than the text
// itself, and it is what a request reader carrying one is sized by. Every such cap counts decoded
// bytes, so the reader has to admit the longest encoding of a body that is exactly at the cap, and
// the longest is a six-character \uXXXX escape standing for a single decoded byte. That is not a
// contrived shape: a client that escapes everything outside ASCII, which Python's json.dumps does by
// default, sends six wire bytes for each of the two bytes a Norwegian character decodes to and for
// each of the three a CJK character does. A reader bounded by the cap itself would cut such a body
// off mid-string, and the client would be told its JSON was malformed when the only thing wrong was
// the reader.
const wireBytesPerTextByte = 6

// textEnvelopeBytes is the slack above the text itself: the object around it, the field name and
// whatever whitespace a client pretty-prints with.
const textEnvelopeBytes = 1024

// jsonTextLimit is how many wire bytes a reader may take for a body whose one text field is capped at
// maxBytes decoded bytes. It exists so that the length check inside the handler is the only thing
// enforcing the cap: a reader sized at the cap itself would truncate a body the cap would have
// accepted, and the request would be refused for the wrong reason.
func jsonTextLimit(maxBytes int) int64 {
	return int64(maxBytes)*wireBytesPerTextByte + textEnvelopeBytes
}

// allowedControl reports whether r is one of the control characters a comment may carry. A comment is
// multi-line text, so a newline and a tab belong in it, and a carriage return does too rather than
// refusing a client whose line endings are CRLF. Everything else below U+0020, and U+007F, is
// refused: those characters do nothing a reader can see, and one of them, NUL, is refused outright by
// a Postgres text column, so a body carrying one would leave this handler as a 500 rather than as the
// 400 every other bad body gets.
func allowedControl(r rune) bool { return r == '\n' || r == '\r' || r == '\t' }

func hasDisallowedControl(s string) bool {
	for _, r := range s {
		if !allowedControl(r) && (r < 0x20 || r == 0x7f) {
			return true
		}
	}
	return false
}

// addComment stores text and nothing else. The body is trimmed and capped in bytes, because the cap
// is a storage bound and not a typography rule; the dashboard shows the same number, which
// GET /api/v1/instance carries as social.maxCommentBytes. The length check is the only thing that
// enforces the cap: the reader above it is sized so that it can never truncate a body the cap would
// have accepted.
//
// The id is a ULID because the comment cursor carries it: the store's decoder refuses an id that is
// not 26 characters, so an id of any other shape would page once and then reject its own cursor.
func (h *handlers) addComment(w http.ResponseWriter, r *http.Request) {
	site, ok := h.siteFor(w, r)
	if !ok {
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, jsonTextLimit(h.MaxCommentBytes))).Decode(&body); err != nil {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected {"body": "text"}.`)
		return
	}
	text := strings.TrimSpace(body.Body)
	if text == "" || len(text) > h.MaxCommentBytes {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid comment",
			"body is required and is at most "+strconv.Itoa(h.MaxCommentBytes)+" bytes.")
		return
	}
	if hasDisallowedControl(text) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid comment",
			"body must not contain control characters; a newline, a carriage return and a tab are the exceptions.")
		return
	}
	c := &store.Comment{ID: ulid.Make().String(), SiteID: site.ID, UserID: principal(r).UserID, Body: text, CreatedAt: h.Now()}
	if err := h.Store.Social().AddComment(r.Context(), c); err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.repr(r).comment(r.Context(), c))
}

// deleteComment is the author's, the site owner's or an admin's, and the deletion is a hard one: the
// row goes. A comment that is not this site's is a 404, so the id in the path cannot reach another
// site's thread through a site the caller can see.
func (h *handlers) deleteComment(w http.ResponseWriter, r *http.Request) {
	site, ok := h.siteFor(w, r)
	if !ok {
		return
	}
	c, err := h.Store.Social().GetComment(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if c.SiteID != site.ID {
		writeErr(w, r, store.ErrNotFound)
		return
	}
	p := principal(r)
	if c.UserID != p.UserID && !access.CanManage(p, site) {
		writeErr(w, r, deploy.ErrForbidden)
		return
	}
	if err := h.Store.Social().DeleteComment(r.Context(), c.ID); err != nil {
		writeErr(w, r, err)
		return
	}
	// An author removing their own words is theirs to do and nobody's question later; a manager
	// removing someone else's is the one a person may ask about.
	if c.UserID != p.UserID {
		h.event(r, "comment.delete", "comment", c.ID, map[string]any{"author": c.UserID, "site": site.Slug})
	}
	w.WriteHeader(http.StatusNoContent)
}

// myBookmarks lists the caller's own bookmarked sites, newest bookmark first. It is the caller's
// alone: the user id the store filters on is the principal's, never a parameter, so there is no
// spelling of this request that reads someone else's bookmarks. The listing is filtered to what the
// caller may still see, so a bookmark on a site later made private drops out of it rather than
// naming a site they can no longer open.
func (h *handlers) myBookmarks(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	opts, ok := pageOptions(w, r)
	if !ok {
		return
	}
	// An admin sees every site, so filtering their listing would only cost a clause.
	if !p.Admin {
		opts.VisibleTo = p.UserID
	}
	page, err := h.Store.Social().ListBookmarked(r.Context(), p.UserID, opts)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, PageRepr[SiteRepr]{Items: h.repr(r).sites(r.Context(), page.Items), NextCursor: page.NextCursor})
}
