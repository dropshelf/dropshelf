package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The member profiles of design 2026-09-14 section 9. A profile is readable by any member, and the
// two things on it a member owns, the bio and the uploaded picture, are written only through the
// routes under /api/v1/me: there is no spelling of a request here that edits somebody else's.

// AvatarKey is the one object a member's picture lives at. Replaced in place: the hash in the URL
// is what makes a replacement a new address, so a fixed key needs no cleanup pass.
func AvatarKey(userID string) string { return "users/" + userID + "/avatar" }

// avatarTypes are the image types an avatar may be. Raster only, and the check is against the bytes
// rather than the declared type. SVG is absent deliberately: it is a script container, so a member
// who could store one under their own name would have stored a script that the avatar route hands
// back to every other member's browser.
var avatarTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true}

// avatarCacheControl is a year, and private. The private is the load-bearing half: a shared cache
// that stored one member's picture could hand it to another, and the route is authenticated
// precisely so that it cannot. The year is safe because the URL carries the hash, so a replaced
// picture is a new address and nothing has to expire.
const avatarCacheControl = "private, max-age=31536000"

// visibleTo is the listing filter for this caller: none for an admin, who sees every drop, and their
// own id otherwise, which is what restricts a listing to public drops, their own, and restricted
// drops shared with them.
func visibleTo(p auth.Principal) string {
	if p.Admin {
		return ""
	}
	return p.UserID
}

// getUser is a member's public profile. dropCount is counted under the asking member's visibility,
// not the profile owner's, so it agrees with the list at /drops under it rather than announcing the
// existence of private drops the caller cannot open.
func (h *handlers) getUser(w http.ResponseWriter, r *http.Request) {
	u, err := h.Store.Users().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	p := principal(r)
	// The count is a walk of everything the caller may see; drops per member are few, and one count
	// that disagrees with the list under it would be worse than one larger read.
	n := 0
	opts := store.ListOptions{Limit: maxLimit, VisibleTo: visibleTo(p)}
	for {
		page, err := h.Store.Drops().ListByOwner(r.Context(), u.ID, opts)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		n += len(page.Items)
		if page.NextCursor == "" {
			break
		}
		opts.Cursor = page.NextCursor
	}
	writeJSON(w, http.StatusOK, ProfileRepr{ID: u.ID, Email: u.Email, Name: u.Name, Picture: u.Picture,
		Admin: u.IsAdmin, AvatarURL: avatarURL(u), Bio: u.Bio, DropCount: n, CreatedAt: u.CreatedAt})
}

// listUserDrops is one member's drops as the caller may see them (D30). The user row is read first so
// that an unknown id is a 404 rather than an empty page, which would otherwise read as "that member
// has no drops".
func (h *handlers) listUserDrops(w http.ResponseWriter, r *http.Request) {
	u, err := h.Store.Users().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	opts, ok := pageOptions(w, r)
	if !ok {
		return
	}
	opts.Query = r.URL.Query().Get("q")
	opts.Types = typesQuery(r.URL.Query())
	opts.VisibleTo = visibleTo(principal(r))
	page, err := h.Store.Drops().ListByOwner(r.Context(), u.ID, opts)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, PageRepr[DropRepr]{Items: h.repr(r).drops(r.Context(), page.Items), NextCursor: page.NextCursor})
}

