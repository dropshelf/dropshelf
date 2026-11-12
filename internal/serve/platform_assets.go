package serve

// Uploaded assets (design 2026-10-04 sections 16 and 17). Every visitor who can open a drop can upload,
// and files are served from the drop's own origin, so what is stored is decided with that in mind:
// the type is sniffed when it would render inline, the name is only ever written into a header
// through RFC 5987 encoding, and every response is sandboxed.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/diskcache"
	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

const (
	assetsPath       = "/_dropshelf/assets"
	sniffBytes       = 512
	filenameMaxBytes = 255
	// abandonTimeout bounds the cleanup of a failed upload, which runs after the request's own
	// context has usually ended.
	abandonTimeout = 30 * time.Second
	// maxUploadsPerMember bounds one member's uploads in flight on a drop, so slow bodies cannot hold
	// the drop's whole reservation; maxUploadsPerAccount bounds them across drops, so one account
	// cannot hold the replica's slots. maxUploadsPerReplica bounds the replica's, so concurrent bodies
	// cannot fill its spool.
	maxUploadsPerMember  = 2
	maxUploadsPerAccount = 4
	maxUploadsPerReplica = 16
	uploadRetryAfter     = "5"
)

// uploadIdleTimeout cuts off a body that stops sending; server.timeouts.upload bounds the whole of
// it. A variable so the tests can shorten it.
var uploadIdleTimeout = 30 * time.Second

var inlineImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/avif": true}

// inlineType reports whether a stored type renders in the page: the listed images, audio and video.
// Everything else downloads.
func inlineType(mt string) bool {
	return inlineImages[mt] || strings.HasPrefix(mt, "audio/") || strings.HasPrefix(mt, "video/")
}

// sniffedImages are the image types http.DetectContentType recognises. A file declared as one of them
// must sniff as exactly that; an image type the sniffer does not know, such as AVIF, keeps its
// declaration on a sniff of unknown binary.
var sniffedImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// storedType is the type a file is stored and served with. A declared type that would render inline
// is checked against the first bytes: when the sniff names anything else, the file is stored as
// application/octet-stream and so always downloads. Audio and video are one family here, because they
// share their containers and the sniffer names a WebM or MP4 by its video type. Text, HTML included,
// is always recognised as text. A type that never renders inline is stored as declared: it is served
// as an attachment whatever it is.
func storedType(declared string, head []byte) string {
	const fallback = "application/octet-stream"
	mt, _, err := mime.ParseMediaType(declared)
	if err != nil || mt == "" || !strings.Contains(mt, "/") {
		return fallback
	}
	if !inlineType(mt) {
		return mt
	}
	sniffed, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	media := func(t string) bool { return strings.HasPrefix(t, "audio/") || strings.HasPrefix(t, "video/") }
	switch {
	case sniffed == mt:
		return mt
	case !media(mt):
		// An image.
		if sniffed == fallback && !sniffedImages[mt] {
			return mt
		}
	case sniffed == fallback, sniffed == "application/ogg", media(sniffed):
		return mt // the sniffer does not know every container; audio/mpeg sniffed for audio/mp3
	}
	return fallback
}

// invisibles are the format characters that only hide text: zero width space, word joiner and the
// invisible operators, and the byte order mark.
var invisibles = map[rune]bool{0x200B: true, 0x2060: true, 0x2061: true, 0x2062: true, 0x2063: true, 0x2064: true, 0xFEFF: true}

// sanitizeName turns the X-Dropshelf-Filename header into a name safe to store and show: percent-
// decoded, the last path segment only, no invisible characters, no leading dots or spaces, at most 255 bytes cut
// on a rune boundary, and "file" when nothing is left.
func sanitizeName(raw string) string {
	if dec, err := url.PathUnescape(raw); err == nil {
		raw = dec
	}
	raw = strings.ToValidUTF8(raw, "")
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	// Control characters, line and paragraph separators, the bidirectional controls and the
	// invisibles: a right-to-left override would show evil\u202egpj.exe as evilexe.jpg. The joiners
	// stay, because they are spelling: Persian needs the ZWNJ, emoji sequences the ZWJ.
	raw = strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp, unicode.Bidi_Control) || invisibles[r] {
			return -1
		}
		return r
	}, raw)
	for {
		t := strings.TrimLeft(strings.TrimSpace(raw), ".")
		if t == raw {
			break
		}
		raw = t
	}
	for len(raw) > filenameMaxBytes {
		_, size := utf8.DecodeLastRuneInString(raw)
		raw = raw[:len(raw)-size]
	}
	if raw == "" {
		return "file"
	}
	return raw
}

