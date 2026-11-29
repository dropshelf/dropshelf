package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/store"
)

var (
	ErrUserDisabled    = errors.New("auth: user is disabled")
	ErrEmailNotAllowed = errors.New("auth: email domain is not allowed")
	ErrEmailUnverified = errors.New("auth: email is not verified")
	ErrEmailConflict   = errors.New("auth: email belongs to another user")
)

// domainError is ErrEmailNotAllowed with what the refusal page needs to say it: the address that was
// refused and the domains that would have been let in. Its Error keeps the old wording for the log.
type domainError struct {
	email   string
	domains []string
}

func (e *domainError) Error() string {
	return fmt.Sprintf("%s: %s is not in %s", ErrEmailNotAllowed, e.email, strings.Join(e.domains, ", "))
}

func (e *domainError) Unwrap() error { return ErrEmailNotAllowed }

// orList joins words the way a sentence lists alternatives: "a", "a or b", "a, b or c".
func orList(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

// The sentences the refusal page shows (design/components/sign-in.md, Words). Each says what happened
// and the one way forward; none carries an error's own text.
const (
	refusedUnverified  = "Your address isn’t verified at your organization’s sign-in. Verify it there, then sign in again."
	refusedDisabled    = "Your account has been turned off. Ask a dropshelf admin to turn it back on."
	refusedConflict    = "Your address is already linked to another account. Ask a dropshelf admin to sort it out."
	refusedProvider    = "Your organization’s sign-in said no. Try again, or ask a dropshelf admin."
	refusedTooLong     = "Sign-in took too long and was stopped. Sign in again."
	refusedUnreachable = "Your organization’s sign-in didn’t answer. Try again in a moment."
	refusedOther       = "Sign-in didn’t finish. Sign in again."
)

// authStateTTL bounds the round trip to the identity provider.
const authStateTTL = 10 * time.Minute

// Login serves the three auth routes of spec 9.3. Codec is nil in none mode, and then no cookies are
// issued: every request is the local admin anyway, so there is nothing for a cookie to say.
type Login struct {
	Provider            Provider
	Codec               *Codec
	Store               store.Store
	Admins              config.AdminsConfig
	AllowedEmailDomains []string
	PublicBaseURL       string
	BaseDomain          string
	SessionTTL          time.Duration
	Now                 func() time.Time
	Log                 *slog.Logger
	// OnUserChange drops this replica's cached copy of a user row: the same call PATCH /admin/users
	// makes, and nil in none mode, where there is no session cache to invalidate. A login is the only
	// path that rewrites is_admin, recomputing it from auth.admins on every sign-in, so without this
	// call a cached row would keep the old flag for the rest of the 30 second window on the very
	// replica that wrote the change, and a demoted admin would still be an admin for up to half a
	// minute after their own login (spec 9.3 step 6).
	OnUserChange func(userID string)

	// LinkSessionTTL is how long the session a browser link opens lasts (auth.browserLinks.sessionTTL),
	// and zero when browser links are off, which mounts no route for them. DropURL and PreviewURL build
	// the address a link lands on, as the API builds them.
	LinkSessionTTL time.Duration
	DropURL        func(slug string) string
	PreviewURL     func(slug string, version int) string
}

// Routes mounts the handlers. Logout is behind an Origin check because it changes state, and a page
// on a drop host must not be able to sign the visitor out of the dashboard.
func (l *Login) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", l.begin)
	mux.HandleFunc("GET /auth/callback", l.callback)
	mux.Handle("POST /auth/logout", l.sameOriginPost(http.HandlerFunc(l.logout)))
	// Mounted with browser links off too, so an old link gets its page rather than the dashboard.
	mux.HandleFunc("GET "+linkPath, l.openLink)
}

