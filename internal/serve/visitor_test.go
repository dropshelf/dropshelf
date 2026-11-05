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
		TTL: time.Hour, PublicBaseURL: "https://drop.example.com", Now: func() time.Time { return now }}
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
