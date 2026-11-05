package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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
	require.NoError(t, st.Users().UpdateProfile(context.Background(), u))
	demoted, err := st.Users().Get(context.Background(), "U")
	require.NoError(t, err)
	require.False(t, demoted.IsAdmin, "the row really says not admin, so the cache is what answers below")
	p, err = s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err)
	require.True(t, p.Admin, "still cached")
	s.Invalidate("U")
	p, err = s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err)
	require.False(t, p.Admin, "re-read after invalidation")

	*now = now.Add(31 * time.Second)
	dis := T0
	require.NoError(t, st.Users().SetDisabled(context.Background(), "U", &dis))
	_, err = s.Authenticate(withSession(t, codec, claims))
	require.ErrorIs(t, err, ErrUnauthenticated, "cache expired, disabled user refused")

	// The expiry check is asserted against a healthy user, so only the clock can refuse the request.
	require.NoError(t, st.Users().SetDisabled(context.Background(), "U", nil))
	s.Invalidate("U")
	_, err = s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err, "re-enabled, so the refusals below are the clock and the cookie")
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

	// Renewal re-reads the user and fails closed: a disabled user has both cookies cleared. The cache
	// is deliberately left holding the enabled row, so only renewal's own invalidation can see the
	// change; a renewal that stopped forcing a fresh read would re-issue the cookies here instead.
	*now = T0.Add(31 * time.Minute)
	dis := T0
	require.NoError(t, st.Users().SetDisabled(context.Background(), "U", &dis))
	row, err := st.Users().Get(context.Background(), "U")
	require.NoError(t, err)
	require.NotNil(t, row.DisabledAt, "the row says disabled, so only the warm cache can still serve it")
	stale, err := s.Authenticate(withSession(t, codec, claims))
	require.NoError(t, err, "the cache is warm and still serving the enabled row")
	require.Equal(t, "U", stale.UserID)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Len(t, rr.Result().Cookies(), 2)
	for _, c := range rr.Result().Cookies() {
		require.Equal(t, -1, c.MaxAge, "cleared")
	}
}

// swapUsers is st with its user repository replaced, so a test can pause or fail a user read without
// touching the rest of the store.
type swapUsers struct {
	store.Store
	users store.UserRepo
}

func (s swapUsers) Users() store.UserRepo { return s.users }

// gatedUsers pauses the first user read after the row has been fetched, which is the shape of the race
// in spec 9.3 step 6: a request holds a row it has read, an admin changes that row and invalidates the
// cache, and the paused request then goes to write the row it is still holding.
type gatedUsers struct {
	store.UserRepo
	once    sync.Once
	fetched chan struct{}
	release chan struct{}
}

func newGatedUsers(u store.UserRepo) *gatedUsers {
	return &gatedUsers{UserRepo: u, fetched: make(chan struct{}), release: make(chan struct{})}
}

func (g *gatedUsers) Get(ctx context.Context, id string) (*store.User, error) {
	u, err := g.UserRepo.Get(ctx, id)
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.fetched)
		<-g.release
	}
	return u, err
}

// failingUsers answers every read with err, standing in for a store outage or a cancelled request.
type failingUsers struct {
	store.UserRepo
	err error
}

func (f failingUsers) Get(context.Context, string) (*store.User, error) { return nil, f.err }

var errStoreDown = errors.New("auth_test: store down")

// TestStaleReadCannotRepopulateTheCache is the race spec 9.3 step 6 exists to close. Without the
// generation check in user, the paused read writes the privileges it is holding back into the cache
// after the invalidation, and every request for the next 30 s is served the row an admin just revoked.
func TestStaleReadCannotRepopulateTheCache(t *testing.T) {
	t.Run("authenticate", func(t *testing.T) {
		s, codec, st, _ := sessionFixture(t)
		gated := newGatedUsers(st.Users())
		s.Store = swapUsers{Store: st, users: gated}
		claims := SessionClaims{UserID: "U", IssuedAt: T0.Unix(), ExpiresAt: T0.Add(time.Hour).Unix()}
		paused := withSession(t, codec, claims)

		type answer struct {
			p   *Principal
			err error
		}
		done := make(chan answer, 1)
		go func() {
			p, err := s.Authenticate(paused)
			done <- answer{p, err}
		}()
		<-gated.fetched // the row is read; the request is parked holding it

		// Demote and invalidate while that read is parked, which is what the admin endpoint does.
		u, err := st.Users().Get(context.Background(), "U")
		require.NoError(t, err)
		u.IsAdmin = false
		require.NoError(t, st.Users().UpdateProfile(context.Background(), u))
		demoted, err := st.Users().Get(context.Background(), "U")
		require.NoError(t, err)
		require.False(t, demoted.IsAdmin, "the demotion committed while the read was parked")
		s.Invalidate("U")

		close(gated.release)
		got := <-done
		require.NoError(t, got.err)
		require.True(t, got.p.Admin, "the parked request answers from the row it read, which is all it can know")

		p, err := s.Authenticate(withSession(t, codec, claims))
		require.NoError(t, err)
		require.False(t, p.Admin, "a read that began before the invalidation must not seed the cache")
	})

	t.Run("renew", func(t *testing.T) {
		s, codec, st, now := sessionFixture(t)
		gated := newGatedUsers(st.Users())
		s.Store = swapUsers{Store: st, users: gated}
		h := s.Renew(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
		claims := SessionClaims{UserID: "U", IssuedAt: T0.Unix(), ExpiresAt: T0.Add(time.Hour).Unix()}
		*now = T0.Add(31 * time.Minute) // past half the TTL, so renewal re-reads the row
		paused := withSession(t, codec, claims)

		rr := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(rr, paused)
		}()
		<-gated.fetched

		dis := T0
		require.NoError(t, st.Users().SetDisabled(context.Background(), "U", &dis))
		row, err := st.Users().Get(context.Background(), "U")
		require.NoError(t, err)
		require.NotNil(t, row.DisabledAt, "the disable committed while the read was parked")
		s.Invalidate("U")

		close(gated.release)
		<-done
		require.Equal(t, 204, rr.Code)

		// Renewal's own read predates the change, so re-issuing the cookies was reasonable. What must
		// not survive it is the row: the next request has to see the user disabled.
		_, err = s.Authenticate(withSession(t, codec, claims))
		require.ErrorIs(t, err, ErrUnauthenticated, "renewal's invalidate-then-read must not cache a row read before the invalidation")
	})
}

