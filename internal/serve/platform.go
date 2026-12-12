package serve

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/bus"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

//go:embed platform_runtime/dropshelf.js
var platformAssets embed.FS

const (
	// PlatformPrefix is the reserved prefix every platform route lives under, the same one
	// internal/deploy refuses in uploads.
	PlatformPrefix = "/_dropshelf/"
	// ScriptPath is the client module, served without a credential (design section 3.2).
	ScriptPath = PlatformPrefix + "dropshelf.js"
	// AccessRequestPath is where the no-access page's button posts (design 2026-12-06).
	AccessRequestPath = PlatformPrefix + "access-request"
	maxUserLookup     = 100
)

// PlatformConfig is what the drop host is told about the platform APIs. Platform itself also holds
// Blob blob.Store, the store the handler serves drop files from, which serve.New hands NewPlatform
// beside the users repository: the avatar route (design 5.7) reads users/<id>/avatar from it. The
// platform file imports errors, io, net/url, strconv and internal/blob for that route.
type PlatformConfig struct {
	DBEnabled                bool
	Limits                   store.DocLimits
	WritesPerMinutePerMember int
	PublicBaseURL            string
	Version                  string
	// Uploaded assets (design 2026-10-04 section 14): the switch, its own write rate, the instance
	// defaults package limits answers a drop's limits from (limits.For), and how long one upload's body
	// may take, the control plane's zip upload timeout. SpoolDir is where a body is written before it
	// is stored, server.spoolDir; empty is the system's temporary directory.
	AssetsEnabled                 bool
	AssetWritesPerMinutePerMember int
	Defaults                      limits.Defaults
	UploadTimeout                 time.Duration
	SpoolDir                      string
	// The comments widget on a drop's own address: the switch, and how many comment writes one member
	// may make per minute (platform.comments).
	CommentsEnabled                 bool
	CommentWritesPerMinutePerMember int
}

// Platform serves every route under PlatformPrefix that needs a credential: the identity routes and
// the drop database (design section 5). It runs after the drop host has authenticated the visitor,
// resolved the drop, decided visibility and, on a version host, management; what it is handed in
// the request's context is the outcome of all four.
type Platform struct {
	Cfg   PlatformConfig
	Store store.Store
	Users store.UserRepo
	Now   func() time.Time
	Log   *slog.Logger
	// Blob is the store the drop host serves files from, which serve.New hands the platform: the
	// avatar route reads users/<id>/avatar from it.
	Blob blob.Store
	// OpenFile opens a file's object through the drop host's disk cache; diskcache.ErrCache sends the
	// read to Blob instead. serve.New sets it; nil reads every file from Blob.
	OpenFile func(ctx context.Context, key string, size int64, sha256 string) (io.ReadSeekCloser, error)
	// Bus is the replica's realtime fan-out, nil when realtime is not wired; Heartbeat is the stream
	// interval; Draining closes when the server starts its drain, which ends every stream at once.
	Bus       *bus.Bus
	Heartbeat time.Duration
	Draining  <-chan struct{}
	// Connectors runs a drop's queries (connectors design 2026-10-26 section 9); nil, with no Runner,
	// is connectors off and the route answers 404. Runner stands in for it in tests.
	Connectors *connector.Runtime
	Runner     ConnectorRunner
	// Comments is the comment operations of the control plane, which the comments routes hand each
	// request to once the drop host has decided who the visitor is and which drop this is; nil, with
	// Cfg.CommentsEnabled off, is the routes answering 404. internal/server fills it from the API.
	Comments *CommentOps
	// Metrics counts writes and the refusals an operator watches (design section 8.2); nil counts
	// nothing.
	Metrics PlatformMetrics

	mux          *http.ServeMux
	scheme       string
	limiter      *writeLimiter
	assetLimiter *writeLimiter
	// commentLimiter is the comment writes' own rate, apart from the database's.
	commentLimiter *writeLimiter
	// uploadSlots bounds this replica's uploads in flight; inFlight counts each member's, by drop.
	uploadSlots chan struct{}
	inFlightMu  sync.Mutex
	inFlight    map[string]int
	script      []byte
}

// PlatformMetrics is the part of the server's metrics the platform writes to: every write by op and
// outcome (ok, refused, error), and the refusals 413, 429 and 507 by status.
type PlatformMetrics interface {
	PlatformWrite(op, result string)
	PlatformRefusal(status int)
	// PlatformAssetBytes counts the bytes of an asset upload the platform accepted.
	PlatformAssetBytes(n int64)
}

