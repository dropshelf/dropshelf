package serve

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
)

var secrets = []string{"0123456789abcdef0123456789abcdef"}

var errStoreDown = errors.New("visitor_test: store down")

func visitorFixture(t *testing.T) (*CookieVisitor, *auth.Codec, store.Store, *time.Time) {
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, db.Migrate(context.Background()))
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	require.NoError(t, db.Users().Create(context.Background(), &store.User{ID: "U", Email: "u@example.com", CreatedAt: now, LastLoginAt: now}))
	codec, err := auth.NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	v := &CookieVisitor{Codec: codec, Bearer: &auth.TokenAuth{Store: db, Now: func() time.Time { return now }}, Users: db.Users(),
		TTL: time.Hour, PublicBaseURL: "https://drop.example.com", Now: func() time.Time { return now }}
	return v, codec, db, &now
}

func siteRequest(t *testing.T, codec *auth.Codec, kind auth.CookieKind, claims *auth.SessionClaims, hdr map[string]string) *http.Request {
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
	p, err := v.Authenticate(rr, siteRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.NoError(t, err)
	require.Equal(t, "U", p.UserID)
	require.Empty(t, rr.Result().Cookies(), "fresh cookie, no renewal")

	// The control-plane session cookie means nothing on a site host, even under the visitor's name.
	_, err = v.Authenticate(httptest.NewRecorder(), siteRequest(t, codec, auth.CookieSession, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated)
	sealed, err := codec.Seal(auth.CookieSession, *claims)
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "https://lunch.drop.example.com/", nil)
	r.AddCookie(&http.Cookie{Name: codec.Name(auth.CookieVisitor), Value: sealed})
	_, err = v.Authenticate(httptest.NewRecorder(), r)
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "kind binding")

	*now = now.Add(2 * time.Hour)
	_, err = v.Authenticate(httptest.NewRecorder(), siteRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "expired")
}

func TestCookieVisitorRenewsAndFailsClosed(t *testing.T) {
	v, codec, st, now := visitorFixture(t)
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	*now = now.Add(31 * time.Minute)
	rr := httptest.NewRecorder()
	_, err := v.Authenticate(rr, siteRequest(t, codec, auth.CookieVisitor, claims, nil))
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
	_, err = v.Authenticate(rr, siteRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "renewal re-reads the user and refuses a disabled one")
	cookies = rr.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, -1, cookies[0].MaxAge, "and clears the cookie")
}

// failingUsers answers every read with err, standing in for a store outage or a cancelled request.
type failingUsers struct {
	store.UserRepo
	err error
}

func (f failingUsers) Get(context.Context, string) (*store.User, error) { return nil, f.err }

// TestCookieVisitorKeepsTheCookieOnAStoreOutage separates a revoked visitor from a store that did not
// answer. Clearing the cookie for both would sign every visitor out over a database blip, and each of
// them would need a fresh round trip to the identity provider to get back in.
func TestCookieVisitorKeepsTheCookieOnAStoreOutage(t *testing.T) {
	v, codec, db, now := visitorFixture(t)
	var logged strings.Builder
	v.Log = slog.New(slog.NewTextHandler(&logged, nil))
	claims := &auth.SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	*now = now.Add(31 * time.Minute) // past half the TTL, so the row is re-read

	v.Users = failingUsers{UserRepo: db.Users(), err: errStoreDown}
	rr := httptest.NewRecorder()
	_, err := v.Authenticate(rr, siteRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, errStoreDown, "the store failure is reported as itself")
	require.NotErrorIs(t, err, auth.ErrUnauthenticated, "an outage is not a revoked visitor")
	require.Empty(t, rr.Result().Cookies(), "the visitor cookie survives the blip")
	require.Contains(t, logged.String(), "visitor renewal: read user")
	require.Contains(t, logged.String(), "store down")

	// A cancelled request is the same case, and says nothing about the visitor either. It is not
	// reported at the same level: a client that disconnects mid-request arrives here through this
	// very branch, and an error line per disconnect buries the failures an operator has to act on.
	v.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	v.Users = failingUsers{UserRepo: db.Users(), err: context.Canceled}
	logged.Reset()
	rr = httptest.NewRecorder()
	_, err = v.Authenticate(rr, siteRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.NotErrorIs(t, err, auth.ErrUnauthenticated)
	require.Empty(t, rr.Result().Cookies(), "a cancelled request does not clear the cookie")
	require.Contains(t, logged.String(), "visitor renewal: read user", "and it is still reported")
	require.Contains(t, logged.String(), "level=DEBUG")
	require.NotContains(t, logged.String(), "level=ERROR", "a client disconnect is not an error")

	// A row that is genuinely gone is definitive: refused, and the cookie goes with it.
	v.Users = failingUsers{UserRepo: db.Users(), err: store.ErrNotFound}
	rr = httptest.NewRecorder()
	_, err = v.Authenticate(rr, siteRequest(t, codec, auth.CookieVisitor, claims, nil))
	require.ErrorIs(t, err, auth.ErrUnauthenticated)
	cookies := rr.Result().Cookies()
	require.Len(t, cookies, 1)
	require.Equal(t, -1, cookies[0].MaxAge, "cleared")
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
	r = siteRequest(t, codec, auth.CookieVisitor, claims, map[string]string{"Authorization": "Bearer " + plain + "x"})
	_, err = v.Authenticate(httptest.NewRecorder(), r)
	require.ErrorIs(t, err, auth.ErrUnauthenticated, "a bad bearer never falls through to the cookie")
}

func TestChallengeRedirectsNavigationsAnd401sTheRest(t *testing.T) {
	v, codec, _, _ := visitorFixture(t)
	rr := httptest.NewRecorder()
	v.Challenge(rr, siteRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Sec-Fetch-Mode": "navigate"}))
	require.Equal(t, http.StatusFound, rr.Code)
	require.Equal(t, "https://drop.example.com/auth/login?return_to=https%3A%2F%2Flunch.drop.example.com%2Fmenu%3Fx%3D1", rr.Header().Get("Location"))
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", rr.Header().Get("X-Content-Type-Options"))

	rr = httptest.NewRecorder()
	v.Challenge(rr, siteRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Accept": "text/html,application/xhtml+xml"}))
	require.Equal(t, http.StatusFound, rr.Code, "no fetch metadata, Accept says a page")

	rr = httptest.NewRecorder()
	v.Challenge(rr, siteRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Sec-Fetch-Mode": "cors", "Accept": "application/json"}))
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	require.Equal(t, "unauthorized", body["error"])
	require.Equal(t, "https://drop.example.com/auth/login", body["login"])

	rr = httptest.NewRecorder()
	v.Challenge(rr, siteRequest(t, codec, auth.CookieVisitor, nil, map[string]string{"Accept": "image/avif,image/webp"}))
	require.Equal(t, http.StatusUnauthorized, rr.Code, "an image request is not sent to a login page")
}
