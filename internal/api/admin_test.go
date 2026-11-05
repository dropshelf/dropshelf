package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestAdminDisableAndEnableUser(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var changed []string
	f.deps.OnUserChange = func(id string) { changed = append(changed, id) }
	f.h = New(f.deps)

	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "alice", body: `{"disabled":true}`})
	require.Equal(t, 403, rr.Code, "not an admin")
	u, _ := f.st.Users().Get(ctx, "BOB")
	require.Nil(t, u.DisabledAt)
	require.Empty(t, changed, "a refused change tells the session cache nothing")

	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, f.now.Format(time.RFC3339), out["disabledAt"])
	require.Equal(t, "bob@example.com", out["email"])
	require.Equal(t, []string{"BOB"}, changed, "the session cache is told")
	u, _ = f.st.Users().Get(ctx, "BOB")
	require.NotNil(t, u.DisabledAt)

	// Disabling twice keeps the first timestamp. The clock moves so that a handler which re-stamped
	// disabled_at would answer with the new time and fail here.
	f.now = f.now.Add(time.Hour)
	_, out = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, f.now.Add(-time.Hour).Format(time.RFC3339), out["disabledAt"])

	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":false}`})
	require.Equal(t, 200, rr.Code)
	require.Nil(t, out["disabledAt"])
	u, _ = f.st.Users().Get(ctx, "BOB")
	require.Nil(t, u.DisabledAt)
	require.Len(t, changed, 3)

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/ADMIN", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, 400, rr.Code, "an admin cannot disable themselves")
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/NOBODY", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, 404, rr.Code)
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{}`})
	require.Equal(t, 400, rr.Code, "disabled is required")
	require.Len(t, changed, 3, "none of the three refusals reached the store or the cache")
}

// TestAdminPatchUserWritesBeforeInvalidating pins the order of the write and the invalidation. The
// session cache's generation counter closes the race where a read already in flight repopulates the
// cache after an Invalidate, and that guard only works if the row is committed first: a callback
// fired before the Update would let a racing reader put the row it just read, still enabled, back
// into a cache that was told to drop it. Reading the row from inside OnUserChange is what makes
// swapping the two lines fail here.
func TestAdminPatchUserWritesBeforeInvalidating(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var seen []*time.Time
	var readErr error
	f.deps.OnUserChange = func(id string) {
		u, err := f.st.Users().Get(ctx, id)
		if err != nil {
			readErr = err
			return
		}
		seen = append(seen, u.DisabledAt)
	}
	f.h = New(f.deps)

	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.NoError(t, readErr)
	require.Len(t, seen, 1)
	require.NotNil(t, seen[0], "OnUserChange ran before the row was committed")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/BOB", user: "admin", body: `{"disabled":false}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.NoError(t, readErr)
	require.Len(t, seen, 2)
	require.Nil(t, seen[1], "OnUserChange ran before the row was committed")
}

// adminUser finds one member in the admin users listing.
func adminUser(t *testing.T, f *fixture, email string) map[string]any {
	t.Helper()
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/admin/users", user: "admin"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var out struct{ Items []map[string]any }
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	for _, u := range out.Items {
		if u["email"] == email {
			return u
		}
	}
	t.Fatalf("%s is not in the listing", email)
	return nil
}

func TestAdminUsersListCarriesStats(t *testing.T) {
	f := newFixture(t)
	drop := zipOf(t, map[string]string{"index.html": "hello"})
	f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=stat-one", user: "bob", body: drop, contentType: "application/zip"})
	f.svc.Wait()

	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/admin/users", user: "alice"})
	require.Equal(t, 403, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/users", user: "admin"})
	require.Equal(t, 200, rr.Code)
	var out struct{ Items []map[string]any }
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &out))
	require.Len(t, out.Items, 3)
	bob := adminUser(t, f, "bob@example.com")
	require.Equal(t, float64(1), bob["stats"].(map[string]any)["drops"])
	require.Equal(t, float64(5), bob["stats"].(map[string]any)["liveBytes"])
	alice := adminUser(t, f, "alice@example.com")
	require.Equal(t, map[string]any{"drops": float64(0), "liveBytes": float64(0)}, alice["stats"], "a member with no drop still has stats")
}

// The last enabled admin cannot be disabled by anyone. Through the API the caller is always an
// enabled admin by the configuration, but the rule counts the store's rows, so a caller whose own row
// is not an admin's (auth.admins changed and they have not signed in since) can meet it.
func TestAdminCannotDisableTheLastEnabledAdmin(t *testing.T) {
	f := newFixture(t)
	f.users["admin2"] = f.principalLike(t, "admin", "ADMIN2", "admin2@example.com")
	rr, out := f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/ADMIN", user: "admin2", body: `{"disabled":true}`})
	require.Equal(t, 409, rr.Code, rr.Body.String())
	require.Equal(t, "Last admin", out["title"])
	u, err := f.st.Users().Get(context.Background(), "ADMIN")
	require.NoError(t, err)
	require.Nil(t, u.DisabledAt)

	// The refusal of a self-disable keeps its own words, which say what to do instead.
	rr, out = f.do(t, call{method: "PATCH", path: "/api/v1/admin/users/ADMIN", user: "admin", body: `{"disabled":true}`})
	require.Equal(t, 400, rr.Code, rr.Body.String())
	require.Equal(t, "Ask another admin to disable your account.", out["detail"])
}

