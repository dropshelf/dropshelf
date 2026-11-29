package serve

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

var secrets = []string{"0123456789abcdef0123456789abcdef"}

var errStoreDown = errors.New("visitor_test: store down")

func visitorFixture(t *testing.T) (*CookieVisitor, *auth.Codec, store.Store, *time.Time) {
	db := lifecycletest.Postgres(t)
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	require.NoError(t, db.Users().Create(context.Background(), &store.User{ID: "U", Email: "u@example.com", CreatedAt: now, LastLoginAt: now}))
	codec, err := auth.NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	v := &CookieVisitor{Codec: codec, Bearer: &auth.TokenAuth{Store: db, Now: func() time.Time { return now }}, Users: NewStoreAccess(db, func() time.Time { return now }),
		TTL: time.Hour, PublicBaseURL: "https://drop.example.com", Now: func() time.Time { return now }, Links: true}
	return v, codec, db, &now
}

func dropRequest(t *testing.T, codec *auth.Codec, kind auth.CookieKind, claims *auth.SessionClaims, hdr map[string]string) *http.Request {
	t.Helper()
	r := httptest.NewRequest("GET", "https://lunch.drop.example.com/menu?x=1", nil)
	if claims != nil {
		sealed, err := codec.Seal(kind, *claims)
		require.NoError(t, err)
		r.AddCookie(&http.Cookie{Name: codec.Name(kind), Value: sealed})
	}
	for k, val := range hdr {
		r.Header.Set(k, val)
	}
	return r
}

func TestCookieVisitorAcceptsVisitorCookieOnly(t *testing.T) {
	v, codec, _, now := visitorFixture(t)
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	rr := httptest.NewRecorder()
	p, err := v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.NoError(t, err)
	require.Equal(t, "U", p.UserID)
	require.Empty(t, rr.Result().Cookies(), "fresh cookie, no renewal")

	// The control-plane session cookie means nothing on a drop host, even under the visitor's name.
	_, err = v.Authenticate(httptest.NewRecorder(), dropRequest(t, codec, auth.CookieSession, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated)
	sealed, err := codec.Seal(auth.CookieSession, *claims)
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "https://lunch.drop.example.com/", nil)
	r.AddCookie(&http.Cookie{Name: codec.Name(auth.CookieVisitor), Value: sealed})
	_, err = v.Authenticate(httptest.NewRecorder(), r)
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "kind binding")

	*now = now.Add(2 * time.Hour)
	_, err = v.Authenticate(httptest.NewRecorder(), dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "expired")
}

func TestCookieVisitorRenewsAndFailsClosed(t *testing.T) {
	v, codec, st, now := visitorFixture(t)
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	*now = now.Add(31 * time.Minute)
	rr := httptest.NewRecorder()
	_, err := v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.NoError(t, err)
	cookies := rr.Result().Cookies()
	require.Len(t, cookies, 1, "visitor cookie re-issued")
	require.Equal(t, codec.Name(auth.CookieVisitor), cookies[0].Name)
	var renewed auth.SessionClaims
	require.NoError(t, codec.Open(auth.CookieVisitor, cookies[0].Value, &renewed))
	require.Equal(t, now.Unix(), renewed.IssuedAt)
	require.Equal(t, now.Add(time.Hour).Unix(), renewed.ExpiresAt)

	dis := *now
	require.NoError(t, st.Users().SetDisabled(context.Background(), "U", &dis))
	row, err := st.Users().Get(context.Background(), "U")
	require.NoError(t, err)
	require.NotNil(t, row.DisabledAt, "the row really says disabled going into the renewal below")
	rr = httptest.NewRecorder()
	_, err = v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "renewal re-reads the user and refuses a disabled one")
	cookies = rr.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, -1, cookies[0].MaxAge, "and clears the cookie")
}

// failingUsers answers every read with err, standing in for a store outage or a cancelled request;
// ErrNotFound is the one answer that is a state rather than a failure, as StoreAccess treats it.
type failingUsers struct{ err error }