// platformRequest is what the drop host established before dispatching. check re-decides, on a
// stream's heartbeat, whether the request would still be served (design section 8.6).
type platformRequest struct {
	drop      *store.Drop
	principal auth.Principal
	editor    bool
	preview   bool
	// deployID is the version this request is served from: the preview address's version, or the
	// drop's live one.
	deployID string
	check    func(ctx context.Context) StreamVerdict
}

type platformKey struct{}

func withPlatformRequest(ctx context.Context, pr platformRequest) context.Context {
	return context.WithValue(ctx, platformKey{}, pr)
}

func platformRequestFrom(ctx context.Context) platformRequest {
	pr, _ := ctx.Value(platformKey{}).(platformRequest)
	return pr
}

func NewPlatform(cfg PlatformConfig, st store.Store, now func() time.Time, log *slog.Logger) *Platform {
	p := &Platform{Cfg: cfg, Store: st, Users: st.Users(), Now: now, Log: quietCancel(log), mux: http.NewServeMux(), scheme: "https"}
	if u, err := url.Parse(cfg.PublicBaseURL); err == nil && u.Scheme != "" {
		p.scheme = u.Scheme
	}
	p.limiter = newWriteLimiter(cfg.WritesPerMinutePerMember, now)
	p.assetLimiter = newWriteLimiter(cfg.AssetWritesPerMinutePerMember, now)
	p.commentLimiter = newWriteLimiter(cfg.CommentWritesPerMinutePerMember, now)
	p.uploadSlots = make(chan struct{}, maxUploadsPerReplica)
	p.inFlight = map[string]int{}
	// The database's default byte cap is the instance's one, whoever built the config.
	if p.Cfg.Defaults.MaxDocBytes == 0 {
		p.Cfg.Defaults.MaxDocBytes = cfg.Limits.MaxBytesPerDrop
	}
	b, err := platformAssets.ReadFile("platform_runtime/dropshelf.js")
	if err != nil {
		panic("serve: embedded client module: " + err.Error()) // the go:embed directive names the file
	}
	p.script = b
	p.mux.HandleFunc("GET "+mePath, p.me)
	p.mux.HandleFunc("GET /_dropshelf/users", p.users)
	p.mux.HandleFunc("GET /_dropshelf/avatar/{id}", p.avatar)
	p.mux.HandleFunc("GET /_dropshelf/db/{collection}", p.db(p.list))
	p.mux.HandleFunc("POST /_dropshelf/db/{collection}", p.db(p.create))
	p.mux.HandleFunc("GET /_dropshelf/db/{collection}/_events", p.db(p.events))
	p.mux.HandleFunc("GET /_dropshelf/db/{collection}/{id}", p.db(p.get))
	p.mux.HandleFunc("PATCH /_dropshelf/db/{collection}/{id}", p.db(p.patch))
	p.mux.HandleFunc("PUT /_dropshelf/db/{collection}/{id}", p.db(p.put))
	p.mux.HandleFunc("DELETE /_dropshelf/db/{collection}/{id}", p.db(p.delete))
	p.mux.HandleFunc("POST /_dropshelf/assets", p.assets(p.upload))
	p.mux.HandleFunc("GET /_dropshelf/assets", p.assets(p.listAssets))
	p.mux.HandleFunc("GET /_dropshelf/assets/{id}", p.assets(p.assetContent))
	p.mux.HandleFunc("GET /_dropshelf/assets/{id}/info", p.assets(p.assetInfo))
	p.mux.HandleFunc("DELETE /_dropshelf/assets/{id}", p.assets(p.deleteAsset))
	p.mux.HandleFunc("GET /_dropshelf/limits", p.limitsRoute)
	p.mux.HandleFunc("GET /_dropshelf/connect/{source}/{query}", p.connect)
	p.addCommentRoutes()
	p.mux.HandleFunc("/_dropshelf/", func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
	})
	return p
}