// assetRepr is the representation every files route answers. url is relative, so it works on the
// drop's own host and on a version host alike.
func assetRepr(f *store.Asset) map[string]any {
	return map[string]any{"id": f.ID, "url": assetsPath + "/" + f.ID, "name": f.Name, "type": f.ContentType,
		"size": f.Size, "createdBy": f.CreatedBy, "createdAt": f.CreatedAt.UTC().Format(time.RFC3339Nano)}
}

// files wraps a files route with the switch.
func (p *Platform) assets(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !p.Cfg.AssetsEnabled {
			WriteProblem(w, r, http.StatusNotFound, "Not found", "this instance does not enable uploaded assets")
			return
		}
		h(w, r)
	}
}

func (p *Platform) assetRateLimited(w http.ResponseWriter, r *http.Request, pr platformRequest) bool {
	ok, wait := p.assetLimiter.allow(pr.drop.ID + "|" + pr.principal.UserID)
	if ok {
		return false
	}
	p.refused(http.StatusTooManyRequests)
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	WriteProblem(w, r, http.StatusTooManyRequests, "Too many file writes", "writesPerMinutePerMember for files is reached; wait for the next minute.")
	return true
}

// upload takes the file as the request body (design 2026-10-04 section 16.1): refusals that need no
// body first, then a reservation of the declared size against the drop's cap, then the body to a spool
// file, then the spool file to the blob store, then the ready flag. Anything that fails after the
// reservation gives it back. The spool keeps the replica's memory flat: every driver gets a body that
// seeks, which the S3 driver would otherwise read whole into memory.
func (p *Platform) upload(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	if r.ContentLength < 0 {
		WriteProblem(w, r, http.StatusLengthRequired, "Length required", "Send the file with a Content-Length.")
		return
	}
	// The refusals that cost nothing come first, so a client hammering the route costs no query.
	if p.assetRateLimited(w, r, pr) {
		return
	}
	done, ok := p.takeUploadSlot(w, r, pr)
	if !ok {
		return
	}
	defer done()
	lim, err := limits.For(r.Context(), p.Store, pr.drop.ID, p.Cfg.Defaults)
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	if r.ContentLength > lim.MaxAssetSize {
		p.refused(http.StatusRequestEntityTooLarge)
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "File too large", "An asset on this drop is at most "+strconv.FormatInt(lim.MaxAssetSize, 10)+" bytes.")
		return
	}
	in, bodyDone := p.deadlines(w, r.Body, r.ContentLength)

	size := r.ContentLength
	head := make([]byte, min(int64(sniffBytes), size))
	if _, err := io.ReadFull(in, head); err != nil {
		WriteProblem(w, r, http.StatusBadRequest, "Incomplete body", "The body ended before Content-Length bytes.")
		return
	}
	f := &store.Asset{DropID: pr.drop.ID, ID: ulid.Make().String(), Name: sanitizeName(r.Header.Get("X-Dropshelf-Filename")),
		ContentType: storedType(r.Header.Get("Content-Type"), head), Size: size, Status: store.AssetPending,
		CreatedBy: pr.principal.UserID, CreatedAt: p.Now()}
	if err := p.Store.Assets().Reserve(r.Context(), f, lim.MaxAssetBytes); err != nil {
		var qe *store.QuotaExceeded
		if errors.As(err, &qe) {
			p.refused(http.StatusInsufficientStorage)
			p.wrote("asset.upload", err)
			used, uerr := p.Store.Assets().Usage(r.Context(), f.DropID)
			detail := "This drop's assets quota is full."
			if uerr == nil {
				detail = "This drop's assets use " + strconv.FormatInt(used, 10) + " of " + strconv.FormatInt(lim.MaxAssetBytes, 10) + " bytes, and this one is " + strconv.FormatInt(size, 10) + "."
			}
			WriteProblem(w, r, http.StatusInsufficientStorage, "Quota full", detail+" Delete assets, or ask an admin to raise the drop's limit.")
			return
		}
		p.storeFailure(w, r, err)
		return
	}
	key := deploy.AssetKey(f.DropID, f.ID)
	spool, err := os.CreateTemp(p.Cfg.SpoolDir, "file-*")
	if err != nil {
		p.abandon(f, key)
		p.Log.Error("upload spool file could not be created", "dir", p.Cfg.SpoolDir, "error", err)
		WriteProblem(w, r, http.StatusServiceUnavailable, "Unavailable", "The upload could not be stored; try again.")
		return
	}
	defer func() {
		// The spool file is scratch: a failure to close or remove it changes nothing for the client.
		_ = spool.Close()
		_ = os.Remove(spool.Name())
	}()
	hash := sha256.New()
	body := &countingBody{r: io.MultiReader(bytes.NewReader(head), in)}
	// One byte more than declared is read, so a longer body is caught as well as a shorter one. On a
	// real connection idleBody and net/http already stop at the length; a direct handler call does not.
	n, err := io.Copy(io.MultiWriter(spool, hash), io.LimitReader(body, size+1))
	bodyDone()
	if body.err != nil || (err == nil && n != size) {
		p.abandon(f, key)
		WriteProblem(w, r, http.StatusBadRequest, "Incomplete body", "The body did not match its Content-Length.")
		return
	}
	if err == nil {
		_, err = spool.Seek(0, io.SeekStart)
	}
	if err == nil {
		err = p.Blob.Put(r.Context(), key, spool, size, blob.PutOptions{ContentType: f.ContentType})
	}
	swept := false
	if err == nil {
		err = p.Store.Assets().MarkReady(r.Context(), f.DropID, f.ID, hex.EncodeToString(hash.Sum(nil)))
		swept = errors.Is(err, store.ErrNotFound)
	}
	if err != nil {
		p.abandon(f, key)
		p.wrote("asset.upload", err)
		if swept {
			// The reaper released the reservation as stale while the body was still arriving.
			WriteProblem(w, r, http.StatusConflict, "Upload too slow", "The upload took longer than the server keeps a reservation. Upload it again.")
			return
		}
		p.storeFailure(w, r, err)
		return
	}
	p.wrote("asset.upload", nil)
	if p.Metrics != nil {
		p.Metrics.PlatformAssetBytes(size)
	}
	f.Status = store.AssetReady
	writeJSON(w, http.StatusCreated, assetRepr(f))
}

