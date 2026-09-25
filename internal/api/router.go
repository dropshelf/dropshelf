package api

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Deps are everything the handlers need. They are set once, by the process wiring.
type Deps struct {
	Store         store.Store
	Deploys       *deploy.Service
	Auth          auth.Authenticator
	Blob          blob.Store
	Slugs         *slug.Checker
	Retention     retention.Rules
	SiteURL       func(slug string) string
	PreviewURL    func(slug string, version int) string
	PublicOrigin  string
	MaxZipBytes   int64
	LongPollMax   time.Duration
	UploadTimeout time.Duration
	Now           func() time.Time
	Log           *slog.Logger
	OnChange      func(slug string) // slug cache invalidation, may be nil

	MaxCommentBytes int // social.maxCommentBytes

	MaxAvatarBytes int64 // profiles.maxAvatarBytes
	MaxBioBytes    int   // profiles.maxBioBytes

	TokenDefaultTTL time.Duration       // tokens.defaultTTL
	TokenMaxTTL     time.Duration       // tokens.maxTTL; a longer expiresIn is silently capped (spec 10)
	OnUserChange    func(userID string) // session cache invalidation after an admin change, may be nil

	Draining <-chan struct{} // closed when the process is draining; ends long polls early. May be nil

	// Instance is what GET /api/v1/instance answers. It is built once, by the wiring, because none of
	// the configuration behind it can change without a restart.
	Instance InstanceRepr
}

type handlers struct{ Deps }

// logger is the logger to report an operational failure through. A Deps with no logger of its own
// still reports one rather than panicking at an authorization boundary, where a swallowed store
// failure is indistinguishable from a rejected credential.
func (d Deps) logger() *slog.Logger {
	if d.Log == nil {
		return slog.Default()
	}
	return d.Log
}

// route is one API operation. One table mounts the mux and generates the OpenAPI document, so the two
// cannot drift: a route without an operation, or an operation without a route, fails a test.
type route struct {
	method, path string
	operationID  string
	handler      http.HandlerFunc
}

// routes is the API surface of spec section 10. Every entry needs a matching description in
// openapi.go's operations map, keyed by operationID.
func (h *handlers) routes() []route {
	return []route{
		{"GET", "/api/v1/me", "getMe", h.me},
		{"GET", "/api/v1/instance", "getInstance", h.instance},
		{"GET", "/api/v1/slugs/{slug}", "checkSlug", h.slugAvailability},
		{"GET", "/api/v1/sites", "listSites", h.listSites},
		{"POST", "/api/v1/sites", "createSite", h.createSite},
		{"GET", "/api/v1/sites/{slug}", "getSite", h.getSite},
		{"PATCH", "/api/v1/sites/{slug}", "updateSite", h.patchSite},
		{"DELETE", "/api/v1/sites/{slug}", "deleteSite", h.deleteSite},
		{"POST", "/api/v1/sites/{slug}/deploys", "redeploySite", h.redeploy},
		{"GET", "/api/v1/sites/{slug}/deploys", "listVersions", h.listVersions},
		{"POST", "/api/v1/sites/{slug}/deploys/{id}/publish", "publishVersion", h.publishVersion},
		{"PUT", "/api/v1/sites/{slug}/like", "likeSite", h.like},
		{"DELETE", "/api/v1/sites/{slug}/like", "unlikeSite", h.unlike},
		{"PUT", "/api/v1/sites/{slug}/bookmark", "bookmarkSite", h.bookmark},
		{"DELETE", "/api/v1/sites/{slug}/bookmark", "unbookmarkSite", h.unbookmark},
		{"GET", "/api/v1/sites/{slug}/comments", "listComments", h.listComments},
		{"POST", "/api/v1/sites/{slug}/comments", "addComment", h.addComment},
		{"DELETE", "/api/v1/sites/{slug}/comments/{id}", "deleteComment", h.deleteComment},
		{"GET", "/api/v1/me/bookmarks", "myBookmarks", h.myBookmarks},
		{"PATCH", "/api/v1/me", "updateMe", h.patchMe},
		{"PUT", "/api/v1/me/avatar", "putAvatar", h.putAvatar},
		{"DELETE", "/api/v1/me/avatar", "deleteAvatar", h.deleteAvatar},
		{"GET", "/api/v1/users/{id}", "getUser", h.getUser},
		{"GET", "/api/v1/users/{id}/sites", "listUserSites", h.listUserSites},
		{"GET", "/api/v1/users/{id}/avatar", "getAvatar", h.getAvatar},
		{"GET", "/api/v1/sites/{slug}/viewers", "listViewers", h.listViewers},
		{"POST", "/api/v1/sites/{slug}/viewers", "addViewer", h.addViewer},
		{"DELETE", "/api/v1/sites/{slug}/viewers/{email}", "removeViewer", h.removeViewer},
		{"GET", "/api/v1/deploys/{id}", "getDeploy", h.getDeploy},
		{"GET", "/api/v1/tokens", "listTokens", h.listTokens},
		{"POST", "/api/v1/tokens", "createToken", h.createToken},
		{"DELETE", "/api/v1/tokens/{id}", "deleteToken", h.deleteToken},
		{"PATCH", "/api/v1/admin/users/{id}", "updateUser", h.patchUser},
	}
}