// routeLabels are the metrics labels of the platform routes, a bounded set keyed by mux pattern.
var routeLabels = map[string]string{
	"GET /_dropshelf/me":                       "platform.me",
	"GET /_dropshelf/users":                    "platform.users",
	"GET /_dropshelf/avatar/{id}":              "platform.avatar",
	"GET /_dropshelf/db/{collection}":          "platform.db.list",
	"POST /_dropshelf/db/{collection}":         "platform.db.create",
	"GET /_dropshelf/db/{collection}/_events":  "platform.db.events",
	"GET /_dropshelf/db/{collection}/{id}":     "platform.db.get",
	"PATCH /_dropshelf/db/{collection}/{id}":   "platform.db.patch",
	"PUT /_dropshelf/db/{collection}/{id}":     "platform.db.put",
	"DELETE /_dropshelf/db/{collection}/{id}":  "platform.db.delete",
	"GET /_dropshelf/limits":                   "platform.limits",
	"GET /_dropshelf/connect/{source}/{query}": "platform.connect",
	"POST /_dropshelf/assets":                  "platform.assets.upload",
	"GET /_dropshelf/assets":                   "platform.assets.list",
	"GET /_dropshelf/assets/{id}":              "platform.assets.get",
	"GET /_dropshelf/assets/{id}/info":         "platform.assets.info",
	"DELETE /_dropshelf/assets/{id}":           "platform.assets.delete",
}

func init() {
	for pattern, label := range commentRouteLabels {
		routeLabels[pattern] = label
	}
}

// RouteLabel is the drop host's metrics route: the constant drop for every static request, and one
// of a bounded set of names for a platform route. Drop hosts serve arbitrary paths, so anything
// derived from the URL would grow a histogram per file and never shrink; the server hands this to
// the metrics middleware for the drop tree.
func RouteLabel(r *http.Request) string {
	if r.URL.Path == ScriptPath {
		return "platform.script" // answered before the mux, so it carries no pattern
	}
	if r.URL.Path == AccessRequestPath {
		return "platform.access_request" // answered before the mux too
	}
	if r.URL.Path == CommentsScriptPath {
		return "platform.comments_script" // and so is the comments widget's script
	}
	if strings.HasPrefix(r.URL.Path, FontsPrefix) {
		return "platform.fonts" // and so are the fonts
	}
	if r.Pattern == "" {
		return "drop"
	}
	if l, ok := routeLabels[r.Pattern]; ok {
		return l
	}
	return "platform.other"
}

// serve is the dispatch. The three same-origin checks of design section 9 come first, because they
// are about the request and not the route. The mux sets its pattern on the request copy, which is
// copied back so the metrics middleware outside reads it.
func (p *Platform) serve(w http.ResponseWriter, r *http.Request, pr platformRequest) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" && !assetNavigation(r) {
		WriteProblem(w, r, http.StatusForbidden, "Cross-origin request rejected", "Platform routes are same-origin only.")
		return
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		if o := r.Header.Get("Origin"); o != "" && !strings.EqualFold(o, p.scheme+"://"+r.Host) {
			WriteProblem(w, r, http.StatusForbidden, "Cross-origin request rejected", "Origin must be this drop's own.")
			return
		}
		// The one write whose body is not JSON is an upload, whose body is the file (design 2026-10-04
		// section 16). The Origin and Sec-Fetch-Site checks above are what stop a cross-site form, and
		// they have already run.
		if r.Method != http.MethodDelete && (r.Method != http.MethodPost || r.URL.Path != assetsPath) {
			if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
				WriteProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported media type", "A write's body is application/json.")
				return
			}
		}
	}
	r2 := r.WithContext(withPlatformRequest(r.Context(), pr))
	p.mux.ServeHTTP(w, r2)
	r.Pattern = r2.Pattern
}

// assetNavigation is a top-level navigation to a file's bytes (a frame or an embed navigates too, but
// to another destination), a link followed from a chat or an
// email. It is let past the cross-site check: the visitor's own browser asked for the page, another
// site can read nothing of the answer, and the answer is sandboxed (design 2026-10-04 section 17).
func assetNavigation(r *http.Request) bool {
	id, ok := strings.CutPrefix(r.URL.Path, assetsPath+"/")
	return ok && id != "" && !strings.Contains(id, "/") && (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
}

// serveScript answers ScriptPath: the module, cached for five minutes and versioned by the build.
func (p *Platform) serveScript(w http.ResponseWriter, r *http.Request) {
	etag := `"` + p.Cfg.Version + `"`
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(p.script)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(p.script)
}

// personRepr and meRepr are the identity spec's shapes (design 5.2 and 5.6): a member as a drop may
// label them, and the visitor's own row minus bio. avatarUrl is null, never absent, so a drop's
// `avatarUrl ?? picture` is one expression; picture is absent when the provider gave none, as on
// the dashboard's UserRepr.
type personRepr struct {
	Name      string  `json:"name"`
	Picture   string  `json:"picture,omitempty"`
	AvatarURL *string `json:"avatarUrl"`
}

// mePath is the route that tells a page who its visitor is.
const mePath = "/_dropshelf/me"

type meRepr struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	personRepr
	Admin bool `json:"admin"`
	// CanEdit is whether the visitor may change what other members stored in this drop: its owner,
	// an editor or an admin. It is the decision the document and asset routes act on.
	CanEdit bool `json:"canEdit"`
}