func (f failingUsers) UserState(context.Context, string) (UserState, error) {
	if errors.Is(f.err, store.ErrNotFound) {
		return UserState{Missing: true}, nil
	}
	return UserState{}, f.err
}

func (f failingUsers) FreshUserState(ctx context.Context, userID string) (UserState, error) {
	return f.UserState(ctx, userID)
}

// TestCookieVisitorKeepsTheCookieOnAStoreOutage separates a revoked visitor from a store that did not
// answer. Clearing the cookie for both would sign every visitor out over a database blip, and each of
// them would need a fresh round trip to the identity provider to get back in.
//
// The authenticator does not log any of this. It reports a failure by returning it, and the drop-host
// boundary logs it at auth.LogLevelFor's level; the level itself is pinned there, in
// TestServeLogsAVisitorFailureOnceAtTheRightLevel, which is the only place it is observable in the
// shape an operator sees.
func TestCookieVisitorKeepsTheCookieOnAStoreOutage(t *testing.T) {
	v, codec, _, now := visitorFixture(t)
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}

	v.Users = failingUsers{err: errStoreDown}
	rr := httptest.NewRecorder()
	_, err := v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, errStoreDown, "the store failure is reported as itself")
	require.NotErrorIs(t, err, auth.ErrUnauthenticated, "an outage is not a revoked visitor")
	require.Contains(t, err.Error(), "U", "and it names the user the boundary cannot know on its own")
	require.Empty(t, rr.Result().Cookies(), "the visitor cookie survives the blip")

	// A cancelled request is the same case, and says nothing about the visitor either.
	v.Users = failingUsers{err: context.Canceled}
	rr = httptest.NewRecorder()
	_, err = v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, context.Canceled, "reported as itself, so the boundary can pick its level")
	require.NotErrorIs(t, err, auth.ErrUnauthenticated)
	require.Empty(t, rr.Result().Cookies(), "a cancelled request does not clear the cookie")

	// A row that is genuinely gone is definitive: refused, and the cookie goes with it.
	v.Users = failingUsers{err: store.ErrNotFound}
	rr = httptest.NewRecorder()
	_, err = v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated)
	cookies := rr.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, -1, cookies[0].MaxAge, "cleared")
}

// The row is read on every request through the cache, so a sign-out or a disable reaches a drop host
// within the window rather than at the cookie's half-life (design section 3.2).
func TestVisitorIsRefusedWithinTheCacheWindowAfterSignOutOrDisable(t *testing.T) {
	v, codec, db, now := visitorFixture(t)
	ctx := context.Background()
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	_, err := v.Authenticate(httptest.NewRecorder(), dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.NoError(t, err)

	require.NoError(t, db.Users().SetSessionsValidAfter(ctx, "U", now.Add(time.Second)))
	_, err = v.Authenticate(httptest.NewRecorder(), dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.NoError(t, err, "inside the window the cached row still answers")
	*now = now.Add(31 * time.Second)
	rr := httptest.NewRecorder()
	_, err = v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "issued before the sign-out")
	require.Equal(t, -1, rr.Result().Cookies()[0].MaxAge, "and the cookie is cleared")

	fresh := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	rr = httptest.NewRecorder()
	_, err = v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, fresh, nil))
	require.NoError(t, err, "a cookie issued after the sign-out is good")
	require.Empty(t, rr.Result().Cookies(), "and a fresh cookie is not renewed")

	disabledAt := now.Add(time.Second)
	require.NoError(t, db.Users().SetDisabled(ctx, "U", &disabledAt))
	*now = now.Add(31 * time.Second)
	_, err = v.Authenticate(httptest.NewRecorder(), dropRequest(t, codec, auth.CookieVisitor, fresh, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "disabled")
}

