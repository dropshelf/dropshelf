package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
)

func TestTokensLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"ci","expiresIn":"30d"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	plain := out["token"].(string)
	require.True(t, strings.HasPrefix(plain, "odp_"))
	require.Equal(t, plain[4:12], out["prefix"])
	require.Equal(t, "ci", out["name"])
	require.Equal(t, f.now.Add(30*24*time.Hour).Format(time.RFC3339), out["expiresAt"])
	require.Nil(t, out["lastUsedAt"])
	id := out["id"].(string)

	// The store holds the hash of exactly this plaintext, for this user.
	tok, err := f.st.Tokens().GetByHash(ctx, auth.HashToken(plain))
	require.NoError(t, err)
	require.Equal(t, "ALICE", tok.UserID)
	require.Equal(t, id, tok.ID)

	// The list never carries the plaintext.
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/tokens", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1)
	first := items[0].(map[string]any)
	require.Equal(t, id, first["id"])
	_, hasPlain := first["token"]
	require.False(t, hasPlain)
	require.NotContains(t, rr.Body.String(), plain)

	// Bob sees nothing and cannot revoke it; the 404 does not confirm the id exists.
	_, out = f.do(t, call{method: "GET", path: "/api/v1/tokens", user: "bob"})
	require.Len(t, out["items"].([]any), 0)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/tokens/" + id, user: "bob"})
	require.Equal(t, 404, rr.Code)

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/tokens/" + id, user: "alice"})
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/tokens/" + id, user: "alice"})
	require.Equal(t, 404, rr.Code, "already gone")
	_, err = f.st.Tokens().GetByHash(ctx, auth.HashToken(plain))
	require.Error(t, err)
}

func TestCreateTokenValidationDefaultAndCap(t *testing.T) {
	f := newFixture(t)
	for _, body := range []string{
		``, `{}`, `{"name":"   "}`, `{"name":"` + strings.Repeat("x", 65) + `"}`,
		`{"name":"ci","expiresIn":"soon"}`, `{"name":"ci","expiresIn":"0s"}`, `{"name":"ci","expiresIn":"-1d"}`,
	} {
		rr, _ := f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: body, contentType: "application/json"})
		require.Equal(t, 400, rr.Code, body)
	}
	// A rejected request mints nothing, so no secret exists that its caller was never shown.
	toks, err := f.st.Tokens().ListByUser(context.Background(), "ALICE")
	require.NoError(t, err)
	require.Empty(t, toks)

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"default"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, f.now.Add(90*24*time.Hour).Format(time.RFC3339), out["expiresAt"], "tokens.defaultTTL")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"long","expiresIn":"3650d"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, f.now.Add(365*24*time.Hour).Format(time.RFC3339), out["expiresAt"], "silently capped at tokens.maxTTL")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":" trimmed ","expiresIn":"12h"}`})
	require.Equal(t, 201, rr.Code)
	require.Equal(t, "trimmed", out["name"])
	require.Equal(t, f.now.Add(12*time.Hour).Format(time.RFC3339), out["expiresAt"], "Go durations work too")
}

func TestTokenWritesNeedASession(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// A token Alice minted from her session is what a bearer-token caller must not be able to touch:
	// the id below exists and belongs to the very user that token authenticates as, so a 404 could
	// not stand in for the refusal.
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"ci"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	id := out["id"].(string)

	f.users["robot"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken}
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "robot", body: `{"name":"x"}`})
	require.Equal(t, 403, rr.Code, "a token cannot mint tokens")
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/tokens/" + id, user: "robot"})
	require.Equal(t, 403, rr.Code, "nor revoke them")
	rr, out = f.do(t, call{method: "GET", path: "/api/v1/tokens", user: "robot"})
	require.Equal(t, 200, rr.Code, "listing is harmless, no plaintext is returned")
	require.Len(t, out["items"].([]any), 1)
	require.NotContains(t, out["items"].([]any)[0].(map[string]any), "token")

	// The single-user mode's principal is neither a session nor a token, and must keep both writes:
	// it is how a local instance is used, and narrowing the check to KindSession would break it.
	f.users["local"] = &auth.Principal{UserID: "BOB", Email: "bob@example.com", Name: "Bob", Admin: true, Kind: auth.KindNone}
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "local", body: `{"name":"local"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/tokens/" + out["id"].(string), user: "local"})
	require.Equal(t, 204, rr.Code)

	// Both refusals happen before the store, not after it: nothing was minted and nothing revoked.
	toks, err := f.st.Tokens().ListByUser(ctx, "ALICE")
	require.NoError(t, err)
	require.Len(t, toks, 1)
	require.Equal(t, id, toks[0].ID)
}
