package access

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// TestTheMatrix pins design 2026-10-04 section 7.2 for the three functions, over the real grants repo
// so every lookup is the one production makes.
func TestTheMatrix(t *testing.T) {
	db := lifecycletest.Postgres(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 4, 10, 0, 0, 0, time.UTC)
	for _, id := range []string{"OWNER", "EDITOR", "VIEWER", "OTHER", "ADMIN"} {
		require.NoError(t, db.Users().Create(ctx, &store.User{ID: id, Email: strings.ToLower(id) + "@example.com", CreatedAt: now, LastLoginAt: now}))
	}
	drop := &store.Drop{Type: store.TypeSite, ID: "S", Slug: "s", OwnerID: "OWNER", Visibility: store.VisibilityPublic, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, db.Drops().Create(ctx, drop))
	add := func(email, role string) {
		require.NoError(t, db.Grants().Add(ctx, &store.Grant{DropID: "S", Email: email, Role: role, AddedBy: "OWNER", AddedAt: now}))
	}
	add("editor@example.com", store.RoleEditor)
	add("viewer@example.com", store.RoleViewer)
	add("pending@example.com", store.RoleEditor)
	// The invitee now has a user row, but nothing resolved the grant: Users().Create does not, only a
	// login's ResolveForUser does. So the row stays pending while a user with its address exists.
	require.NoError(t, db.Users().Create(ctx, &store.User{ID: "PENDING", Email: "pending@example.com", CreatedAt: now, LastLoginAt: now}))
	grants, err := db.Grants().ListByDrop(ctx, "S")
	require.NoError(t, err)
	for _, g := range grants {
		if g.Email == "pending@example.com" {
			require.Nil(t, g.UserID, "the fixture needs the grant unresolved")
		}
	}

	owner, editor, viewer := auth.Principal{UserID: "OWNER"}, auth.Principal{UserID: "EDITOR"}, auth.Principal{UserID: "VIEWER"}
	other, admin, anon := auth.Principal{UserID: "OTHER"}, auth.Principal{UserID: "ADMIN", Admin: true}, auth.Principal{}
	pendingUser := auth.Principal{UserID: "PENDING"}

	type want struct{ view, edit, administer bool }
	for _, tc := range []struct {
		vis  string
		p    auth.Principal
		want want
	}{
		{store.VisibilityPublic, owner, want{true, true, true}},
		{store.VisibilityPublic, editor, want{true, true, false}},
		{store.VisibilityPublic, viewer, want{true, false, false}},
		{store.VisibilityPublic, pendingUser, want{true, false, false}},
		{store.VisibilityPublic, other, want{true, false, false}},
		{store.VisibilityPublic, admin, want{true, true, true}},
		{store.VisibilityPublic, anon, want{true, false, false}},
		{store.VisibilityRestricted, owner, want{true, true, true}},
		{store.VisibilityRestricted, editor, want{true, true, false}},
		{store.VisibilityRestricted, viewer, want{true, false, false}},
		{store.VisibilityRestricted, pendingUser, want{false, false, false}},
		{store.VisibilityRestricted, other, want{false, false, false}},
		{store.VisibilityRestricted, admin, want{true, true, true}},
		{store.VisibilityRestricted, anon, want{false, false, false}},
		// Private is the owner's and admins' alone (design 2026-10-18 section 4): the people on the
		// list keep their rows and lose their access until it is restricted again.
		{store.VisibilityPrivate, owner, want{true, true, true}},
		{store.VisibilityPrivate, editor, want{false, false, false}},
		{store.VisibilityPrivate, viewer, want{false, false, false}},
		{store.VisibilityPrivate, pendingUser, want{false, false, false}},
		{store.VisibilityPrivate, other, want{false, false, false}},
		{store.VisibilityPrivate, admin, want{true, true, true}},
		{store.VisibilityPrivate, anon, want{false, false, false}},
	} {
		s := *drop
		s.Visibility = tc.vis
		v, err := CanView(ctx, db.Grants(), tc.p, &s)
		require.NoError(t, err)
		e, err := CanEdit(ctx, db.Grants(), tc.p, &s)
		require.NoError(t, err)
		a := CanAdminister(tc.p, &s)
		require.Equal(t, tc.want, want{v, e, a}, "%s as %q", tc.vis, tc.p.UserID)
	}
}

