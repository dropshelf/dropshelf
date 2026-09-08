package serve

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// CookieVisitor is spec 9.2 step 1. The visitor cookie is trusted until it is past half its TTL, when
// the user row is re-read and the cookie re-issued or cleared, so disabling a user cuts sites off
// within half the TTL. A bearer token is accepted too, for scripts and agents.
type CookieVisitor struct {
	Codec         *auth.Codec
	Bearer        auth.Authenticator
	Users         store.UserRepo
	TTL           time.Duration
	PublicBaseURL string
	Now           func() time.Time
	Log           *slog.Logger
}

// log reports an operational failure. A visitor with no logger of its own still reports one, because a
// swallowed store failure here is indistinguishable from a revoked visitor.
func (v *CookieVisitor) log() *slog.Logger {
	if v.Log == nil {
		return slog.Default()
	}
	return v.Log
}

func (v *CookieVisitor) Authenticate(w http.ResponseWriter, r *http.Request) (*auth.Principal, error) {
	if auth.HasBearer(r) {
		return v.Bearer.Authenticate(r)
	}
	var c auth.SessionClaims
	if err := v.Codec.Read(r, auth.CookieVisitor, &c); err != nil {
		return nil, auth.ErrUnauthenticated
	}
	now := v.Now()
	if now.Unix() >= c.ExpiresAt {
		return nil, auth.ErrUnauthenticated
	}
	if c.NeedsRenewal(now, v.TTL) {
		u, err := v.Users.Get(r.Context(), c.UserID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			// The store did not answer, which says nothing about this visitor. Clearing the cookie here
			// would sign every visitor out over a database blip or a cancelled request, so the
			// credential is left alone and the next request past half the TTL tries again. The request
			// in hand is still refused, and the failure is reported as itself rather than as a revoked
			// visitor.
			v.log().Log(r.Context(), auth.LogLevelFor(err), "visitor renewal: read user", "user_id", c.UserID, "error", err)
			return nil, fmt.Errorf("serve: read visitor user %s: %w", c.UserID, err)
		}
		if err != nil || u.DisabledAt != nil {
			// Genuinely gone or disabled: the definitive answer, so the cookie goes too.
			v.Codec.Clear(w, auth.CookieVisitor)
			return nil, auth.ErrUnauthenticated
		}
		fresh := auth.SessionClaims{UserID: u.ID, IssuedAt: now.Unix(), ExpiresAt: now.Add(v.TTL).Unix()}
		// A seal that fails leaves the old cookie in place and the request authenticated: the row was
		// read and the user is good. The next request is still past half the TTL and tries again.
		if sealed, err := v.Codec.Seal(auth.CookieVisitor, fresh); err == nil {
			v.Codec.Set(w, auth.CookieVisitor, sealed, v.TTL)
		}
	}
	return &auth.Principal{UserID: c.UserID, Kind: auth.KindSession}, nil
}

// isNavigation follows the rule in spec 9.2: fetch metadata when the browser sends it, else an Accept
// header that names an HTML document. Everything else is a subresource, for which a redirect to a
// login page is useless.
func isNavigation(r *http.Request) bool {
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// Challenge sends a navigation to the login page with the full URL to come back to, and answers a
// subresource with 401 and a short JSON body naming the login URL. The body is not problem+json: this
// is a site host, and a script that meets it wants a login URL it can act on.
func (v *CookieVisitor) Challenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Both branches write a body of their own from a site host's origin, so both carry the same ban on
	// sniffing as every other body handler.go serves.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	login := v.PublicBaseURL + "/auth/login"
	if isNavigation(r) {
		scheme := "https"
		if u, err := url.Parse(v.PublicBaseURL); err == nil && u.Scheme != "" {
			scheme = u.Scheme
		}
		returnTo := scheme + "://" + r.Host + r.URL.RequestURI()
		http.Redirect(w, r, login+"?return_to="+url.QueryEscape(returnTo), http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized", "login": login})
}