// sameOriginPost is the CSRF check for logout: the Origin rule of SameOrigin without its content-type
// rule. The dashboard submits logout as a plain HTML form, so the 303 to the identity provider is a
// top-level navigation the browser follows, and a form post carries nothing this handler reads. A
// present Origin must equal the public origin; an absent Origin passes only with
// Sec-Fetch-Site: same-origin, the same fallback the API applies.
func (l *Login) sameOriginPost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !FormFromPublicOrigin(r, l.PublicBaseURL) {
			// The HTML denial page is the exception for a login the browser was redirected to. Logout
			// is a state-changing POST the dashboard submits, so its refusal takes the instance-wide
			// error format: RFC 9457 problem+json.
			if err := writeProblem(w, r, http.StatusForbidden, "Forbidden", "This request did not come from dropshelf."); err != nil {
				l.Log.Error("write logout refusal", "error", err)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

// publicOrigin reduces a base URL to the form the Origin header takes: lowercase scheme and host, and
// the port only when it is not the scheme's default, which browsers leave out. It defers to the config
// helper the API's own CSRF check is handed, so the two rules cannot drift apart, and an IPv6 literal
// keeps its brackets.
// FormFromPublicOrigin is the Origin rule for a plain HTML form the dashboard's own pages submit:
// logout here, and the OAuth consent form. A present Origin must equal the public origin; an absent
// one passes only with Sec-Fetch-Site: same-origin, the same fallback the API applies.
func FormFromPublicOrigin(r *http.Request, publicBaseURL string) bool {
	o := r.Header.Get("Origin")
	return (o != "" && o == publicOrigin(publicBaseURL)) || (o == "" && r.Header.Get("Sec-Fetch-Site") == "same-origin")
}

func publicOrigin(base string) string {
	return config.ServerConfig{PublicBaseURL: base}.PublicOrigin()
}

// ValidReturnTo accepts a URL with publicBaseURL's scheme whose host is the base domain or exactly one
// label under it (a drop), with the port publicBaseURL uses. Anything else is dropped, so a login link
// can never bounce a user off the instance.
func ValidReturnTo(raw, publicBaseURL, baseDomain string) string {
	pub, err := url.Parse(publicBaseURL)
	if err != nil || raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != pub.Scheme || u.Port() != pub.Port() || u.User != nil {
		return ""
	}
	host, base := strings.ToLower(u.Hostname()), strings.ToLower(baseDomain)
	if host == base {
		return raw
	}
	if label, ok := strings.CutSuffix(host, "."+base); ok && label != "" && !strings.Contains(label, ".") {
		return raw
	}
	return ""
}

func (l *Login) begin(w http.ResponseWriter, r *http.Request) {
	returnTo := ValidReturnTo(r.URL.Query().Get("return_to"), l.PublicBaseURL, l.BaseDomain)
	redirect, st, err := l.Provider.Begin(r.Context(), returnTo)
	if err != nil {
		l.Log.Error("login begin failed", "error", err)
		l.denied(w, refusedUnreachable)
		return
	}
	if redirect == "" {
		// The provider needs no round trip (none mode). The none authenticator already makes every
		// request the local admin and there are no cookies to issue, so there is no user to resolve:
		// send the browser where it wanted to go. Complete is deliberately not called, so the local
		// admin's row is never rewritten with an admin flag computed from auth.admins.
		if returnTo == "" {
			returnTo = l.PublicBaseURL + "/"
		}
		http.Redirect(w, r, returnTo, http.StatusSeeOther)
		return
	}
	if l.Codec != nil {
		sealed, err := l.Codec.Seal(CookieAuthState, st)
		if err != nil {
			l.Log.Error("seal login state", "error", err)
			l.denied(w, refusedOther)
			return
		}
		l.Codec.Set(w, CookieAuthState, sealed, authStateTTL)
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

func (l *Login) callback(w http.ResponseWriter, r *http.Request) {
	var st AuthState
	if l.Codec == nil || l.Codec.Read(r, CookieAuthState, &st) != nil {
		l.denied(w, refusedTooLong)
		return
	}
	l.Codec.Clear(w, CookieAuthState)
	if l.Now().Sub(time.Unix(st.IssuedAt, 0)) > authStateTTL {
		l.denied(w, refusedTooLong)
		return
	}
	id, err := l.Provider.Complete(r.Context(), r, &st)
	if err != nil {
		l.deny(w, err)
		return
	}
	l.finish(w, r, id, st.ReturnTo)
}

// finish applies the configured gates, resolves the user, issues both cookies and redirects.
func (l *Login) finish(w http.ResponseWriter, r *http.Request, id *Identity, returnTo string) {
	// The address is canonicalised once, at the top, which is what spec 9.3 step 3 claims of this
	// whole step. The gate below and ResolveUser must read the same string: emailAllowed splits on the
	// "@" and compares the remainder, so a provider that padded the address would have it compare a
	// domain the configured list cannot match, while ResolveUser, which canonicalises on its own,
	// would go on to key every lookup and write on the trimmed form. That mismatch refused the login
	// rather than admitting one, so it was not a hole, but the two halves of one step must not be
	// allowed to read different strings.
	canonical := *id
	canonical.Email = store.CanonicalEmail(id.Email)
	id = &canonical
	if !emailAllowed(id.Email, l.AllowedEmailDomains) {
		l.deny(w, &domainError{email: id.Email, domains: l.AllowedEmailDomains})
		return
	}
	// An address the provider has not verified is refused outright. The address is what the admin
	// list, shares made by email and a second identity's account are all keyed on, so an unverified
	// one could claim any of them. A provider that verifies its addresses but does not say so is what
	// auth.oidc.assumeEmailVerified is for.
	if !id.EmailVerified {
		l.deny(w, ErrEmailUnverified)
		return
	}
	now := l.Now()
	user, err := ResolveUser(r.Context(), l.Store, id, l.Admins, now)
	if err != nil {
		l.deny(w, err)
		return
	}
	// The row is committed before the cache is told, the order PATCH /admin/users keeps for the same
	// reason: the session cache's generation guard assumes it, and invalidating first would let a read
	// already in flight seed the cache with the row this login has just replaced. ResolveUser's
	// transaction has committed by the time it returns, so this is that point. Every successful login
	// invalidates and not only one that moved is_admin, because this path cannot see the previous row
	// and ResolveUser also rewrites the email and the name a principal carries.
	if l.OnUserChange != nil {
		l.OnUserChange(user.ID)
	}
	if l.Codec != nil {
		issued := issueSecond(now, user)
		claims := SessionClaims{UserID: user.ID, IssuedAt: issued, ExpiresAt: time.Unix(issued, 0).Add(l.SessionTTL).Unix()}
		for _, kind := range []CookieKind{CookieSession, CookieVisitor} {
			sealed, err := l.Codec.Seal(kind, claims)
			if err != nil {
				l.Log.Error("seal cookie", "kind", kind, "error", err)
				l.denied(w, refusedOther)
				return
			}
			l.Codec.Set(w, kind, sealed, l.SessionTTL)
		}
		// A browser that signs in for real carries no session from a browser link alongside its own.
		l.Codec.Clear(w, CookieLink)
	}
	if returnTo == "" {
		returnTo = l.PublicBaseURL + "/"
	}
	http.Redirect(w, r, returnTo, http.StatusSeeOther)
}

// denied renders the refusal page and reports a rendering or write failure, which is all that can be
// done with one: RenderDenied only fails after the 403 is committed, or when the page could not be
// built at all and the visitor got a plain sentence instead.
func (l *Login) denied(w http.ResponseWriter, reason string) {
	if err := RenderDenied(w, reason, l.PublicBaseURL+"/"); err != nil {
		l.Log.Error("render sign-in refusal", "error", err, "reason", reason)
	}
}

// deny maps a refusal to the sentence the user sees. Everything else is logged and shown as a generic
// refusal, so a provider's error text never reaches the page unescaped or unexplained.
func (l *Login) deny(w http.ResponseWriter, err error) {
	var domain *domainError
	switch {
	case errors.Is(err, ErrUserDisabled):
		l.denied(w, refusedDisabled)
	case errors.As(err, &domain):
		l.denied(w, fmt.Sprintf("%s can’t sign in here. Use your %s address.", domain.email, orList(domain.domains)))
	case errors.Is(err, ErrEmailNotAllowed):
		l.denied(w, "This address can’t sign in here.")
	case errors.Is(err, ErrEmailUnverified):
		l.denied(w, refusedUnverified)
	case errors.Is(err, ErrEmailConflict):
		l.denied(w, refusedConflict)
	case errors.Is(err, ErrProviderDenied):
		l.denied(w, refusedProvider)
	case errors.Is(err, ErrStateMismatch), errors.Is(err, ErrNonceMismatch):
		l.denied(w, refusedOther)
	default:
		l.Log.Error("login failed", "error", err)
		l.denied(w, refusedOther)
	}
}

// logout is the sign-out (site database design, section 3.2). Clearing the two cookies signs this
// browser out; what signs out every other device, and every drop host that holds a copy of the
// visitor cookie, is the row: sessions_valid_after moves to now, every cookie issued before it is
// refused from then on, and this replica's cached row is dropped so the refusal is immediate here
// and within the cache window everywhere else.
func (l *Login) logout(w http.ResponseWriter, r *http.Request) {
	if l.Codec != nil {
		// Only a live session speaks for the member. An expired one still unseals, and without this
		// check any old copy of it could sign its member out of every device, as often as it liked.
		var c SessionClaims
		if l.Codec.Read(r, CookieSession, &c) == nil && c.UserID != "" && l.Now().Unix() < c.ExpiresAt {
			if err := l.Store.Users().SetSessionsValidAfter(r.Context(), c.UserID, l.Now()); err != nil && !errors.Is(err, store.ErrNotFound) {
				// The cookies are still cleared below, which signs this browser out. The row failing
				// to record it means other devices keep their cookies until they expire, which is
				// worth a line.
				l.Log.Error("logout: record sign-out", "user_id", c.UserID, "error", err)
			}
			if l.OnUserChange != nil {
				l.OnUserChange(c.UserID)
			}
		}
		l.Codec.Clear(w, CookieSession)
		l.Codec.Clear(w, CookieVisitor)
		l.Codec.Clear(w, CookieLink)
	}
	target := l.Provider.LogoutURL(l.PublicBaseURL + "/")
	if target == "" {
		target = l.PublicBaseURL + "/"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// SignedOut reports whether a cookie stamped issuedAt is refused by the sign-out instant validAfter,
// the user row's sessions_valid_after (nil is never signed out). It is the one statement of the rule,
// shared by the control plane's session and the drop host's visitor check.
//
// IssuedAt is seconds and the column is milliseconds, so a cookie stamped with the second the sign-out
// falls in may have been minted just before it: a renewal from a copied cookie, landing in the same
// second as the member's sign-out. The whole second is therefore refused. A member signing straight
// back in within that second is not refused for it, because the login stamps their new cookies with
// the next second instead (issueSecond).
func SignedOut(issuedAt int64, validAfter *time.Time) bool {
	return validAfter != nil && issuedAt <= validAfter.Unix()
}

// issueSecond is the IssuedAt a login stamps: now, or the second after the member's sign-out when
// that is later, which it is only for a login in the sign-out's own second. The cookie is dated under
// a second ahead of the clock at most, which neither the expiry check nor renewal notices.
func issueSecond(now time.Time, u *store.User) int64 {
	if u.SessionsValidAfter != nil && now.Unix() <= u.SessionsValidAfter.Unix() {
		return u.SessionsValidAfter.Unix() + 1
	}
	return now.Unix()
}

func emailAllowed(email string, domains []string) bool {
	if len(domains) == 0 {
		return true
	}
	_, domain, ok := strings.Cut(email, "@")
	if !ok {
		return false
	}
	for _, d := range domains {
		if strings.EqualFold(domain, d) {
			return true
		}
	}
	return false
}

// IsAdmin applies auth.admins: a listed email, or a configured claim carrying a configured value. The
// claim may be a string or a list of strings, which is how Auth0 roles arrive.
func IsAdmin(id *Identity, admins config.AdminsConfig) bool {
	for _, e := range admins.Emails {
		if strings.EqualFold(e, id.Email) {
			return true
		}
	}
	if admins.Claim.Name == "" || len(admins.Claim.Values) == 0 {
		return false
	}
	for _, h := range claimStrings(id.Claims, admins.Claim.Name) {
		for _, want := range admins.Claim.Values {
			if h == want {
				return true
			}
		}
	}
	return false
}

// claimStrings reads a claim that may be a string or a list of strings, which is how Auth0 roles and
// most providers' groups arrive. Anything else, and an empty name, is an empty list, never nil.
func claimStrings(claims map[string]any, name string) []string {
	out := []string{}
	if name == "" {
		return out
	}
	switch v := claims[name].(type) {
	case string:
		out = append(out, v)
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, v...)
	}
	return out
}

// ResolveUser is spec 9.3 step 3 in one transaction. Refusals return before any write, so a refused
// login leaves last_login_at and the identity row as they were.
func ResolveUser(ctx context.Context, st store.Store, id *Identity, admins config.AdminsConfig, now time.Time) (*store.User, error) {
	// Every lookup and every write below uses this value rather than id.Email. store.CanonicalEmail is
	// the store's own canonical form, and this package folds through it rather than keeping a second
	// rule of its own: the case a provider happens to send must never decide which account a login
	// lands on, and this layer and the database must not be able to disagree about which account that
	// is. The store canonicalises what it writes and what it is asked for, so this call is now
	// belt-and-braces rather than the only guard, but it is what keeps the address the admin list is
	// keyed on and the address the row ends up holding the same string. It is idempotent, so Login's
	// finish having already folded changes nothing.
	email := store.CanonicalEmail(id.Email)
	// Every user row is keyed by a unique email, the admin list is keyed by email, and attaching a
	// second subject to an existing account is a match on email. An identity with no address can
	// neither be created (the second such login would collide on the unique column) nor be linked
	// safely, because an empty address would match whichever account also has none. Refuse it here so
	// a provider that returns no email claim cannot join two people into one account.
	if email == "" {
		return nil, fmt.Errorf("auth: the identity provider returned no email for subject %s", id.Subject)
	}
	// IsAdmin is handed the canonical address too, so the row's address and its admin flag are decided
	// by the same string. Otherwise an address the provider padded or capitalised could resolve to a
	// configured admin's account and then have that account's admin flag recomputed as false.
	canonical := *id
	canonical.Email = email
	var user *store.User
	err := st.Tx(ctx, func(tx store.Store) error {
		ident, err := tx.Identities().Get(ctx, id.Subject)
		switch {
		case err == nil:
			user, err = tx.Users().Get(ctx, ident.UserID)
			if err != nil {
				return err
			}
			if user.DisabledAt != nil {
				return ErrUserDisabled
			}
			// The IdP may have changed the email behind the same subject, or the row may hold an
			// address some earlier path wrote uncanonicalised. Follow the canonical form, unless it
			// already names another account, in which case fail closed for an admin to untangle.
			if email != user.Email {
				if other, err := tx.Users().GetByEmail(ctx, email); err == nil && other.ID != user.ID {
					return ErrEmailConflict
				} else if err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				user.Email = email
			}
			if err := tx.Identities().Touch(ctx, id.Subject, now); err != nil {
				return err
			}
		case errors.Is(err, store.ErrNotFound):
			existing, err := tx.Users().GetByEmail(ctx, email)
			switch {
			case err == nil:
				// A second identity for a known address (Auth0 issues one subject per connection).
				// Only a verified email may attach: the email column is unique, so an unverified claim
				// can neither attach nor create, and the login fails closed.
				if !id.EmailVerified {
					return ErrEmailConflict
				}
				if existing.DisabledAt != nil {
					return ErrUserDisabled
				}
				user = existing
			case errors.Is(err, store.ErrNotFound):
				user = &store.User{ID: ulid.Make().String(), Email: email, Name: id.Name, Picture: id.Picture, Groups: id.Groups, CreatedAt: now, LastLoginAt: now}
				if err := tx.Users().Create(ctx, user); err != nil {
					return err
				}
			default:
				return err
			}
			if err := tx.Identities().Create(ctx, &store.Identity{Subject: id.Subject, UserID: user.ID, CreatedAt: now, LastLoginAt: now}); err != nil {
				return err
			}
		default:
			return err
		}
		if id.Name != "" {
			user.Name = id.Name
		}
		if id.Picture != "" {
			user.Picture = id.Picture
		}
		user.IsAdmin = IsAdmin(&canonical, admins)
		user.Groups = id.Groups
		user.LastLoginAt = now
		// UpdateProfile, not Update: this login owns email, name, picture, is_admin, groups and
		// last_login_at, and user.DisabledAt is only as fresh as the read above. An admin disable
		// that commits between that read and this write must stand, and a whole-row write would
		// carry the stale NULL back and re-enable the account.
		// A share made by email before this person ever logged in resolves now, so it opens on this
		// login rather than the next (design 2026-09-14 section 5.2). Every login runs it, because an
		// Add that raced this user's creation may have stored the address unresolved.
		if err := tx.Grants().ResolveForUser(ctx, user.ID, user.Email); err != nil {
			return err
		}
		return tx.Users().UpdateProfile(ctx, user)
	})
	if err != nil {
		// The transaction rolled back, so the caller must not be handed the half-mutated row the
		// closure was working on.
		return nil, err
	}
	return user, nil
}