// recordingGrants is a GrantRepo that answers Role from a fixed script and remembers every call, so
// a test can pin both the answer and the fact that the lookup happened at all.
type recordingGrants struct {
	role string
	err  error
	call [][2]string // drop id, user id, one entry per Role
}

func (g *recordingGrants) Role(_ context.Context, dropID, userID string) (string, error) {
	g.call = append(g.call, [2]string{dropID, userID})
	return g.role, g.err
}

func (g *recordingGrants) CountByDrop(context.Context, string) (int, error) { panic("not used") }
func (g *recordingGrants) RolesFor(context.Context, string, []string) (map[string]string, error) {
	panic("not used")
}

func (g *recordingGrants) Add(context.Context, *store.Grant) error      { panic("not used") }
func (g *recordingGrants) Remove(context.Context, string, string) error { panic("not used") }
func (g *recordingGrants) ListByDrop(context.Context, string) ([]store.Grant, error) {
	panic("not used")
}
func (g *recordingGrants) ResolveForUser(context.Context, string, string) error { panic("not used") }
func (g *recordingGrants) DeleteByDrop(context.Context, string) error           { panic("not used") }

var _ store.GrantRepo = (*recordingGrants)(nil)

// TestCanViewConsultsTheGrantsOnlyWhereItMust proves which visibilities reach the grants table and
// which are settled by the row alone. Dropping the lookup from the restricted branch turns the
// first case red on the call count, not only on the answer.
func TestCanViewConsultsTheGrantsOnlyWhereItMust(t *testing.T) {
	ctx := context.Background()
	other := auth.Principal{UserID: "OTHER"}
	drop := func(v string) *store.Drop {
		return &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "OWNER", Visibility: v}
	}

	for _, role := range []string{store.RoleViewer, store.RoleEditor} {
		g := &recordingGrants{role: role}
		ok, err := CanView(ctx, g, other, drop(store.VisibilityRestricted))
		require.NoError(t, err)
		require.True(t, ok, "a resolved %s grant opens a restricted drop", role)
		require.Equal(t, [][2]string{{"S", "OTHER"}}, g.call, "restricted must ask the grants table, by drop and user id")
	}

	g := &recordingGrants{}
	ok, err := CanView(ctx, g, other, drop(store.VisibilityRestricted))
	require.NoError(t, err)
	require.False(t, ok, "no grant, no sight")
	require.Len(t, g.call, 1)

	// Public is decided by the row. A lookup here would be a needless query, and the panicking
	// methods above say the rest of the repo is off limits too.
	for _, v := range []string{store.VisibilityPublic, ""} {
		g = &recordingGrants{role: store.RoleViewer}
		ok, err := CanView(ctx, g, other, drop(v))
		require.NoError(t, err)
		require.True(t, ok, "visibility %q is open", v)
		require.Empty(t, g.call, "visibility %q must not touch the grants table", v)
	}

	// The owner and the admin are answered before any lookup, restricted or not.
	for _, p := range []auth.Principal{{UserID: "OWNER"}, {UserID: "ADMIN", Admin: true}} {
		g = &recordingGrants{}
		ok, err := CanView(ctx, g, p, drop(store.VisibilityRestricted))
		require.NoError(t, err)
		require.True(t, ok, "%s sees a restricted drop without a grant", p.UserID)
		require.Empty(t, g.call)
	}

	// Anything but public, an unknown value included, is decided by the grant: closed to everyone
	// without one, open to anyone with one, so CanEdit can never be true where CanView is false.
	g = &recordingGrants{}
	ok, err = CanView(ctx, g, other, drop("wat"))
	require.NoError(t, err)
	require.False(t, ok, "a value the code does not know is not an open door")
	require.Len(t, g.call, 1)
}

// TestEditImpliesView pins section 7's "CanEdit implies CanView" on every visibility a Drop can carry,
// odd ones included, for every role.
func TestEditImpliesView(t *testing.T) {
	ctx := context.Background()
	for _, vis := range []string{store.VisibilityPublic, store.VisibilityRestricted, "", "private", "wat"} {
		for _, role := range []string{"", store.RoleViewer, store.RoleEditor} {
			d := &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "OWNER", Visibility: vis}
			p := auth.Principal{UserID: "X"}
			e, err := CanEdit(ctx, &recordingGrants{role: role}, p, d)
			require.NoError(t, err)
			v, err := CanView(ctx, &recordingGrants{role: role}, p, d)
			require.NoError(t, err)
			if e {
				require.True(t, v, "visibility %q, role %q: edit without view", vis, role)
			}
		}
	}
}