// avatarURL is the uploaded avatar's address on this drop host, keyed by its hash, or nil.
func avatarURL(u *store.User) *string {
	if u.AvatarHash == nil {
		return nil
	}
	s := "/_dropshelf/avatar/" + url.PathEscape(u.ID) + "?v=" + url.QueryEscape(*u.AvatarHash)
	return &s
}

func person(u *store.User) personRepr {
	return personRepr{Name: u.Name, Picture: u.Picture, AvatarURL: avatarURL(u)}
}

func (p *Platform) me(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	u, err := p.Users.Get(r.Context(), pr.principal.UserID)
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, meRepr{ID: u.ID, Email: u.Email, personRepr: person(u), Admin: u.IsAdmin, CanEdit: pr.editor})
}

// users answers names and pictures for up to maxUserLookup ids, unknown ids left out (design 5.6).
func (p *Platform) users(w http.ResponseWriter, r *http.Request) {
	if !r.URL.Query().Has("id") {
		WriteProblem(w, r, http.StatusBadRequest, "No ids", "Give the ids as id=a,b: one id parameter, comma-separated.")
		return
	}
	ids := strings.Split(r.URL.Query().Get("id"), ",")
	if len(ids) > maxUserLookup {
		WriteProblem(w, r, http.StatusBadRequest, "Too many ids", "At most 100 ids per request.")
		return
	}
	out := map[string]personRepr{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		u, err := p.Users.Get(r.Context(), id)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			p.storeFailure(w, r, err)
			return
		}
		out[u.ID] = person(u)
	}
	writeJSON(w, http.StatusOK, out)
}

// avatarKey mirrors api.AvatarKey: the one object the control plane's upload route writes for a
// member. It is spelled here rather than imported so that serve never depends on api; the demo
// scenario in the identity plan uploads through the API and reads through this route, which pins
// the two.
func avatarKey(userID string) string { return "users/" + userID + "/avatar" }

const avatarCacheControl = "private, max-age=31536000"