// Renewal is the one decision that must not be taken off the cached row: it mints a cookie stamped
// now, after the sign-out, so a stale "not signed out" would carry a copied cookie past the sign-out
// for good. Past half the TTL the row is read fresh, whatever the cache holds.
func TestVisitorRenewalReadsTheRowFreshAfterSignOut(t *testing.T) {
	v, codec, db, now := visitorFixture(t)
	ctx := context.Background()
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	*now = now.Add(29*time.Minute + 50*time.Second) // short of half the TTL: served off the cache
	rr := httptest.NewRecorder()
	_, err := v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.NoError(t, err)
	require.Empty(t, rr.Result().Cookies())

	require.NoError(t, db.Users().SetSessionsValidAfter(ctx, "U", now.Add(5*time.Second)))
	*now = now.Add(20 * time.Second) // past half the TTL, and the cached row is only 20 s old
	rr = httptest.NewRecorder()
	_, err = v.Authenticate(rr, dropRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "the renewal read the row fresh and saw the sign-out")
	cookies := rr.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, -1, cookies[0].MaxAge, "the copy is cleared, never re-issued")
}

func TestCookieVisitorBearer(t *testing.T) {
	v, codec, st, now := visitorFixture(t)
	plain, hash, prefix, err := auth.NewToken()
	require.NoError(t, err)
	require.NoError(t, st.Tokens().Create(context.Background(), &store.Token{ID: "T", UserID: "U", Name: "n", TokenHash: hash, Prefix: prefix, ExpiresAt: now.Add(time.Hour), CreatedAt: *now}))
	r := httptest.NewRequest("GET", "https://lunch.drop.example.com/", nil)
	r.Header.Set("Authorization", "Bearer "+plain)
	p, err := v.Authenticate(httptest.NewRecorder(), r)
	require.NoError(t, err)
	require.Equal(t, auth.KindToken, p.Kind)

	// A bearer header is answered by the token authenticator alone. The request below carries a
	// visitor cookie that would authenticate on its own, so a fall-through would be visible.
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	r = dropRequest(t, codec, auth.CookieVisitor, claims, map[string]string{"Authorization": "Bearer " + plain + "x"})
	_, err = v.Authenticate(httptest.NewRecorder(), r)
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "a bad bearer never falls through to the cookie")
}

