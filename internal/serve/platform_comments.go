package serve

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The comments widget puts a drop's comments on the drop's own address. A visitor who opens an HTML
// page directly, rather than in the dashboard's viewer, gets a button that opens the drop's comments,
// replies and change requests in place. The widget is a script the drop host adds to the page and
// serves itself; what it reads and writes is the control plane's own comments, through the routes
// below, which hand each request to the same handlers the dashboard calls. So a comment written here
// is the comment written there: the same store, numbers, notifications, visibility rule and
// moderation rule, and no second copy of any of them to drift.

// CommentsScriptPath is the widget script's address on every drop host.
const CommentsScriptPath = PlatformPrefix + "comments.js"

// commentsPrefix is the reserved prefix of the comments routes.
const commentsPrefix = PlatformPrefix + "comments"

//go:embed comments_assets/comments.js
var commentsScript []byte

// commentsVersion names the build of the widget and of the pin engine it draws its pins with. It is
// the widget script's ETag, and the suffix of an injected page's ETag, so a new widget or a new engine
// reaches pages a browser has cached.
var commentsVersion = func() string {
	sum := sha256.New()
	sum.Write(commentsScript)
	sum.Write(pinsScript)
	return hex.EncodeToString(sum.Sum(nil))[:12]
}()

// commentsTag is what is added to a page: the pin engine in its direct mode, then the widget, which
// takes the engine's connection. Both are deferred and run in this order, once the page is parsed, and
// they draw nothing until the page's own scripts have had their turn.
const commentsTag = `<script src="` + PinsPath + `" data-host defer></script><script src="` + CommentsScriptPath + `" defer></script>`

// CommentOps are the control plane's comment operations, each an http.Handler of the API that reads
// the drop from the request's "slug" path value, the caller from the request's principal and the
// comment from "id" (and "emoji" for a reaction). internal/api owns them and sits above this package,
// so the server hands them over.
type CommentOps struct {
	List, Add, Edit, Delete, Resolve, Reopen, React, Unreact http.HandlerFunc
}

// commentRouteLabels are the metrics labels of the comments routes, merged into routeLabels.
var commentRouteLabels = map[string]string{
	"GET " + commentsPrefix:                                "platform.comments.list",
	"POST " + commentsPrefix:                               "platform.comments.add",
	"PATCH " + commentsPrefix + "/{id}":                    "platform.comments.edit",
	"DELETE " + commentsPrefix + "/{id}":                   "platform.comments.delete",
	"PUT " + commentsPrefix + "/{id}/resolved":             "platform.comments.resolve",
	"DELETE " + commentsPrefix + "/{id}/resolved":          "platform.comments.reopen",
	"PUT " + commentsPrefix + "/{id}/reactions/{emoji}":    "platform.comments.react",
	"DELETE " + commentsPrefix + "/{id}/reactions/{emoji}": "platform.comments.unreact",
}

func (p *Platform) addCommentRoutes() {
	read := func(op func(*CommentOps) http.HandlerFunc) http.HandlerFunc { return p.commentRoute(op, false) }
	write := func(op func(*CommentOps) http.HandlerFunc) http.HandlerFunc { return p.commentRoute(op, true) }
	p.mux.HandleFunc("GET "+commentsPrefix, read(func(c *CommentOps) http.HandlerFunc { return c.List }))
	p.mux.HandleFunc("POST "+commentsPrefix, write(func(c *CommentOps) http.HandlerFunc { return c.Add }))
	p.mux.HandleFunc("PATCH "+commentsPrefix+"/{id}", write(func(c *CommentOps) http.HandlerFunc { return c.Edit }))
	p.mux.HandleFunc("DELETE "+commentsPrefix+"/{id}", write(func(c *CommentOps) http.HandlerFunc { return c.Delete }))
	p.mux.HandleFunc("PUT "+commentsPrefix+"/{id}/resolved", write(func(c *CommentOps) http.HandlerFunc { return c.Resolve }))
	p.mux.HandleFunc("DELETE "+commentsPrefix+"/{id}/resolved", write(func(c *CommentOps) http.HandlerFunc { return c.Reopen }))
	p.mux.HandleFunc("PUT "+commentsPrefix+"/{id}/reactions/{emoji}", write(func(c *CommentOps) http.HandlerFunc { return c.React }))
	p.mux.HandleFunc("DELETE "+commentsPrefix+"/{id}/reactions/{emoji}", write(func(c *CommentOps) http.HandlerFunc { return c.Unreact }))
}

// commentRoute is one comments route. By the time it runs, serve has authenticated the visitor,
// resolved the drop, decided the visitor may view it, and refused a cross-site or wrongly typed write.
// What it adds is the switch, the write rate, and the caller as the API reads one: the user row's name
// and admin flag, which the drop host's principal does not carry. The drop is always this host's own,
// never one a request names, and a version's preview host has no comments, as the dashboard's viewer
// has none while it previews.
func (p *Platform) commentRoute(op func(*CommentOps) http.HandlerFunc, write bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pr := platformRequestFrom(r.Context())
		if !p.Cfg.CommentsEnabled || p.Comments == nil || pr.preview {
			WriteProblem(w, r, http.StatusNotFound, "Not found", "this instance does not enable comments on a drop's own address")
			return
		}
		if write {
			ok, wait := p.commentLimiter.allow(pr.drop.ID + "|" + pr.principal.UserID)
			if !ok {
				p.refused(http.StatusTooManyRequests)
				w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
				WriteProblem(w, r, http.StatusTooManyRequests, "Too many writes", "writesPerMinutePerMember is reached; wait for the next minute.")
				return
			}
		}
		u, err := p.Users.Get(r.Context(), pr.principal.UserID)
		if errors.Is(err, store.ErrNotFound) {
			WriteProblem(w, r, http.StatusUnauthorized, "Sign-in required", "Open the drop in a browser tab to sign in, then retry")
			return
		}
		if err != nil {
			p.storeFailure(w, r, err)
			return
		}
		caller := pr.principal
		caller.Email, caller.Name, caller.Admin = u.Email, u.Name, u.IsAdmin
		r.SetPathValue("slug", pr.drop.Slug)
		op(p.Comments)(w, r.WithContext(auth.WithPrincipal(r.Context(), &caller)))
	}
}

func (h *Handler) serveCommentsScript(w http.ResponseWriter, r *http.Request) {
	if h.platform == nil || !h.platform.Cfg.CommentsEnabled {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
		return
	}
	etag := `"` + commentsVersion + `"`
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(commentsScript)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(commentsScript)
}

// wantsComments reports whether this request gets the widget: a GET or HEAD the browser says is a
// top-level page, on the drop's own address (a version's preview never shows it), with the switch on.
// A framed page gets the dashboard's pins instead, never both, and a browser that sends no
// Sec-Fetch-Dest gets neither, since nothing says it is not a frame.
func (h *Handler) wantsComments(r *http.Request, previewing bool) bool {
	return h.platform != nil && h.platform.Cfg.CommentsEnabled && h.platform.Comments != nil &&
		r.Header.Get("Sec-Fetch-Dest") == "document" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !previewing
}