// patchMe writes the caller's bio and nothing else. The text is trimmed and capped in bytes, because
// the cap is a storage bound and not a typography rule; GET /api/v1/instance carries the same number
// as profiles.maxBioBytes. The length check is the only thing that enforces the cap: the reader above
// it is sized by jsonTextLimit so that it can never truncate a body the cap would have accepted,
// which a body of escaped non-ASCII text at the cap otherwise is.
func (h *handlers) patchMe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Bio *string `json:"bio"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, jsonTextLimit(h.MaxBioBytes))).Decode(&body); err != nil || body.Bio == nil {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid body", `Expected {"bio": "text"}.`)
		return
	}
	bio := strings.TrimSpace(*body.Bio)
	if len(bio) > h.MaxBioBytes {
		WriteProblem(w, r, http.StatusBadRequest, "Bio too long", "bio is at most "+strconv.Itoa(h.MaxBioBytes)+" bytes.")
		return
	}
	if hasDisallowedControl(bio) {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid bio",
			"bio must not contain control characters; a newline, a carriage return and a tab are the exceptions.")
		return
	}
	p := principal(r)
	if err := h.Store.Users().SetProfile(r.Context(), p.UserID, bio); err != nil {
		writeErr(w, r, err)
		return
	}
	u, err := h.Store.Users().Get(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, userRepr(u, p.Admin))
}

// tooLarge is the one answer both size gates give, so a client sees the same number whether the
// declared length or the body itself was what exceeded it.
func (h *handlers) tooLarge(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Image too large",
		"The limit is "+strconv.FormatInt(h.MaxAvatarBytes, 10)+" bytes.")
}

// putAvatar reads the whole image under the cap, checks that the bytes are what the header says,
// writes the object and only then the row, so a row never points at an object that is not there.
//
// The whole body is held in memory before anything is written, which is what lets the sniff decide
// before the object exists: a body that is refused leaves nothing behind in the bucket. The cap is
// what makes that safe, and it is two gates rather than one, because a declared Content-Length is
// worth refusing on before the bytes arrive and a request that declares nothing still has to be
// bounded.
func (h *handlers) putAvatar(w http.ResponseWriter, r *http.Request) {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !avatarTypes[mt] {
		WriteProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported media type", "Upload a PNG, JPEG or WebP image.")
		return
	}
	if r.ContentLength > h.MaxAvatarBytes {
		h.tooLarge(w, r)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.MaxAvatarBytes))
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			h.tooLarge(w, r)
			return
		}
		writeErr(w, r, err)
		return
	}
	// The sniff governs, not the header: a member who could declare one type and store another would
	// decide what type the avatar route later serves their bytes back as, which is the whole of the
	// defence that nosniff and the raster-only rule are the rest of.
	sniffed, _, err := mime.ParseMediaType(http.DetectContentType(data))
	if err != nil || sniffed != mt {
		WriteProblem(w, r, http.StatusBadRequest, "Image does not match its type",
			"The bytes look like "+sniffed+", not "+mt+".")
		return
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	p := principal(r)
	if err := h.Blob.Put(r.Context(), AvatarKey(p.UserID), bytes.NewReader(data), int64(len(data)), blob.PutOptions{ContentType: mt}); err != nil {
		writeErr(w, r, err)
		return
	}
	if err := h.Store.Users().SetAvatar(r.Context(), p.UserID, &hash, mt); err != nil {
		writeErr(w, r, err)
		return
	}
	u, err := h.Store.Users().Get(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, userRepr(u, p.Admin))
}

// deleteAvatar clears the row first and the object second, best effort: an object nothing points at
// is harmless and the next upload overwrites it, whereas a row pointing at an object that has gone
// would be a 404 from a URL the profile still advertises. Removing a picture that is not there is
// still a 204, so a client that retries after a dropped answer sees the same thing twice.
func (h *handlers) deleteAvatar(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if err := h.Store.Users().SetAvatar(r.Context(), p.UserID, nil, ""); err != nil {
		writeErr(w, r, err)
		return
	}
	if err := h.Blob.Delete(r.Context(), []string{AvatarKey(p.UserID)}); err != nil {
		h.logger().Warn("avatar object not removed", "user", p.UserID, "error", err)
	}
	w.WriteHeader(http.StatusNoContent)
}

// getAvatar streams the object with the row's type. It sits behind auth.Require like every other
// route here, so a picture is a member's to see and not the internet's, and the hash is both the
// ETag and the URL's cache key.
func (h *handlers) getAvatar(w http.ResponseWriter, r *http.Request) {
	u, err := h.Store.Users().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if u.AvatarHash == nil {
		writeErr(w, r, store.ErrNotFound)
		return
	}
	etag := `"` + *u.AvatarHash + `"`
	hdr := w.Header()
	// The validator and the year-long cache are written only on an answer that is about the picture:
	// the not-modified one here, and the one carrying the bytes below. Neither runs before the blob
	// read, and that is the point. A failure of that read is written by the problem writer, which
	// leaves the response headers it finds alone, so headers set up here would be inherited by the
	// 404 and the 500. A store that hiccupped once would then have that failure cached for a year
	// against a URL that changes only when the picture does, and the member's picture would stay
	// broken with no recovery short of clearing the cache. An error keeps SecurityHeaders' private,
	// no-store instead, which is what every other failing route answers with.
	if r.Header.Get("If-None-Match") == etag {
		hdr.Set("ETag", etag)
		hdr.Set("Cache-Control", avatarCacheControl)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	obj, err := h.Blob.Get(r.Context(), AvatarKey(u.ID), blob.GetOptions{})
	if errors.Is(err, blob.ErrNotFound) {
		writeErr(w, r, store.ErrNotFound)
		return
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	defer func() { _ = obj.Body.Close() }()
	hdr.Set("ETag", etag)
	// SecurityHeaders has already set private, no-store on this response; the Set replaces it, as the
	// discovery routes replace it with their public value.
	hdr.Set("Cache-Control", avatarCacheControl)
	// SecurityHeaders already sets nosniff on every response, so this restates rather than adds. It
	// is restated here because this is the one route that hands back bytes a member supplied, and the
	// header is what stops a browser deciding for itself what those bytes are: a reader of this
	// handler should not have to go and check that something above it is still setting it.
	hdr.Set("X-Content-Type-Options", "nosniff")
	// The type is the row's and not the object's, because the row's is what the sniff at upload
	// agreed to. Content-Disposition is inline because this is a picture a page shows, and with
	// nosniff beside it a browser renders only what the declared type says.
	hdr.Set("Content-Type", u.AvatarType)
	hdr.Set("Content-Disposition", "inline")
	hdr.Set("Content-Length", strconv.FormatInt(obj.Size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, obj.Body)
}