func TestChallengeRedirectsNavigationsAnd401sTheRest(t *testing.T) {
	v, codec, _, _ := visitorFixture(t)
	rr := httptest.NewRecorder()
	v.Challenge(rr, dropRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Sec-Fetch-Mode": "navigate"}))
	require.Equal(t, http.StatusFound, rr.Code)
	require.Equal(t, "https://drop.example.com/auth/login?return_to=https%3A%2F%2Flunch.drop.example.com%2Fmenu%3Fx%3D1", rr.Header().Get("Location"))
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))

	rr = httptest.NewRecorder()
	v.Challenge(rr, dropRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Accept": "text/html,application/xhtml+xml"}))
	require.Equal(t, http.StatusFound, rr.Code, "no fetch metadata, Accept says a page")

	rr = httptest.NewRecorder()
	v.Challenge(rr, dropRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Sec-Fetch-Mode": "cors", "Accept": "application/json"}))
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Equal(t, "unauthorized", body["error"])
	require.Equal(t, "https://drop.example.com/auth/login", body["login"])

	rr = httptest.NewRecorder()
	v.Challenge(rr, dropRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Accept": "image/avif,image/webp"}))
	require.Equal(t, http.StatusUnauthorized, rr.Code, "an image request is not sent to a login page")
}

// linkCookie is a browser link's session for drop as a request cookie.
func linkCookie(t *testing.T, codec *auth.Codec, c auth.LinkClaims) *http.Cookie {
	t.Helper()
	sealed, err := codec.Seal(auth.CookieLink, c)
	require.NoError(t, err)
	return &http.Cookie{Name: codec.Name(auth.CookieLink), Value: sealed}
}

func TestALinkCookieIsTheMemberOnItsOneDrop(t *testing.T) {
	v, codec, _, now := visitorFixture(t)
	r := dropRequest(t, codec, auth.CookieVisitor, nil, nil)
	r.AddCookie(linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D1", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}))
	rr := httptest.NewRecorder()
	p, err := v.Authenticate(rr, r)
	require.NoError(t, err)
	require.Equal(t, "U", p.UserID)
	require.Equal(t, "D1", p.DropID)
	require.Equal(t, auth.KindSession, p.Kind)
	require.Empty(t, rr.Result().Cookies())
}

func TestALinkCookieIsNeverRenewedAndEndsOnTime(t *testing.T) {
	v, codec, _, now := visitorFixture(t)
	c := linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D1", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()})
	*now = now.Add(50 * time.Minute)
	r := dropRequest(t, codec, auth.CookieVisitor, nil, nil)
	r.AddCookie(c)
	rr := httptest.NewRecorder()
	_, err := v.Authenticate(rr, r)
	require.NoError(t, err)
	require.Empty(t, rr.Result().Cookies(), "past half its life it is not re-issued")

	*now = now.Add(10 * time.Minute)
	r = dropRequest(t, codec, auth.CookieVisitor, nil, nil)
	r.AddCookie(c)
	_, err = v.Authenticate(httptest.NewRecorder(), r)
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "it ends when it says")
}

func TestALinkCookieEndsWhenItsMemberIsDisabledOrSignedOut(t *testing.T) {
	for name, revoke := range map[string]func(st store.Store, at time.Time) error{
		"disabled": func(st store.Store, at time.Time) error {
			return st.Users().SetDisabled(context.Background(), "U", &at)
		},
		"signed out": func(st store.Store, at time.Time) error {
			return st.Users().SetSessionsValidAfter(context.Background(), "U", at)
		},
	} {
		t.Run(name, func(t *testing.T) {
			v, codec, st, now := visitorFixture(t)
			c := linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D1", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()})
			*now = now.Add(time.Minute)
			require.NoError(t, revoke(st, *now))
			*now = now.Add(time.Minute)
			v.Users = NewStoreAccess(st, func() time.Time { return *now })
			r := dropRequest(t, codec, auth.CookieVisitor, nil, nil)
			r.AddCookie(c)
			rr := httptest.NewRecorder()
			_, err := v.Authenticate(rr, r)
			require.ErrorIs(t, err, auth.ErrUnauthenticated)
			cleared := rr.Result().Cookies()
			require.Len(t, cleared, 1)
			require.Equal(t, codec.Name(auth.CookieLink), cleared[0].Name)
			require.Equal(t, -1, cleared[0].MaxAge, "and is cleared")
		})
	}
}

func TestARealSignInWinsOverALinkCookie(t *testing.T) {
	v, codec, _, now := visitorFixture(t)
	r := dropRequest(t, codec, auth.CookieVisitor, &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}, nil)
	r.AddCookie(linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D1", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}))
	p, err := v.Authenticate(httptest.NewRecorder(), r)
	require.NoError(t, err)
	require.Empty(t, p.DropID, "a signed-in browser reaches every drop its member may see")
}

// A browser whose real sign-in has lapsed still has the link it was given: the link is what the agent
// opened, and the stale visitor cookie is cleared as it always is.
func TestALinkCookieWorksBesideALapsedSignIn(t *testing.T) {
	for name, lapse := range map[string]func(st store.Store, now *time.Time) *auth.SessionClaims{
		"expired": func(_ store.Store, now *time.Time) *auth.SessionClaims {
			return &auth.SessionClaims{UserID: "U", IssuedAt: now.Add(-2 * time.Hour).Unix(), ExpiresAt: now.Add(-time.Hour).Unix()}
		},
		"signed out": func(st store.Store, now *time.Time) *auth.SessionClaims {
			c := &auth.SessionClaims{UserID: "U", IssuedAt: now.Add(-time.Hour).Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
			require.NoError(t, st.Users().SetSessionsValidAfter(context.Background(), "U", now.Add(-30*time.Minute)))
			return c
		},
	} {
		t.Run(name, func(t *testing.T) {
			v, codec, st, now := visitorFixture(t)
			r := dropRequest(t, codec, auth.CookieVisitor, lapse(st, now), nil)
			r.AddCookie(linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D1", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}))
			rr := httptest.NewRecorder()
			p, err := v.Authenticate(rr, r)
			require.NoError(t, err)
			require.Equal(t, "D1", p.DropID)
			if name == "signed out" {
				var cleared bool
				for _, c := range rr.Result().Cookies() {
					cleared = cleared || (c.Name == codec.Name(auth.CookieVisitor) && c.MaxAge == -1)
				}
				require.True(t, cleared, "the signed-out visitor cookie is still cleared while the link works")
			}
		})
	}
}

func TestAStreamOnALinkCookieRunsToItsEndAndNoFurther(t *testing.T) {
	v, codec, st, now := visitorFixture(t)
	r := dropRequest(t, codec, auth.CookieVisitor, nil, nil)
	r.AddCookie(linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D1", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}))
	opened := &auth.Principal{UserID: "U", Kind: auth.KindSession, DropID: "D1"}
	require.Equal(t, StreamKeep, v.StreamCheck(context.Background(), r, opened, now.Add(50*time.Minute)), "never StreamRenew: there is nothing to renew")
	require.Equal(t, StreamRefuse, v.StreamCheck(context.Background(), r, opened, now.Add(time.Hour)))
	at := now.Add(time.Minute)
	require.NoError(t, st.Users().SetDisabled(context.Background(), "U", &at))
	v.Users = NewStoreAccess(st, func() time.Time { return now.Add(2 * time.Minute) })
	require.Equal(t, StreamRefuse, v.StreamCheck(context.Background(), r, opened, now.Add(2*time.Minute)))
}

// A stream is judged on the credential that opened it. One opened on a member's sign-in ends when
// that member is disabled, though the browser also holds another member's link for another drop.
func TestAStreamIsJudgedOnTheCredentialThatOpenedIt(t *testing.T) {
	v, codec, st, now := visitorFixture(t)
	ctx := context.Background()
	require.NoError(t, st.Users().Create(ctx, &store.User{ID: "B", Email: "b@example.com", CreatedAt: *now, LastLoginAt: *now}))
	r := dropRequest(t, codec, auth.CookieVisitor, &auth.SessionClaims{UserID: "B", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}, nil)
	r.AddCookie(linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D-other", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}))
	opened := &auth.Principal{UserID: "B", Kind: auth.KindSession}
	require.Equal(t, StreamKeep, v.StreamCheck(ctx, r, opened, *now))

	at := now.Add(time.Minute)
	require.NoError(t, st.Users().SetDisabled(ctx, "B", &at))
	later := now.Add(2 * time.Minute)
	v.Users = NewStoreAccess(st, func() time.Time { return later })
	require.Equal(t, StreamRefuse, v.StreamCheck(ctx, r, opened, later), "the other member's link does not carry this stream on")

	// And a stream opened on a link is held to that link: the same member's link for another drop is
	// not it.
	other := dropRequest(t, codec, auth.CookieVisitor, nil, nil)
	other.AddCookie(linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D-other", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}))
	require.Equal(t, StreamRefuse, v.StreamCheck(ctx, other, &auth.Principal{UserID: "U", Kind: auth.KindSession, DropID: "D1"}, *now))
}

// Switching browser links off ends sessions already open, so an operator who turns the feature off
// after a link leaked has stopped it.
func TestALinkCookieIsRefusedOnceLinksAreSwitchedOff(t *testing.T) {
	v, codec, _, now := visitorFixture(t)
	v.Links = false
	r := dropRequest(t, codec, auth.CookieVisitor, nil, nil)
	r.AddCookie(linkCookie(t, codec, auth.LinkClaims{UserID: "U", DropID: "D1", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}))
	_, err := v.Authenticate(httptest.NewRecorder(), r)
	require.ErrorIs(t, err, auth.ErrUnauthenticated)
	require.Equal(t, StreamRefuse, v.StreamCheck(context.Background(), r, &auth.Principal{UserID: "U", Kind: auth.KindSession, DropID: "D1"}, *now))
}
