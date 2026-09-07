package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func sessionFixture(t *testing.T) (*SessionAuth, *Codec, store.Store, *time.Time) {
	st := openStore(t)
	require.NoError(t, st.Users().Create(context.Background(), &store.User{ID: "U", Email: "u@example.com", Name: "U", IsAdmin: true, CreatedAt: T0, LastLoginAt: T0}))
	codec, err := NewCodec(secrets, true, "drop.example.com")
	require.NoError(t, err)
	now := T0
	return &SessionAuth{Codec: codec, Store: st, TTL: time.Hour, Now: func() time.Time { return now }}, codec, st, &now
}

func withSession(t *testing.T, codec *Codec, claims SessionClaims) *http.Request {
	t.Helper()
	sealed, err := codec.Seal(CookieSession, claims)
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "https://drop.example.com/api/v1/me", nil)
	r.AddCookie(&http.Cookie{Name: codec.Name(CookieSession), Value: sealed})
	return r
}

func TestSessionAuthReadsTheUserRow(t *testing.T) {
	s, codec, st, now := sessionFixture(t)
	claims := SessionClaims{UserID: "U", IssuedAt: T0.Unix(), ExpiresAt: T0.Add(time.Hour).Unix()}
	p, err := s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err)
	require.Equal(t, "U", p.UserID)
	require.True(t, p.Admin, "admin comes from the row, not the cookie")
	require.Equal(t, KindSession, p.Kind)

	// Demote in the store: the cache holds the old row for up to 30 s, Invalidate makes it immediate.
	u, err := st.Users().Get(context.Background(), "U")
	require.NoError(t, err)
	u.IsAdmin = false
	require.NoError(t, st.Users().Update(context.Background(), u))
	p, err = s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err)
	require.True(t, p.Admin, "still cached")
	s.Invalidate("U")
	p, err = s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err)
	require.False(t, p.Admin, "re-read after invalidation")

	*now = now.Add(31 * time.Second)
	dis := T0
	u.DisabledAt = &dis
	require.NoError(t, st.Users().Update(context.Background(), u))
	_, err = s.Authenticate(withSession(t, codec, claims))
	require.ErrorIs(t, err, ErrUnauthenticated, "cache expired, disabled user refused")

	// The expiry check is asserted against a healthy user, so only the clock can refuse the request.
	u.DisabledAt = nil
	require.NoError(t, st.Users().Update(context.Background(), u))
	s.Invalidate("U")
	*now = T0.Add(2 * time.Hour)
	_, err = s.Authenticate(withSession(t, codec, claims))
	require.ErrorIs(t, err, ErrUnauthenticated, "expired cookie")

	// Back inside the window, so from here only the cookie itself can be at fault.
	*now = T0
	_, err = s.Authenticate(httptest.NewRequest("GET", "/", nil))
	require.ErrorIs(t, err, ErrUnauthenticated, "no cookie")

	// A visitor cookie presented under the session name does not verify.
	visitor, err := codec.Seal(CookieVisitor, claims)
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: codec.Name(CookieSession), Value: visitor})
	_, err = s.Authenticate(r)
	require.ErrorIs(t, err, ErrUnauthenticated)

	// The same claims under the session cookie's own seal still authenticate, so the two refusals
	// above are the cookie's doing and not the fixture's.
	_, err = s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err)
}

