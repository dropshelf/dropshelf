package auth

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestNewTokenShape(t *testing.T) {
	plain, hash, prefix, err := NewToken()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(plain, "odp_"))
	require.Len(t, plain, 4+43, "odp_ plus 32 random bytes in base64url")
	require.Equal(t, HashToken(plain), hash)
	require.Len(t, hash, 64)
	require.Equal(t, plain[4:12], prefix)
	other, _, _, err := NewToken()
	require.NoError(t, err)
	require.NotEqual(t, plain, other)
}

func TestTokenAuth(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	u := &store.User{ID: "U", Email: "u@example.com", CreatedAt: T0, LastLoginAt: T0}
	require.NoError(t, st.Users().Create(ctx, u))
	plain, hash, prefix, err := NewToken()
	require.NoError(t, err)
	require.NoError(t, st.Tokens().Create(ctx, &store.Token{ID: "T1", UserID: "U", Name: "ci", TokenHash: hash, Prefix: prefix, ExpiresAt: T0.Add(time.Hour), CreatedAt: T0}))
	now := T0
	a := &TokenAuth{Store: st, Now: func() time.Time { return now }}

	req := func(authz string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		if authz != "" {
			r.Header.Set("Authorization", authz)
		}
		rr := httptest.NewRecorder()
		p, err := a.Authenticate(r)
		if err != nil {
			rr.WriteHeader(401)
			return rr
		}
		rr.Header().Set("X-User", p.UserID)
		rr.Header().Set("X-Kind", string(p.Kind))
		rr.WriteHeader(200)
		return rr
	}
	rr := req("Bearer " + plain)
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "U", rr.Header().Get("X-User"))
	require.Equal(t, string(KindToken), rr.Header().Get("X-Kind"))
	require.Equal(t, 200, req("bearer "+plain).Code, "scheme is case-insensitive")
	require.Equal(t, 401, req("").Code)
	require.Equal(t, 401, req("Bearer odp_wrong").Code)
	require.Equal(t, 401, req("Bearer notatoken").Code)

	// The odp_ prefix is the contract and is checked before the store is touched, so a row whose hash
	// matches a credential without the prefix still does not authenticate.
	require.NoError(t, st.Tokens().Create(ctx, &store.Token{ID: "T2", UserID: "U", Name: "unprefixed", TokenHash: HashToken("notatoken"), Prefix: "notatoke", ExpiresAt: T0.Add(time.Hour), CreatedAt: T0}))
	require.Equal(t, 401, req("Bearer notatoken").Code, "not an odp_ credential")

	// last_used_at is written once, then not again within a minute.
	tok, err := st.Tokens().GetByHash(ctx, hash)
	require.NoError(t, err)
	require.NotNil(t, tok.LastUsedAt)
	first := *tok.LastUsedAt
	now = now.Add(30 * time.Second)
	require.Equal(t, 200, req("Bearer "+plain).Code)
	tok, err = st.Tokens().GetByHash(ctx, hash)
	require.NoError(t, err)
	require.True(t, tok.LastUsedAt.Equal(first), "not touched within a minute")
	now = now.Add(31 * time.Second)
	require.Equal(t, 200, req("Bearer "+plain).Code)
	tok, err = st.Tokens().GetByHash(ctx, hash)
	require.NoError(t, err)
	require.True(t, tok.LastUsedAt.After(first), "touched after a minute")

	// Expired and disabled both fail closed.
	now = T0.Add(2 * time.Hour)
	require.Equal(t, 401, req("Bearer "+plain).Code, "expired")
	now = T0
	require.Equal(t, 200, req("Bearer "+plain).Code, "and it is the clock, not the token, that expired it")
	dis := T0
	u.DisabledAt = &dis
	require.NoError(t, st.Users().Update(ctx, u))
	require.Equal(t, 401, req("Bearer "+plain).Code, "disabled user")
}

// swapTokens is st with its token repository replaced.
type swapTokens struct {
	store.Store
	tokens store.TokenRepo
}

func (s swapTokens) Tokens() store.TokenRepo { return s.tokens }

// flakyTokens fails TouchUsed while err is set and counts every attempt, so a test can tell a write
// that landed from one that was merely tried.
type flakyTokens struct {
	store.TokenRepo
	mu       sync.Mutex
	err      error
	attempts int
}