// deadlines bounds the upload on its connection: the whole of it by server.timeouts.upload, and each
// read of the body by uploadIdleTimeout, so a body that stops sending gives its slot and its
// reservation back early. Socket deadlines, so the real clock, never p.Now: a test clock behind the
// wall clock would set them in the past. done lifts the read deadline once the body is in: net/http
// reads ahead on the connection from then on, and a deadline firing there would cancel the request
// while the file is being stored.
func (p *Platform) deadlines(w http.ResponseWriter, body io.Reader, size int64) (in io.Reader, done func()) {
	if p.Cfg.UploadTimeout <= 0 {
		return body, func() {}
	}
	rc := http.NewResponseController(w)
	end := time.Now().Add(p.Cfg.UploadTimeout)
	if rc.SetWriteDeadline(end) != nil {
		return body, func() {} // not a connection this server owns, as in a test's recorder
	}
	return &idleBody{r: body, rc: rc, end: end, left: size}, func() { _ = rc.SetReadDeadline(time.Time{}) }
}

// idleBody moves the read deadline forward before every read, never past the upload's end, and stops
// touching the connection once the declared length has arrived.
type idleBody struct {
	r    io.Reader
	rc   *http.ResponseController
	end  time.Time
	left int64
}

func (b *idleBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	next := time.Now().Add(uploadIdleTimeout)
	if next.After(b.end) {
		next = b.end
	}
	_ = b.rc.SetReadDeadline(next)
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

// takeUploadSlot admits an upload under the member's, the account's and the replica's in-flight
// bounds, or writes the refusal. done gives the slot back.
func (p *Platform) takeUploadSlot(w http.ResponseWriter, r *http.Request, pr platformRequest) (done func(), ok bool) {
	member, account := pr.drop.ID+"|"+pr.principal.UserID, "|"+pr.principal.UserID
	p.inFlightMu.Lock()
	defer p.inFlightMu.Unlock()
	if p.inFlight[member] >= maxUploadsPerMember || p.inFlight[account] >= maxUploadsPerAccount {
		p.refused(http.StatusTooManyRequests)
		w.Header().Set("Retry-After", uploadRetryAfter)
		WriteProblem(w, r, http.StatusTooManyRequests, "Too many uploads at once", "Wait for one of your uploads to finish.")
		return nil, false
	}
	slots := p.uploadSlots
	select {
	case slots <- struct{}{}:
	default:
		w.Header().Set("Retry-After", uploadRetryAfter)
		WriteProblem(w, r, http.StatusServiceUnavailable, "Busy", "This server is taking as many uploads as it can; try again shortly.")
		return nil, false
	}
	p.inFlight[member]++
	p.inFlight[account]++
	return func() {
		p.inFlightMu.Lock()
		defer p.inFlightMu.Unlock()
		for _, k := range []string{member, account} {
			if p.inFlight[k]--; p.inFlight[k] == 0 {
				delete(p.inFlight, k)
			}
		}
		<-slots
	}, true
}

// countingBody counts what the request body gave and keeps the first error other than EOF, so a
// failed copy to the spool can be told apart: the client's body, or the spool's disk.
type countingBody struct {
	r   io.Reader
	n   int64
	err error
}

func (c *countingBody) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	if err != nil && err != io.EOF && c.err == nil {
		c.err = err
	}
	return n, err
}

