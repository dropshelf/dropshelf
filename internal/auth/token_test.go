package auth

import (
	"context"
	"net/http/httptest"
	"strings"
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
