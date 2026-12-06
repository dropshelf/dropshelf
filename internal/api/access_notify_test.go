package api

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/store"
)

// bell is user's notification items of kind, as the dashboard reads them.
func (f *fixture) bell(t *testing.T, user, kind string) []map[string]any {
	t.Helper()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: user})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	var got []map[string]any
	for _, it := range out["items"].([]any) {
		if m := it.(map[string]any); m["kind"] == kind {
			got = append(got, m)
		}
	}
	return got
}

func TestAddingAPersonTellsThem(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "crew")

	// In another case than the account's address: the line is still the account's.
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/crew/people", user: "alice", body: `{"email":"BOB@example.com","role":"viewer"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	got := f.bell(t, "bob", store.NotifyAccessAdded)
	require.Len(t, got, 1)
	require.Equal(t, "", got[0]["commentId"])
	require.Equal(t, "ALICE", got[0]["actor"].(map[string]any)["id"])
	require.Equal(t, "crew", got[0]["drop"].(map[string]any)["slug"])

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/crew/people", user: "alice", body: `{"email":"bob@example.com","role":"editor"}`})
	require.Equal(t, 200, rr.Code)
	require.Len(t, f.bell(t, "bob", store.NotifyAccessAdded), 1, "a change of role tells nobody")

	rr, _ = f.do(t, call{method: "DELETE", path: "/api/v1/drops/crew/people/bob%40example.com", user: "alice"})
	require.Equal(t, 204, rr.Code)
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/crew/people", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 201, rr.Code)
	require.Len(t, f.bell(t, "bob", store.NotifyAccessAdded), 2, "removed and added again: told again")

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/crew/people", user: "alice", body: `{"email":"nobody-yet@example.com"}`})
	require.Equal(t, 201, rr.Code, "an address with no account is added")
	require.Empty(t, f.bell(t, "alice", store.NotifyAccessAdded))
	require.Len(t, f.bell(t, "bob", store.NotifyAccessAdded), 2)
}

func TestAddingAPersonAnswersTheirAsk(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "asked")
	ctx := context.Background()
	drop, err := f.st.Drops().GetBySlug(ctx, "asked")
	require.NoError(t, err)
	wrote, err := access.Ask(ctx, f.st.Notifications(), drop, "BOB", f.now)
	require.NoError(t, err)
	require.True(t, wrote)
	require.Equal(t, false, f.bell(t, "alice", store.NotifyAccessRequest)[0]["read"])

	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/asked/people", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 201, rr.Code)
	require.Equal(t, true, f.bell(t, "alice", store.NotifyAccessRequest)[0]["read"], "being added answers the ask")
}

func TestTheBellListsAnAskWithoutAComment(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "ask-bell")
	ctx := context.Background()
	drop, err := f.st.Drops().GetBySlug(ctx, "ask-bell")
	require.NoError(t, err)
	_, err = access.Ask(ctx, f.st.Notifications(), drop, "BOB", f.now)
	require.NoError(t, err)

	rr, out := f.do(t, call{method: "GET", path: "/api/v1/me/notifications", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.EqualValues(t, 1, out["unread"])
	require.EqualValues(t, 0, out["unreadChangeRequests"], "an ask does not turn the bell amber")
	item := out["items"].([]any)[0].(map[string]any)
	require.Equal(t, store.NotifyAccessRequest, item["kind"])
	require.Equal(t, "", item["commentId"])
	require.Equal(t, false, item["threadIsMine"])
	require.Equal(t, "BOB", item["actor"].(map[string]any)["id"])
}

// The line is a courtesy: when it cannot be written, the person is still added and the add answers
// as it always does, and the failure is logged where an operator will see it.
func TestAFailedLineStillAddsThePerson(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "courtesy")
	var logged strings.Builder
	f.deps.Log = slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError}))
	f.deps.Store = failingNotifications{f.st}
	f.h = New(f.deps)

	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/courtesy/people", user: "alice", body: `{"email":"bob@example.com"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	drop, err := f.st.Drops().GetBySlug(context.Background(), "courtesy")
	require.NoError(t, err)
	grants, err := f.st.Grants().ListByDrop(context.Background(), drop.ID)
	require.NoError(t, err)
	require.Len(t, grants, 1, "the person is added")
	require.Contains(t, logged.String(), "the added person could not be told")
}

// An admin adding the owner's own address to the owner's drop tells nobody: the owner already has
// the drop, and "shared your drop with you" says nothing true.
func TestAddingTheOwnersAddressTellsNobody(t *testing.T) {
	f := newFixture(t)
	f.deployDrop(t, "alice", "mine")
	rr, _ := f.do(t, call{method: "POST", path: "/api/v1/drops/mine/people", user: "admin", body: `{"email":"alice@example.com"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Empty(t, f.bell(t, "alice", store.NotifyAccessAdded))
}