// abandon undoes a reservation whose upload failed, in the order the reaper uses: the pending row
// and its bytes first, then the object, so a row is never left pointing at an object that is gone. A
// row that is no longer pending either became ready, when MarkReady committed but its answer was
// lost, and keeps its object; or was taken by the reaper, and the object this upload may have written
// after the reaper's delete goes now. It runs on a fresh context, because the request's is usually
// what failed. If the release fails, the row stays pending and the reaper's files step sweeps it.
func (p *Platform) abandon(f *store.Asset, key string) {
	ctx, cancel := context.WithTimeout(context.Background(), abandonTimeout)
	defer cancel()
	err := p.Store.Assets().ReleasePending(ctx, f.DropID, f.ID)
	if errors.Is(err, store.ErrNotFound) {
		if _, gerr := p.Store.Assets().Get(ctx, f.DropID, f.ID); !errors.Is(gerr, store.ErrNotFound) {
			return // ready after all, or unknown: the object stays
		}
		err = nil
	}
	if err != nil {
		p.Log.Warn("abandoned upload's reservation could not be released; the reaper will", "drop", f.DropID, "file", f.ID, "error", err)
		return
	}
	if err := p.Blob.Delete(ctx, []string{key}); err != nil {
		p.Log.Warn("abandoned upload's object could not be deleted; the drop's purge will", "drop", f.DropID, "file", f.ID, "error", err)
	}
}

// assetCSP is sent on every file response. sandbox gives a document opened straight from the URL an
// opaque origin, so an HTML or SVG file a visitor uploaded can run nothing as the drop; the rest lets
// an image, audio or video file render on its own; frame-ancestors keeps another drop from framing it.
const assetCSP = "sandbox; default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'"

// readyAsset answers the ready file the path names, or writes the 404 and answers nil. A pending file
// is not there yet.
func (p *Platform) readyAsset(w http.ResponseWriter, r *http.Request) *store.Asset {
	pr := platformRequestFrom(r.Context())
	f, err := p.Store.Assets().Get(r.Context(), pr.drop.ID, r.PathValue("id"))
	if err == nil && f.Status != store.AssetReady {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "No asset with this id.")
		return nil
	}
	if err != nil {
		p.storeFailure(w, r, err)
		return nil
	}
	return f
}

// rfc5987 percent-encodes a name for the filename* parameter, leaving only the attr-char set as is.
func rfc5987(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x80 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0) {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
	}
	return b.String()
}

// asciiName is the plain filename beside filename*, for clients that read only the first: every
// character outside printable ASCII, and the quote and backslash a quoted string would need escaped,
// is an underscore.
func asciiName(name string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
}