func (f *flakyTokens) TouchUsed(ctx context.Context, id string, at time.Time) error {
	f.mu.Lock()
	f.attempts++
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.TokenRepo.TouchUsed(ctx, id, at)
}

func (f *flakyTokens) fail(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *flakyTokens) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts
}

// TestTokenUsageWriteFailuresAreSurfacedAndRetried pins the throttle to writes that succeeded. An
// attempt that failed must not spend the minute: it loses the usage data and then suppresses the
// retry that would have recovered it.
func TestTokenUsageWriteFailuresAreSurfacedAndRetried(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	require.NoError(t, st.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: T0, LastLoginAt: T0}))
	plain, hash, prefix, err := NewToken()
	require.NoError(t, err)
	require.NoError(t, st.Tokens().Create(ctx, &store.Token{ID: "T1", UserID: "U", Name: "ci", TokenHash: hash, Prefix: prefix, ExpiresAt: T0.Add(time.Hour), CreatedAt: T0}))

	tokens := &flakyTokens{TokenRepo: st.Tokens(), err: errStoreDown}
	var logged strings.Builder
	now := T0
	a := &TokenAuth{Store: swapTokens{Store: st, tokens: tokens}, Now: func() time.Time { return now },
		Log: slog.New(slog.NewTextHandler(&logged, nil))}
	authenticate := func() (*Principal, error) {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+plain)
		return a.Authenticate(r)
	}

	// The token is valid, so the request authenticates whatever the bookkeeping does. The failure is
	// reported rather than dropped, and nothing was recorded.
	p, err := authenticate()
	require.NoError(t, err, "bookkeeping is not an authorization decision")
	require.Equal(t, "U", p.UserID)
	require.Equal(t, 1, tokens.count())
	require.Contains(t, logged.String(), "token last_used_at write failed")
	require.Contains(t, logged.String(), "store down")
	tok, err := st.Tokens().GetByHash(ctx, hash)
	require.NoError(t, err)
	require.Nil(t, tok.LastUsedAt)

	// The throttle did not move, so the next request tries again inside the same minute.
	_, err = authenticate()
	require.NoError(t, err)
	require.Equal(t, 2, tokens.count(), "a failed write does not spend the minute")

	// Once the store recovers the write lands, and only then does the throttle hold.
	tokens.fail(nil)
	_, err = authenticate()
	require.NoError(t, err)
	require.Equal(t, 3, tokens.count())
	tok, err = st.Tokens().GetByHash(ctx, hash)
	require.NoError(t, err)
	require.NotNil(t, tok.LastUsedAt)
	require.True(t, tok.LastUsedAt.Equal(T0))

	now = T0.Add(30 * time.Second)
	_, err = authenticate()
	require.NoError(t, err)
	require.Equal(t, 3, tokens.count(), "a write that landed throttles the next minute")
	now = T0.Add(61 * time.Second)
	_, err = authenticate()
	require.NoError(t, err)
	require.Equal(t, 4, tokens.count(), "and the minute expires as before")
}

// TestTokenAuthDistinguishesAnOutageFromARejection matches the token path to the session path: a store
// that does not answer is reported as itself, not as a bad token.
func TestTokenAuthDistinguishesAnOutageFromARejection(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	require.NoError(t, st.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: T0, LastLoginAt: T0}))
	plain, hash, prefix, err := NewToken()
	require.NoError(t, err)
	require.NoError(t, st.Tokens().Create(ctx, &store.Token{ID: "T1", UserID: "U", Name: "ci", TokenHash: hash, Prefix: prefix, ExpiresAt: T0.Add(time.Hour), CreatedAt: T0}))
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Bearer "+plain)

	a := &TokenAuth{Store: swapUsers{Store: st, users: failingUsers{UserRepo: st.Users(), err: errStoreDown}},
		Now: func() time.Time { return T0 }}
	_, err = a.Authenticate(r)
	require.ErrorIs(t, err, errStoreDown)
	require.NotErrorIs(t, err, ErrUnauthenticated, "an outage is not a rejected token")

	a.Store = swapUsers{Store: st, users: failingUsers{UserRepo: st.Users(), err: store.ErrNotFound}}
	_, err = a.Authenticate(r)
	require.ErrorIs(t, err, ErrUnauthenticated, "a missing user is a credential failure")
}