// TestStoreOutageDoesNotDestroyTheSession pins the second half of the same boundary: a store that does
// not answer is not a revoked user. The request is refused either way, but the credential survives a
// blip so recovering does not cost every session a round trip to the identity provider.
func TestStoreOutageDoesNotDestroyTheSession(t *testing.T) {
	s, codec, st, now := sessionFixture(t)
	var logged strings.Builder
	s.Log = slog.New(slog.NewTextHandler(&logged, nil))
	s.Store = swapUsers{Store: st, users: failingUsers{UserRepo: st.Users(), err: errStoreDown}}
	claims := SessionClaims{UserID: "U", IssuedAt: T0.Unix(), ExpiresAt: T0.Add(time.Hour).Unix()}

	_, err := s.Authenticate(withSession(t, codec, claims))
	require.ErrorIs(t, err, errStoreDown, "the store failure is reported as itself")
	require.NotErrorIs(t, err, ErrUnauthenticated, "an outage is not a rejected credential")
	require.Contains(t, logged.String(), "session authenticate: read user")

	h := s.Renew(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	*now = T0.Add(31 * time.Minute)
	logged.Reset()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Equal(t, 204, rr.Code)
	require.Empty(t, rr.Result().Cookies(), "an outage neither renews the cookies nor clears them")
	require.Contains(t, logged.String(), "session renewal: read user")
	require.Contains(t, logged.String(), "store down")

	// A cancelled request is the same case: the store did not answer, so nothing is concluded from it.
	// It is not reported at the same level, though. A client that disconnects mid-request arrives
	// here through this very branch, and an error line per disconnect buries the failures an operator
	// has to act on, so cancellation is debug and the outage above stays an error.
	s.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.Store = swapUsers{Store: st, users: failingUsers{UserRepo: st.Users(), err: context.Canceled}}
	logged.Reset()
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Empty(t, rr.Result().Cookies(), "a cancelled request does not clear the cookies")
	require.Contains(t, logged.String(), "session renewal: read user", "and it is still reported")
	require.Contains(t, logged.String(), "level=DEBUG")
	require.NotContains(t, logged.String(), "level=ERROR", "a client disconnect is not an error")

	logged.Reset()
	_, err = s.Authenticate(withSession(t, codec, claims))
	require.ErrorIs(t, err, context.Canceled)
	require.Contains(t, logged.String(), "session authenticate: read user")
	require.Contains(t, logged.String(), "level=DEBUG")
	require.NotContains(t, logged.String(), "level=ERROR", "the same on the authenticate path")

	// A row that is genuinely gone is the definitive case, and still clears both cookies.
	s.Store = swapUsers{Store: st, users: failingUsers{UserRepo: st.Users(), err: store.ErrNotFound}}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, withSession(t, codec, claims))
	require.Len(t, rr.Result().Cookies(), 2)
	for _, c := range rr.Result().Cookies() {
		require.Equal(t, -1, c.MaxAge, "cleared")
	}
	_, err = s.Authenticate(withSession(t, codec, claims))
	require.ErrorIs(t, err, ErrUnauthenticated, "and a missing user is refused as a credential failure")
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

func TestSessionRefusesACookieIssuedBeforeSignOut(t *testing.T) {
	s, codec, st, now := sessionFixture(t)
	ctx := context.Background()
	claims := SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	r := withSession(t, codec, claims)
	_, err := s.Authenticate(r)
	require.NoError(t, err)

	require.NoError(t, st.Users().SetSessionsValidAfter(ctx, "U", now.Add(time.Second)))
	s.Invalidate("U")
	_, err = s.Authenticate(r)
	require.ErrorIs(t, err, ErrUnauthenticated, "issued before the sign-out")

	// A cookie issued after the sign-out is good again.
	*now = now.Add(2 * time.Second)
	fresh := SessionClaims{UserID: "U", IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()}
	_, err = s.Authenticate(withSession(t, codec, fresh))
	require.NoError(t, err)

	// Renewal past half the TTL clears both cookies for a signed-out member, as for a disabled one,
	// rather than re-issuing a fresh pair.
	*now = now.Add(31 * time.Minute)
	rr := httptest.NewRecorder()
	s.Renew(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rr, r)
	cleared := 0
	for _, c := range rr.Result().Cookies() {
		if c.MaxAge == -1 {
			cleared++
		}
	}
	require.Equal(t, 2, cleared)
}