// routedHandler is what New returns: the handler plus the table it was mounted from, so a test can
// walk every route without a second copy of the list.
type routedHandler struct {
	http.Handler
	routes []route
}

// New mounts the API. Middleware order: security headers, CSRF, then authentication. The CSRF check
// runs before authentication because spec section 10 requires it to be evaluated before anything
// else, and the headers wrap both so that even a rejected request carries them.
func New(d Deps) http.Handler {
	h := &handlers{Deps: d}
	mux := http.NewServeMux()
	routes := h.routes()
	for _, rt := range routes {
		mux.HandleFunc(rt.method+" "+rt.path, rt.handler)
	}
	// The subtree pattern catches every other path and method under /api/v1/, so an unknown route
	// answers with problem+json instead of net/http's plain-text 404.
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
	})

	// authFail separates a refused credential from an authenticator that could not reach its store.
	// Both used to answer 401 "Log in or present a bearer token", so a database blip told every agent
	// its token was invalid, and the agent guide tells an agent to read detail first: it would discard
	// or regenerate a token that was never the problem. An outage answers 503, which is the same
	// answer /readyz and a full deploy queue give, and is logged here because this is the boundary
	// that decides. The store's own error stays out of the body.
	authLog := d.logger()
	authFail := func(w http.ResponseWriter, r *http.Request, err error) {
		if !errors.Is(err, auth.ErrUnauthenticated) {
			authLog.Error("authentication failed", "path", r.URL.Path, "error", err)
			WriteProblem(w, r, http.StatusServiceUnavailable, "Authentication temporarily unavailable",
				"The credential could not be checked. Retry in a moment.")
			return
		}
		WriteProblem(w, r, http.StatusUnauthorized, "Unauthorized", "Log in or present a bearer token.")
	}
	csrfFail := func(w http.ResponseWriter, r *http.Request, reason string) {
		if reason == "content-type" {
			WriteProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported media type", "Use application/json, application/zip or a PNG, JPEG or WebP image.")
			return
		}
		WriteProblem(w, r, http.StatusForbidden, "Cross-origin request rejected", "Origin must match the control plane.")
	}
	var handler http.Handler = mux
	handler = auth.Require(d.Auth, authFail)(handler)
	handler = auth.SameOrigin(d.PublicOrigin, csrfFail)(handler)
	return &routedHandler{Handler: SecurityHeaders(handler), routes: routes}
}

// SecurityHeaders applies the control-plane headers from spec section 12 to every response.
//
// Cache-Control is one of them because a control-plane response may carry a renewed session cookie:
// RFC 9111 section 7.3 is explicit that Set-Cookie does not stop a shared cache storing a response,
// and a stored one could be handed to another user. The default here is therefore private and
// unstorable, and the four discovery routes, which carry no credential and want to be cached, set
// their own public value over it inside the handler.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "private, no-store")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// principal returns the caller. Every handler runs behind auth.Require, which never calls through
// without a principal in the context.
func principal(r *http.Request) auth.Principal {
	p, _ := auth.FromContext(r.Context())
	return *p
}
