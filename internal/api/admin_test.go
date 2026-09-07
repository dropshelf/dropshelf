package api

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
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
