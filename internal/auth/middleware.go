package auth

import (
	"mime"
	"net/http"
)

// Require authenticates every request and stores the principal in the context, or hands off to onFail.
func Require(a Authenticator, onFail http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A nil principal with a nil error breaks the Authenticator contract, treat it as a failure
			// rather than running the handler with no caller in the context.
			p, err := a.Authenticate(r)
			if err != nil || p == nil {
				onFail.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
		})
	}
}

// SameOrigin is the CSRF defence from spec section 12. It applies to unsafe methods on requests without a
// bearer token: Origin must equal publicOrigin or Sec-Fetch-Site must be same-origin, and bodied methods
// must declare application/json or application/zip. onFail receives "origin" or "content-type".
func SameOrigin(publicOrigin string, onFail func(w http.ResponseWriter, r *http.Request, reason string)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			if HasBearer(r) {
				next.ServeHTTP(w, r)
				return
			}
			// An absent Origin never satisfies the check, so a misconfigured empty publicOrigin
			// cannot turn every header-less request into a same-origin one.
			origin := r.Header.Get("Origin")
			if (origin == "" || origin != publicOrigin) && r.Header.Get("Sec-Fetch-Site") != "same-origin" {
				onFail(w, r, "origin")
				return
			}
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch:
				mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || (mt != "application/json" && mt != "application/zip") {
					onFail(w, r, "content-type")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