// TestCanEditAsksTheRoleAndNeedsEditor pins that only an editor grant edits: a viewer grant is sight.
func TestCanEditAsksTheRoleAndNeedsEditor(t *testing.T) {
	ctx := context.Background()
	d := &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityPublic}
	g := &recordingGrants{role: store.RoleViewer}
	ok, err := CanEdit(ctx, g, auth.Principal{UserID: "X"}, d)
	require.NoError(t, err)
	require.False(t, ok, "a viewer grant does not edit")
	g = &recordingGrants{role: store.RoleEditor}
	ok, err = CanEdit(ctx, g, auth.Principal{UserID: "X"}, d)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, [][2]string{{"S", "X"}}, g.call)
	for _, p := range []auth.Principal{{UserID: "OWNER"}, {UserID: "ADMIN", Admin: true}} {
		g = &recordingGrants{}
		ok, err = CanEdit(ctx, g, p, d)
		require.NoError(t, err)
		require.True(t, ok, "%s edits without a grant", p.UserID)
		require.Empty(t, g.call, "and without a lookup")
	}
	g = &recordingGrants{role: store.RoleEditor}
	ok, err = CanEdit(ctx, g, auth.Principal{}, d)
	require.NoError(t, err)
	require.False(t, ok, "nobody holds no grant")
	require.Empty(t, g.call, "and is not looked up")
	boom := errors.New("grants: down")
	ok, err = CanEdit(ctx, &recordingGrants{role: store.RoleEditor, err: boom}, auth.Principal{UserID: "X"}, d)
	require.ErrorIs(t, err, boom)
	require.False(t, ok, "an unreadable grants table must not let anyone edit")
}

// TestCanViewReturnsTheLookupError pins the error path: a grants table that cannot answer is
// neither a yes nor a no.
func TestCanViewReturnsTheLookupError(t *testing.T) {
	boom := errors.New("grants: down")
	g := &recordingGrants{role: store.RoleViewer, err: boom}
	ok, err := CanView(context.Background(), g, auth.Principal{UserID: "OTHER"},
		&store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityRestricted})
	require.ErrorIs(t, err, boom)
	require.False(t, ok, "an unreadable grants table must not open the drop")
	require.Len(t, g.call, 1)
}

// TestAnonymousIsNobody covers the zero principal the drop host hands in for a visitor with no
// session, including against a drop whose OwnerID is empty. Two empty strings are not an owner.
func TestAnonymousIsNobody(t *testing.T) {
	ctx := context.Background()
	var anon auth.Principal

	ownerless := &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: ""}
	require.False(t, CanAdminister(anon, ownerless), "an empty user id matches no owner, not even an empty one")
	require.False(t, CanAdminister(auth.Principal{UserID: "OTHER"}, ownerless))
	require.True(t, CanAdminister(auth.Principal{UserID: "OWNER"}, &store.Drop{Type: store.TypeSite, OwnerID: "OWNER"}))
	require.True(t, CanAdminister(auth.Principal{UserID: "OTHER", Admin: true}, ownerless), "an admin administers any drop")

	// Public is public to a visitor with no session; restricted is not, and is refused without
	// asking the grants table about the empty user id.
	g := &recordingGrants{role: store.RoleEditor}
	ok, err := CanView(ctx, g, anon, &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityPublic})
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = CanView(ctx, g, anon, &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityRestricted})
	require.NoError(t, err)
	require.False(t, ok, "no session, no grant")
	ok, err = CanEdit(ctx, g, anon, &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityPublic})
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, g.call, "an empty user id is settled without a query")
	ok, err = CanEdit(ctx, g, anon, &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: ""})
	require.NoError(t, err)
	require.False(t, ok, "nobody edits an ownerless drop either")
	require.Empty(t, g.call)
	// The ownerless drop is not a back door either, whatever it says.
	ok, err = CanView(ctx, g, anon, &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "", Visibility: store.VisibilityRestricted})
	require.NoError(t, err)
	require.False(t, ok, "restricted on an ownerless drop")
}
