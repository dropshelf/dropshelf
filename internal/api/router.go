package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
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
	Slugs         *slug.Checker
	Retention     retention.Rules
	SiteURL       func(slug string) string
	PublicOrigin  string
	MaxZipBytes   int64
	LongPollMax   time.Duration
	UploadTimeout time.Duration
	Now           func() time.Time
	Log           *slog.Logger
	OnChange      func(slug string) // slug cache invalidation, may be nil

	TokenDefaultTTL time.Duration       // tokens.defaultTTL
	TokenMaxTTL     time.Duration       // tokens.maxTTL; a longer expiresIn is silently capped (spec 10)
	OnUserChange    func(userID string) // session cache invalidation after an admin change, may be nil

	Draining <-chan struct{} // closed when the process is draining; ends long polls early. May be nil
}

type handlers struct{ Deps }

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
		{"GET", "/api/v1/slugs/{slug}", "checkSlug", h.slugAvailability},
		{"GET", "/api/v1/sites", "listSites", h.listSites},
		{"POST", "/api/v1/sites", "createSite", h.createSite},
		{"GET", "/api/v1/sites/{slug}", "getSite", h.getSite},
		{"PATCH", "/api/v1/sites/{slug}", "updateSite", h.patchSite},
		{"DELETE", "/api/v1/sites/{slug}", "deleteSite", h.deleteSite},
		{"POST", "/api/v1/sites/{slug}/deploys", "redeploySite", h.redeploy},
		{"GET", "/api/v1/deploys/{id}", "getDeploy", h.getDeploy},
		{"GET", "/api/v1/tokens", "listTokens", h.listTokens},
		{"POST", "/api/v1/tokens", "createToken", h.createToken},
		{"DELETE", "/api/v1/tokens/{id}", "deleteToken", h.deleteToken},
		{"PATCH", "/api/v1/admin/users/{id}", "updateUser", h.patchUser},
	}
}

// New mounts the API. Middleware order: security headers, CSRF, then authentication. The CSRF check
// runs before authentication because spec section 10 requires it to be evaluated before anything
// else, and the headers wrap both so that even a rejected request carries them.
func New(d Deps) http.Handler {
	h := &handlers{Deps: d}
	mux := http.NewServeMux()
	for _, rt := range h.routes() {
		mux.HandleFunc(rt.method+" "+rt.path, rt.handler)
	}
	// The subtree pattern catches every other path and method under /api/v1/, so an unknown route
	// answers with problem+json instead of net/http's plain-text 404.
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "")
	})

	unauthorized := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, http.StatusUnauthorized, "Unauthorized", "Log in or present a bearer token.")
	})
	csrfFail := func(w http.ResponseWriter, r *http.Request, reason string) {
		if reason == "content-type" {
			WriteProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported media type", "Use application/json or application/zip.")
			return
		}
		WriteProblem(w, r, http.StatusForbidden, "Cross-origin request rejected", "Origin must match the control plane.")
	}
	var handler http.Handler = mux
	handler = auth.Require(d.Auth, unauthorized)(handler)
	handler = auth.SameOrigin(d.PublicOrigin, csrfFail)(handler)
	return SecurityHeaders(handler)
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