func TestRenewReissuesPastHalfTTL(t *testing.T) {
	s, codec, st, now := sessionFixture(t)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	h := s.Renew(ok)
	claims := SessionClaims{UserID: "U", IssuedAt: T0.Unix(), ExpiresAt: T0.Add(time.Hour).Unix()}

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Equal(t, 204, rr.Code)
	require.Empty(t, rr.Result().Cookies(), "fresh cookie, nothing to renew")

	*now = T0.Add(31 * time.Minute)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Equal(t, 204, rr.Code)
	cookies := rr.Result().Cookies()
	require.Len(t, cookies, 2, "session and visitor re-issued together")
	require.Equal(t, codec.Name(CookieSession), cookies[0].Name)
	require.Equal(t, codec.Name(CookieVisitor), cookies[1].Name)
	var renewed SessionClaims
	require.NoError(t, codec.Open(CookieSession, cookies[0].Value, &renewed))
	require.Equal(t, now.Unix(), renewed.IssuedAt)
	require.Equal(t, now.Add(time.Hour).Unix(), renewed.ExpiresAt)

	// An expired session is past renewal: re-issuing one would make a session immortal.
	*now = T0.Add(2 * time.Hour)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Equal(t, 204, rr.Code)
	require.Empty(t, rr.Result().Cookies(), "an expired session is neither renewed nor cleared")

	// Renewal re-reads the user and fails closed: a disabled user has both cookies cleared.
	*now = T0.Add(31 * time.Minute)
	u, err := st.Users().Get(context.Background(), "U")
	require.NoError(t, err)
	dis := T0
	u.DisabledAt = &dis
	require.NoError(t, st.Users().Update(context.Background(), u))
	s.Invalidate("U")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Len(t, rr.Result().Cookies(), 2)
	for _, c := range rr.Result().Cookies() {
		require.Equal(t, -1, c.MaxAge, "cleared")
	}
}

// TestAuthenticatorCachesAreRaceFree drives the user cache and the last-touched map from several
// goroutines at once, including an invalidation, so a -race build catches an unguarded access.
func TestAuthenticatorCachesAreRaceFree(t *testing.T) {
	s, codec, st, _ := sessionFixture(t)
	ctx := context.Background()
	plain, hash, prefix, err := NewToken()
	require.NoError(t, err)
	require.NoError(t, st.Tokens().Create(ctx, &store.Token{ID: "T1", UserID: "U", Name: "ci", TokenHash: hash, Prefix: prefix, ExpiresAt: T0.Add(time.Hour), CreatedAt: T0}))
	chain := BearerFirst{Bearer: &TokenAuth{Store: st, Now: func() time.Time { return T0 }}, Fallback: s}
	sealed, err := codec.Seal(CookieSession, SessionClaims{UserID: "U", IssuedAt: T0.Unix(), ExpiresAt: T0.Add(time.Hour).Unix()})
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				r := httptest.NewRequest("GET", "https://drop.example.com/api/v1/me", nil)
				r.AddCookie(&http.Cookie{Name: codec.Name(CookieSession), Value: sealed})
				if i%2 == 0 {
					r.Header.Set("Authorization", "Bearer "+plain)
				}
				// t.Error is safe off the test goroutine where require's FailNow is not.
				p, err := chain.Authenticate(r)
				switch {
				case err != nil:
					t.Error("concurrent authenticate:", err)
					return
				case p.UserID != "U":
					t.Error("concurrent authenticate returned", p.UserID)
					return
				}
				if i == 0 {
					s.Invalidate("U")
				}
			}
		}()
	}
	wg.Wait()
}

// fakeAuth is Plan 1's helper in middleware_test.go: a nil p answers ErrUnauthenticated. It is not
// redeclared here.
func TestBearerFirst(t *testing.T) {
	deny := fakeAuth{}
	tok := fakeAuth{p: &Principal{UserID: "T", Kind: KindToken}}
	sess := fakeAuth{p: &Principal{UserID: "S", Kind: KindSession}}

	r := httptest.NewRequest("GET", "/", nil)
	p, err := BearerFirst{Bearer: tok, Fallback: sess}.Authenticate(r)
	require.NoError(t, err)
	require.Equal(t, "S", p.UserID, "no bearer header, fallback answers")

	r.Header.Set("Authorization", "Bearer odp_x")
	p, err = BearerFirst{Bearer: tok, Fallback: sess}.Authenticate(r)
	require.NoError(t, err)
	require.Equal(t, "T", p.UserID)

	_, err = BearerFirst{Bearer: deny, Fallback: sess}.Authenticate(r)
	require.ErrorIs(t, err, ErrUnauthenticated, "a bad bearer never falls through to the cookie")
}