// avatar serves a member's uploaded avatar from this drop host (design 5.7): the same object, the
// same headers and the same year-long cache as the control plane's route, behind the visitor cookie,
// so an <img> on a drop is a same-origin request. Nothing about the picture is written before the
// blob read succeeds, for the reason the control plane's handler gives: a failure must never be
// cached for a year against an address that changes only when the picture does.
func (p *Platform) avatar(w http.ResponseWriter, r *http.Request) {
	u, err := p.Users.Get(r.Context(), r.PathValue("id"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		p.storeFailure(w, r, err)
		return
	}
	if err != nil || u.AvatarHash == nil {
		WriteProblem(w, r, http.StatusNotFound, "No such avatar", "This member has no uploaded avatar.")
		return
	}
	etag := `"` + *u.AvatarHash + `"`
	hdr := w.Header()
	if r.Header.Get("If-None-Match") == etag {
		hdr.Set("ETag", etag)
		hdr.Set("Cache-Control", avatarCacheControl)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	obj, err := p.Blob.Get(r.Context(), avatarKey(u.ID), blob.GetOptions{})
	if errors.Is(err, blob.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, "No such avatar", "This member has no uploaded avatar.")
		return
	}
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	defer func() { _ = obj.Body.Close() }()
	hdr.Set("ETag", etag)
	// Replaces the platform mux's no-store: the second cache exemption, beside the script.
	hdr.Set("Cache-Control", avatarCacheControl)
	hdr.Set("X-Content-Type-Options", "nosniff")
	// The row's type, not the object's: the row's is what the sniff at upload agreed to.
	hdr.Set("Content-Type", u.AvatarType)
	hdr.Set("Content-Disposition", "inline")
	hdr.Set("Content-Length", strconv.FormatInt(obj.Size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, obj.Body)
}

// db wraps a database route with the switch.
func (p *Platform) db(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !p.Cfg.DBEnabled {
			WriteProblem(w, r, http.StatusNotFound, "Not found", "this instance does not enable the drop database")
			return
		}
		h(w, r)
	}
}

func (p *Platform) storeFailure(w http.ResponseWriter, r *http.Request, err error) {
	p.Log.Error("platform store failure", "path", r.URL.Path, "error", err)
	w.Header().Set("Retry-After", "5")
	WriteProblem(w, r, http.StatusServiceUnavailable, "Temporarily unavailable", "The store could not be read right now. Try again in a moment.")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeLimiter is the per-(drop, member) write rate: a fixed one-minute window per replica, which
// is what design section 7 calls a guard against a runaway loop rather than an entitlement.
type writeLimiter struct {
	mu     sync.Mutex
	max    int
	now    func() time.Time
	window time.Time
	counts map[string]int
}

func newWriteLimiter(max int, now func() time.Time) *writeLimiter {
	return &writeLimiter{max: max, now: now, counts: map[string]int{}}
}

// allow counts one write and says whether it is within the minute's allowance, and how long until
// the window turns when it is not.
func (l *writeLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	minute := now.Truncate(time.Minute)
	if !minute.Equal(l.window) {
		l.window = minute
		l.counts = map[string]int{}
	}
	l.counts[key]++
	if l.counts[key] > l.max {
		return false, minute.Add(time.Minute).Sub(now)
	}
	return true, 0
}

// resetLimiter forgets every count; a test that changes the allowance calls it.
func (p *Platform) resetLimiter() { p.limiter = newWriteLimiter(p.Cfg.WritesPerMinutePerMember, p.Now) }

// resetAssetLimiter is resetLimiter for asset uploads and deletes.
func (p *Platform) resetAssetLimiter() {
	p.assetLimiter = newWriteLimiter(p.Cfg.AssetWritesPerMinutePerMember, p.Now)
}

// limitsRoute answers the drop's effective limits and usage (design 2026-10-04 section 14.1), so a
// page can check a file before sending it. A capability that is off is not in the answer.
func (p *Platform) limitsRoute(w http.ResponseWriter, r *http.Request) {
	pr := platformRequestFrom(r.Context())
	e, err := limits.For(r.Context(), p.Store, pr.drop.ID, p.Cfg.Defaults)
	if err != nil {
		p.storeFailure(w, r, err)
		return
	}
	out := map[string]any{}
	if p.Cfg.DBEnabled {
		u, err := p.Store.Docs().Usage(r.Context(), pr.drop.ID)
		if err != nil {
			p.storeFailure(w, r, err)
			return
		}
		out["db"] = map[string]any{"maxBytes": e.MaxDocBytes, "usedBytes": u.Bytes}
	}
	if p.Cfg.AssetsEnabled {
		used, err := p.Store.Assets().Usage(r.Context(), pr.drop.ID)
		if err != nil {
			p.storeFailure(w, r, err)
			return
		}
		out["assets"] = map[string]any{"maxFileBytes": e.MaxAssetSize, "maxBytes": e.MaxAssetBytes, "usedBytes": used}
	}
	writeJSON(w, http.StatusOK, out)
}

// WriteProblem is the drop host's RFC 9457 writer. internal/api owns the one the control plane uses
// and sits above this package in the import graph, so this is the fourth small copy the comment in
// internal/api/problem.go records, kept field for field identical to the others.
func WriteProblem(w http.ResponseWriter, r *http.Request, status int, title, detail string) {
	WriteProblemCode(w, r, status, "", title, detail)
}

// WriteProblemCode is WriteProblem with a code: a short, stable word a page branches on, where the
// title and the detail are for people.
func WriteProblemCode(w http.ResponseWriter, r *http.Request, status int, code, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Type     string `json:"type"`
		Title    string `json:"title"`
		Status   int    `json:"status"`
		Detail   string `json:"detail,omitempty"`
		Instance string `json:"instance,omitempty"`
		Code     string `json:"code,omitempty"`
	}{Type: "about:blank", Title: title, Status: status, Detail: detail, Instance: r.URL.Path, Code: code})
}