func TestAdminTransferAndForceDeleteAndDropsFilters(t *testing.T) {
	f := newFixture(t)
	drop := zipOf(t, map[string]string{"index.html": strings.Repeat("x", 2000)})
	f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=tr-one&retention=1d", user: "bob", body: drop, contentType: "application/zip"})
	f.do(t, call{method: "POST", path: "/api/v1/drops?type=site&slug=tr-two&retention=forever", user: "bob", body: zipOf(t, map[string]string{"index.html": "x"}), contentType: "application/zip"})
	f.svc.Wait()

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/admin/drops/tr-one/transfer", user: "admin", body: `{"email":"alice@example.com"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, "ALICE", out["owner"].(map[string]any)["id"])
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/drops/tr-one/transfer", user: "bob", body: `{"email":"alice@example.com"}`})
	require.Equal(t, 403, rr.Code)
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/admin/drops/tr-one/transfer", user: "admin", body: `{"email":"nobody@example.com"}`})
	require.Equal(t, 404, rr.Code, "no member has that address")
	require.Equal(t, "No member has that address.", out["detail"])
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/drops/nope/transfer", user: "admin", body: `{"email":"alice@example.com"}`})
	require.Equal(t, 404, rr.Code)
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/drops/tr-one/transfer", user: "admin", body: `{}`})
	require.Equal(t, 400, rr.Code)

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/drops?expiring=7d", user: "admin"})
	require.Equal(t, 200, rr.Code)
	require.Contains(t, rr.Body.String(), `"slug":"tr-one"`)
	require.NotContains(t, rr.Body.String(), `"slug":"tr-two"`, "forever never expires")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/drops?larger=1KB", user: "admin"})
	require.Contains(t, rr.Body.String(), `"slug":"tr-one"`)
	require.NotContains(t, rr.Body.String(), `"slug":"tr-two"`)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/drops?owner=BOB", user: "admin"})
	require.NotContains(t, rr.Body.String(), `"slug":"tr-one"`)
	require.Contains(t, rr.Body.String(), `"slug":"tr-two"`)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/drops?q=two", user: "admin"})
	require.NotContains(t, rr.Body.String(), `"slug":"tr-one"`)
	require.Contains(t, rr.Body.String(), `"slug":"tr-two"`, "the search box is honoured")
	for _, bad := range []string{"expiring=soon", "expiring=0d", "larger=big", "larger=0", "limit=0"} {
		rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/drops?" + bad, user: "admin"})
		require.Equal(t, 400, rr.Code, bad)
	}
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/admin/drops", user: "alice"})
	require.Equal(t, 403, rr.Code)

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/users/BOB/transfer", user: "admin", body: `{"to":"BOB"}`})
	require.Equal(t, 400, rr.Code, "a transfer to the owner is a usage error")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/users/BOB/transfer", user: "admin", body: `{"to":"NOBODY"}`})
	require.Equal(t, 404, rr.Code)
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/admin/users/BOB/transfer", user: "alice", body: `{"to":"ALICE"}`})
	require.Equal(t, 403, rr.Code)
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/admin/users/BOB/transfer", user: "admin", body: `{"to":"ALICE"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, []any{"tr-two"}, out["moved"])
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/admin/users/BOB/transfer", user: "admin", body: `{"to":"ALICE"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, []any{}, out["moved"], "nothing left to move is an empty list, not null")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/tr-two", user: "admin"})
	require.Equal(t, 204, rr.Code, "an admin's delete is the same route; the force is in the event")
	_, err := f.st.Drops().GetBySlug(context.Background(), "tr-two")
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestAdminSettings(t *testing.T) {
	f := newFixture(t)
	last := f.now.Add(-time.Minute)
	f.deps.Settings = func() SettingsRepr {
		return SettingsRepr{Config: "server:\n  baseDomain: drop.example.com\n", Version: "t", ReaperLastRun: &last}
	}
	f.h = New(f.deps)
	rr, _ := f.do(t, call{method: "GET", path: "/api/v1/admin/settings", user: "alice"})
	require.Equal(t, 403, rr.Code)
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/admin/settings", user: "admin"})
	require.Equal(t, 200, rr.Code)
	require.Contains(t, out["config"], "baseDomain")
	require.Equal(t, "t", out["version"])
	require.Equal(t, last.Format(time.RFC3339), out["reaperLastRun"])
}

// TestAdminRevokesAnyMembersToken is the route under the toolbox's tokens revoke. A member who is not
// an admin is refused whoever owns the token, their own included, since deleteToken is theirs; an
// admin revokes anyone's, and a second revoke of the same id is a 404.
func TestAdminRevokesAnyMembersToken(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"laptop"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	id := out["id"].(string)
	remaining := func() int {
		t.Helper()
		all, err := f.st.Tokens().ListAll(ctx)
		require.NoError(t, err)
		return len(all)
	}

	for _, who := range []string{"bob", "alice"} {
		rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/admin/tokens/" + id, user: who})
		require.Equal(t, 403, rr.Code, "%s is not an admin", who)
	}
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/admin/tokens/" + id, user: ""})
	require.Equal(t, 401, rr.Code)
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/admin/tokens/" + id, user: "admin", noOrigin: true})
	require.Equal(t, 403, rr.Code, "the CSRF check runs before anything else")
	require.Equal(t, 1, remaining(), "no refusal revoked anything")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/admin/tokens/" + id, user: "admin"})
	require.Equal(t, 204, rr.Code, rr.Body.String())
	require.Zero(t, remaining())
	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/admin/tokens/" + id, user: "admin"})
	require.Equal(t, 404, rr.Code, "already revoked")
}
