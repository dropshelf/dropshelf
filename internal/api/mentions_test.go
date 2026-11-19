package api

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// mentionable is who user may tag on slug for q, by user id, in the order answered.
func (f *fixture) mentionable(t *testing.T, slugName, user, q string) []string {
	t.Helper()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/" + slugName + "/mentionable?q=" + q, user: user})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	ids := []string{}
	for _, it := range out["items"].([]any) {
		ids = append(ids, it.(map[string]any)["id"].(string))
	}
	return ids
}

// TestWhoCanBeMentioned walks design 2026-10-24 section 17: the list is the people who can already
// open the drop, never the caller or a disabled account, filtered by a part of the name or the email.
func TestWhoCanBeMentioned(t *testing.T) {
	f := newFixture(t)
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	f.users["vic"] = f.principalLike(t, "bob", "VIC", "vic@example.com")
	f.principalLike(t, "bob", "DAN", "dan@example.com")
	require.NoError(t, f.st.Users().SetDisabled(context.Background(), "DAN", &f.now))

	f.deployDrop(t, "alice", "open")
	require.ElementsMatch(t, []string{"ADMIN", "ALICE", "KARI", "VIC"}, f.mentionable(t, "open", "bob", ""), "every member on a public drop, not the caller or a disabled account")
	require.Equal(t, []string{"KARI"}, f.mentionable(t, "open", "bob", "KARI@"), "by email, any case: the name KARI has no @")
	require.Equal(t, []string{"ALICE"}, f.mentionable(t, "open", "bob", "lic"), "by a part of the name")

	f.deployDrop(t, "alice", "team")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/team", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	f.grant(t, "team", "vic@example.com", "viewer")
	f.grant(t, "team", "nobody-yet@example.com", "viewer")
	require.ElementsMatch(t, []string{"ADMIN", "ALICE"}, f.mentionable(t, "team", "vic", ""), "the owner, the people added with an account, and admins")
	require.ElementsMatch(t, []string{"ADMIN", "VIC"}, f.mentionable(t, "team", "alice", ""))
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/team/mentionable", user: "kari"})
	require.Equal(t, 404, rr.Code, "someone who cannot see the drop does not learn who can")

	rr, _ = f.do(t, call{method: "PATCH", path: "/api/v1/drops/team", user: "alice", body: `{"visibility":"private"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, []string{"ADMIN"}, f.mentionable(t, "team", "alice", ""), "the owner and admins alone")
}

// TestTheMentionListIsByNameAndShort: at most eight people, ordered by name (the email for someone
// without one), any case.
func TestTheMentionListIsByNameAndShort(t *testing.T) {
	f := newFixture(t)
	for _, n := range []string{"zed", "Yara", "xavier", "Will", "vera", "Uma", "tor", "Siri", "rolf"} {
		f.principalLike(t, "bob", strings.ToUpper(n)+"-ID", n+"@example.com")
		require.NoError(t, f.st.Users().UpdateProfile(context.Background(), &store.User{ID: strings.ToUpper(n) + "-ID", Email: n + "@example.com", Name: n}))
	}
	f.deployDrop(t, "alice", "crowd")
	got := f.mentionable(t, "crowd", "bob", "")
	require.Equal(t, []string{"ADMIN", "ALICE", "ROLF-ID", "SIRI-ID", "TOR-ID", "UMA-ID", "VERA-ID", "WILL-ID"}, got)
}

// TestMentionsAreKeptForThoseWhoCanOpenTheDrop: a comment keeps the people it tags who can open the
// drop, once each and in order; anyone else is left out without an error, and more than ten is a 400.
func TestMentionsAreKeptForThoseWhoCanOpenTheDrop(t *testing.T) {
	f := newFixture(t)
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	f.deployDrop(t, "alice", "team")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/team", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	f.grant(t, "team", "kari@example.com", "viewer")

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/team/comments", user: "alice",
		body: `{"body":"@KARI @Bob look","mentions":["KARI","BOB","NOBODY","KARI"]}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	mentions := out["mentions"].([]any)
	require.Len(t, mentions, 1, "bob cannot open the drop and NOBODY is no one")
	require.Equal(t, map[string]any{"id": "KARI", "email": "kari@example.com", "name": "KARI"}, mentions[0])

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/team/comments", user: "kari", body: `{"body":"@Alice yes","parentId":"` + out["id"].(string) + `","mentions":["ALICE"]}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Len(t, out["mentions"].([]any), 1, "a reply can mention too")

	rr, out = f.do(t, call{method: "POST", path: "/api/v1/drops/team/comments", user: "alice", body: `{"body":"none"}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.Equal(t, []any{}, out["mentions"], "a comment without mentions has an empty list")

	many := `"` + strings.Repeat(`ALICE","`, 10) + `KARI"`
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/team/comments", user: "alice", body: `{"body":"x","mentions":[` + many + `]}`})
	require.Equal(t, 400, rr.Code, "eleven entries, before any are dropped")

	rr, out = f.do(t, call{method: "GET", path: "/api/v1/drops/team/comments", user: "alice"})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	first := out["items"].([]any)[0].(map[string]any)
	require.Len(t, first["mentions"].([]any), 1, "the list carries them")
	require.Len(t, first["replies"].([]any)[0].(map[string]any)["mentions"].([]any), 1)
}

// TestAMentionIsItsOwnNotification: someone tagged hears of it as a mention, and not also as the
// comment or reply line for the same comment; the writer tagging themselves tells nobody.
func TestAMentionIsItsOwnNotification(t *testing.T) {
	f := newFixture(t)
	f.users["ed"] = f.principalLike(t, "bob", "ED", "ed@example.com")
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	everyone := []string{"alice", "ed", "kari", "bob", "admin"}
	f.deployDrop(t, "alice", "told")
	f.grant(t, "told", "ed@example.com", "editor")

	rr, out := f.do(t, call{method: "POST", path: "/api/v1/drops/told/comments", user: "kari", body: `{"body":"@ED @Bob @KARI look","mentions":["ED","BOB","KARI"]}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	thread := out["id"].(string)
	require.ElementsMatch(t, []string{"ed", "bob"}, f.told(t, everyone, "told", "mention", "KARI"), "not kari herself")
	require.ElementsMatch(t, []string{"alice"}, f.told(t, everyone, "told", "comment", "KARI"), "ed hears only of the mention")
	n := f.notificationsOf(t, "bob")[0]
	require.Equal(t, thread, n["commentId"])
	require.Equal(t, "@ED @Bob @KARI look", n["excerpt"])

	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/told/comments", user: "ed", body: `{"body":"@KARI on it","parentId":"` + thread + `","mentions":["KARI"]}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"kari"}, f.told(t, everyone, "told", "mention", "ED"))
	require.ElementsMatch(t, []string{"alice"}, f.told(t, everyone, "told", "reply", "ED"), "the thread's author hears only of the mention")

	// A reply can mention a member who is neither the owner, an editor nor in the thread.
	rr, _ = f.do(t, call{method: "POST", path: "/api/v1/drops/told/comments", user: "alice", body: `{"body":"@Bob too","parentId":"` + thread + `","mentions":["BOB"]}`})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"bob"}, f.told(t, everyone, "told", "mention", "ALICE"))
}

// invitable is who user is offered when sharing slug for q, by user id, in the order answered.
func (f *fixture) invitable(t *testing.T, slugName, user, q string) []string {
	t.Helper()
	rr, out := f.do(t, call{method: "GET", path: "/api/v1/drops/" + slugName + "/invitable?q=" + q, user: user})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	ids := []string{}
	for _, it := range out["items"].([]any) {
		ids = append(ids, it.(map[string]any)["id"].(string))
	}
	return ids
}

// TestWhoCanBeInvited: the invite field suggests active members who are not the caller, the owner or
// already added, on a restricted drop too, and only to whoever may share the drop.
func TestWhoCanBeInvited(t *testing.T) {
	f := newFixture(t)
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	f.users["vic"] = f.principalLike(t, "bob", "VIC", "vic@example.com")
	f.principalLike(t, "bob", "DAN", "dan@example.com")
	require.NoError(t, f.st.Users().SetDisabled(context.Background(), "DAN", &f.now))

	f.deployDrop(t, "alice", "team")
	rr, _ := f.do(t, call{method: "PATCH", path: "/api/v1/drops/team", user: "alice", body: `{"visibility":"restricted"}`})
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.ElementsMatch(t, []string{"ADMIN", "BOB", "KARI", "VIC"}, f.invitable(t, "team", "alice", ""), "every active member but the caller")
	f.grant(t, "team", "VIC@example.com", "viewer")
	require.ElementsMatch(t, []string{"ADMIN", "BOB", "KARI"}, f.invitable(t, "team", "alice", ""), "someone already added is not offered again, whatever the case of the address")
	require.Equal(t, []string{"KARI"}, f.invitable(t, "team", "alice", "kari@"), "by email, any case")
	require.ElementsMatch(t, []string{"BOB", "KARI"}, f.invitable(t, "team", "admin", ""), "an admin is offered neither the owner nor themself")

	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/team/invitable", user: "vic"})
	require.Equal(t, 403, rr.Code, "a viewer may not share the drop, so is not offered anyone")
	rr, _ = f.do(t, call{method: "GET", path: "/api/v1/drops/team/invitable", user: "kari"})
	require.Equal(t, 404, rr.Code, "someone who cannot see the drop does not learn it exists")
}

// TestWhoCanBeInvitedToANewDrop: before a drop exists, the publish dialog suggests every active member
// but the caller, by name or email, to any member.
func TestWhoCanBeInvitedToANewDrop(t *testing.T) {
	f := newFixture(t)
	f.users["kari"] = f.principalLike(t, "bob", "KARI", "kari@example.com")
	f.principalLike(t, "bob", "DAN", "dan@example.com")
	require.NoError(t, f.st.Users().SetDisabled(context.Background(), "DAN", &f.now))
	ids := func(user, q string) []string {
		rr, out := f.do(t, call{method: "GET", path: "/api/v1/invitable?q=" + q, user: user})
		require.Equal(t, 200, rr.Code, rr.Body.String())
		got := []string{}
		for _, it := range out["items"].([]any) {
			got = append(got, it.(map[string]any)["id"].(string))
		}
		return got
	}
	require.NotContains(t, ids("alice", ""), "DAN", "a disabled member is not offered")
	require.NotContains(t, ids("alice", ""), "ALICE", "nor the caller")
	require.Contains(t, ids("alice", ""), "KARI")
	require.Equal(t, []string{"KARI"}, ids("bob", "KARI@"), "by email, any case")
}
