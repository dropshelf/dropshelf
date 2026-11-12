package auth

import (
	"errors"
	"mime"
	"net/http"
)

// errNoPrincipal is what onFail is handed when an authenticator returns neither a principal nor an
// error. It is deliberately not ErrUnauthenticated: no credential was rejected, the authenticator
// broke its contract, and a boundary that maps a refusal to 401 must not be told this was one.
var errNoPrincipal = errors.New("auth: authenticator returned no principal and no error")

// Require authenticates every request and stores the principal in the context, or hands off to
// onFail. onFail receives the authenticator's error, because only the mounting boundary can turn one
// into a response: ErrUnauthenticated is a rejected or absent credential, and anything else is the
// authenticator failing to reach its store, which is an outage rather than a bad credential.
func Require(a Authenticator, onFail func(w http.ResponseWriter, r *http.Request, err error)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A nil principal with a nil error breaks the Authenticator contract, treat it as a failure
			// rather than running the handler with no caller in the context.
			p, err := a.Authenticate(r)
			if err != nil || p == nil {
				if err == nil {
					err = errNoPrincipal
				}
				onFail(w, r, err)
				return
			}
			// The principal has to go in the context, and WithContext hands the mux below a copy, so
			// the pattern that mux matches is set on the copy and the metrics middleware above, which
			// reads r.Pattern off the original, would see nothing but the subtree the API is mounted
			// on. Copying the pattern back is what gives the API per-endpoint latency.
			r2 := r.WithContext(WithPrincipal(r.Context(), p))
			next.ServeHTTP(w, r2)
			r.Pattern = r2.Pattern
		})
	}
}

// unsafeBodyTypes are the media types an unsafe request may carry. The rule exists to refuse what an
// HTML form can send without a preflight (urlencoded, multipart, text/plain), so anything else a
// form cannot produce is admissible: JSON and zip for the API, JSON Lines for a collection import,
// raw bytes for one file of a planned version (design 2026-11-11 section 6.3), and the three raster
// image types the avatar upload takes (design 2026-09-14 section 9). SVG is
// not here because it is a script container, and a form could not send it anyway.
var unsafeBodyTypes = map[string]bool{
	"application/json": true, "application/zip": true, "application/x-ndjson": true, "application/octet-stream": true,
	"image/png": true, "image/jpeg": true, "image/webp": true,
}

// SameOrigin is the CSRF defence, a deliberate refinement of spec section 10. It applies to unsafe methods
// on requests without a bearer token: a present Origin must equal publicOrigin, and only when Origin is
// absent does Sec-Fetch-Site: same-origin stand in for it. Bodied methods must declare one of
// unsafeBodyTypes. onFail receives "origin" or "content-type".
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
			// A present Origin is authoritative. Sec-Fetch-Site: same-origin only means "same origin as
			// the page that started the request", not "same origin as publicOrigin", so letting it forgive
			// a mismatched Origin would admit a DNS-rebinding attacker whose own page is the initiator.
			// An absent Origin still never satisfies the check on its own, so a misconfigured empty
			// publicOrigin cannot turn every header-less request into a same-origin one.
			origin := r.Header.Get("Origin")
			var sameOrigin bool
			if origin != "" {
				sameOrigin = origin == publicOrigin
			} else {
				sameOrigin = r.Header.Get("Sec-Fetch-Site") == "same-origin"
			}
			if !sameOrigin {
				onFail(w, r, "origin")
				return
			}
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch:
				mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if err != nil || !unsafeBodyTypes[mt] {
					onFail(w, r, "content-type")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
