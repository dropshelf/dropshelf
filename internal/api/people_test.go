package api

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestPeopleAddChangeAndRemove(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "crew")

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/crew/people", user: "alice", body: `{"email":"Bob@Example.com","role":"editor"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, "bob@example.com", out["email"])
	require.Equal(t, "editor", out["role"])

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/crew/people", user: "alice", body: `{"email":"bob@example.com","role":"viewer"}`})
	require.Equal(t, 200, rr.Code, "a known address is updated, not created")
	require.Equal(t, "viewer", out["role"])

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/crew/people", user: "alice", body: `{"email":"x@example.com","role":"owner"}`})
	require.Equal(t, 400, rr.Code, "only viewer and editor")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/crew/people", user: "alice"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, "viewer", items[0].(map[string]any)["role"])

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/crew/people/bob%40example.com", user: "alice"})
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/crew/viewers", user: "alice"})
	require.Equal(t, 404, rr.Code, "the old path is gone")
}

func TestPostWithoutRoleKeepsTheRole(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "keep")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/keep/people", user: "alice", body: `{"email":"bob@example.com","role":"editor"}`})
	require.Equal(t, 201, rr.Code)
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/keep/people", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 200, rr.Code)
	require.Equal(t, "editor", out["role"], "re-adding without a role never demotes")
	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/keep/people", user: "alice", body: `{"email":"new@example.com"}`})
	require.Equal(t, 201, rr.Code)
	require.Equal(t, "viewer", out["role"], "a new address without a role is a viewer")
}

func TestRoleChangeTakesEffectAtOnce(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "swap")
	f.do(t, call{method: "POST", path: "/api/v1/drops/swap/people", user: "alice", body: `{"email":"bob@example.com","role":"editor"}`})
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/swap", user: "bob", body: `{"retention":"30d"}`})
	require.Equal(t, 200, rr.Code)
	f.do(t, call{method: "POST", path: "/api/v1/drops/swap/people", user: "alice", body: `{"email":"bob@example.com","role":"viewer"}`})
	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/swap", user: "bob", body: `{"retention":"7d"}`})
	require.Equal(t, 403, rr.Code, "the next request already sees the viewer")
}

func TestPeopleCap(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "crowd")
	for i := 0; i < 200; i++ {
		rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/crowd/people", user: "alice", body: fmt.Sprintf(`{"email":"p%d@example.com"}`, i)})
		require.Equal(t, 201, rr.Code)
	}
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/crowd/people", user: "alice", body: `{"email":"one-more@example.com"}`})
	require.Equal(t, 409, rr.Code)
	require.Contains(t, out["detail"], "200")
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/crowd/people", user: "alice", body: `{"email":"p0@example.com","role":"editor"}`})
	require.Equal(t, 200, rr.Code, "changing an existing person's role is not a new person")
}

func TestDropCarriesTheCallersRoleAndSharedListsIt(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "ours")
	f.deployDrop(t, "alice", "not-shared")
	f.do(t, call{method: "POST", path: "/api/v1/drops/ours/people", user: "alice", body: `{"email":"bob@example.com","role":"editor"}`})
	_, out := f.do(t, call{method: "GET", path: "/api/v1/drops/ours", user: "alice"})
	require.Equal(t, "owner", out["role"])
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/ours", user: "bob"})
	require.Equal(t, "editor", out["role"])
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/not-shared", user: "bob"})
	require.Nil(t, out["role"], "a member seeing a public drop with no grant has no role")
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops/ours", user: "admin"})
	require.Nil(t, out["role"], "an admin with no grant has no role; the admin flag is separate")

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops?shared=true", user: "bob"})
	require.Equal(t, 200, rr.Code)
	items := out["items"].([]any)
	require.Len(t, items, 1)
	require.Equal(t, "ours", items[0].(map[string]any)["slug"])
	require.Equal(t, "editor", items[0].(map[string]any)["role"])
	_, out = f.do(t, call{method: "GET", path: "/api/v1/drops", user: "alice"})
	for _, it := range out["items"].([]any) {
		require.Equal(t, "owner", it.(map[string]any)["role"], "the owner's own list says owner on every row")
	}
}

func TestGrantEventsCarryTheRole(t *testing.T) {
	f, buf := eventFixture(t)
	f.deployDrop(t, "alice", "evp")
	buf.Reset()
	f.do(t, call{method: "POST", path: "/api/v1/drops/evp/people", user: "alice", body: `{"email":"bob@example.com","role":"editor"}`})
	f.do(t, call{method: "POST", path: "/api/v1/drops/evp/people", user: "alice", body: `{"email":"bob@example.com","role":"viewer"}`})
	f.do(t, call{method: "POST", path: "/api/v1/drops/evp/people", user: "alice", body: `{"email":"bob@example.com","role":"viewer"}`})
	f.do(t, call{method: "DELETE", path: "/api/v1/drops/evp/people/bob@example.com", user: "alice"})
	ev := events(buf)
	require.Len(t, ev, 3, "an unchanged re-add emits nothing")
	require.Equal(t, "grant.add", ev[0]["event"])
	require.Equal(t, map[string]any{"drop": "evp", "role": "editor"}, ev[0]["details"])
	require.Equal(t, "grant.update", ev[1]["event"])
	require.Equal(t, map[string]any{"drop": "evp", "from": "editor", "to": "viewer"}, ev[1]["details"])
	require.Equal(t, "grant.remove", ev[2]["event"])
	require.Equal(t, map[string]any{"drop": "evp", "role": "viewer"}, ev[2]["details"])
}

// countingGrants counts RolesFor calls and can be made to fail them.
type countingGrants struct {
	store.GrantRepo
	calls *int
	fail  bool
}

func (c countingGrants) RolesFor(ctx context.Context, userID string, dropIDs []string) (map[string]string, error) {
	*c.calls++
	if c.fail {
		return nil, errors.New("grants: down")
	}
	return c.GrantRepo.RolesFor(ctx, userID, dropIDs)
}

type countingGrantsStore struct {
	store.Store
	calls *int
	fail  bool
}

func (s countingGrantsStore) Grants() store.GrantRepo {
	return countingGrants{GrantRepo: s.Store.Grants(), calls: s.calls, fail: s.fail}
}

// TestAPageOfRolesIsOneQueryEvenWhenItFails: roles for a page come from one RolesFor, and a failed one
// is not retried per row; the page still answers, with null roles.
func TestAPageOfRolesIsOneQueryEvenWhenItFails(t *testing.T) {
	f := newFixture(t)
	for _, s := range []string{"r1", "r2", "r3"} {
		f.deployDrop(t, "alice", s)
		f.do(t, call{method: "POST", path: "/api/v1/drops/" + s + "/people", user: "alice", body: `{"email":"bob@example.com"}`})
	}
	for _, fail := range []bool{false, true} {
		calls := 0
		deps := f.deps
		deps.Store = countingGrantsStore{Store: f.st, calls: &calls, fail: fail}
		f.h = New(deps)
		rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops?shared=true", user: "bob"})
		require.Equal(t, 200, rr.Code, rr.Body.String())
		items := out["items"].([]any)
		require.Len(t, items, 3)
		require.Equal(t, 1, calls, "one roles query for the page (fail=%v)", fail)
		for _, it := range items {
			if fail {
				require.Nil(t, it.(map[string]any)["role"])
			} else {
				require.Equal(t, "viewer", it.(map[string]any)["role"], "a viewer's row says viewer")
			}
		}
	}
}