// assetContent serves the bytes (design 2026-10-04 section 17). Access was decided for this request, so
// a revalidation from a visitor who has lost the drop is refused like any other: no-cache rather than
// a max-age, and the 304 is answered only after the check.
func (p *Platform) assetContent(w http.ResponseWriter, r *http.Request) {
	f := p.readyAsset(w, r)
	if f == nil {
		return
	}
	h := w.Header()
	etag := `"` + f.SHA256 + `"`
	h.Set("Cache-Control", "private, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", assetCSP)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		h.Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	key := deploy.AssetKey(f.DropID, f.ID)
	var body io.ReadSeekCloser
	if p.OpenFile != nil {
		rd, err := p.OpenFile(r.Context(), key, f.Size, f.SHA256)
		if err == nil {
			body = rd
		} else if !errors.Is(err, diskcache.ErrCache) {
			p.blobFailure(w, r, key, err)
			return
		}
	}
	if body == nil {
		// The row is the authority for size, so the reader never needs a Head to learn it.
		body = blob.NewRangeReader(r.Context(), p.Blob, key, f.Size)
	}
	// Both readers are read-only; their close reports nothing about the bytes sent.
	defer func() { _ = body.Close() }()
	// The file's own headers only once its bytes are in hand, so a failure's problem detail is not
	// saved under the file's name.
	h.Set("ETag", etag)
	h.Set("Content-Type", f.ContentType)
	if inlineType(f.ContentType) {
		h.Set("Content-Disposition", "inline")
	} else {
		h.Set("Content-Disposition", `attachment; filename="`+asciiName(f.Name)+`"; filename*=UTF-8''`+rfc5987(f.Name))
	}
	http.ServeContent(w, r, "", f.CreatedAt, body)
}

// blobFailure answers a file whose object could not be read: a 503, because the row says it is there.
func (p *Platform) blobFailure(w http.ResponseWriter, r *http.Request, key string, err error) {
	p.Log.Error("file object read failed", "key", key, "error", err)
	WriteProblem(w, r, http.StatusServiceUnavailable, "Unavailable", "The file could not be read; try again.")
}

func (p *Platform) assetInfo(w http.ResponseWriter, r *http.Request) {
	if f := p.readyAsset(w, r); f != nil {
		writeJSON(w, http.StatusOK, assetRepr(f))
	}
}

func (p *Platform) listAssets(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			WriteProblem(w, r, http.StatusBadRequest, "Bad limit", "limit is a whole number from 1 to 100.")
			return
		}
		limit = n
	}
	page, err := p.Store.Assets().List(r.Context(), pr.drop.ID, store.AssetQuery{CreatedBy: q.Get("createdBy"), Limit: limit, After: q.Get("after")})
	if errors.Is(err, store.ErrInvalidCursor) {
		WriteProblem(w, r, http.StatusBadRequest, "Bad cursor", "after is not a cursor this drop issued.")
		return
	}
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, assetRepr(&page.Items[i]))
	}
	var next any
	if page.Next != "" {
		next = page.Next
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next": next})
}

// deleteAsset removes a file for its uploader, or for anyone who can edit the drop, in the order
// abandon and the reaper use: the row and its bytes first, then the object. A failure in between
// leaves an object nothing points at, which the drop's purge removes, never a listed file without
// bytes; and of two racing deletes only one releases, so the bytes are freed once.
func (p *Platform) deleteAsset(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	f := p.readyAsset(w, r)
	if f == nil {
		return
	}
	if f.CreatedBy != pr.principal.UserID && !pr.editor {
		WriteProblem(w, r, http.StatusForbidden, "Forbidden", "Only the uploader, the drop's owner, an editor or an admin can delete this file.")
		return
	}
	if p.assetRateLimited(w, r, pr) {
		return
	}
	err := p.Store.Assets().Release(r.Context(), f.DropID, f.ID)
	if errors.Is(err, store.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "No asset with this id.")
		return
	}
	p.wrote("asset.delete", err)
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	// The row is gone, so the object goes even if the client hangs up now: its bytes would otherwise
	// stay stored and counted nowhere.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), abandonTimeout)
	defer cancel()
	key := deploy.AssetKey(f.DropID, f.ID)
	if err := p.Blob.Delete(dctx, []string{key}); err != nil {
		p.Log.Warn("deleted file's object could not be deleted; the drop's purge will", "key", key, "error", err)
	}
	w.WriteHeader(http.StatusNoContent)
}
