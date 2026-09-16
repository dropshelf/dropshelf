package access

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
)

// TestCanViewIsTheTable pins section 5.1 of the design row by row, over the real grants repo so the
// grant lookup is the one production makes.
func TestCanViewIsTheTable(t *testing.T) {
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	now := time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)
	for _, id := range []string{"OWNER", "GRANTEE", "OTHER", "ADMIN"} {
		require.NoError(t, db.Users().Create(ctx, &store.User{ID: id, Email: id + "@example.com", CreatedAt: now, LastLoginAt: now}))
	}
	site := &store.Site{ID: "S", Slug: "s", OwnerID: "OWNER", CreatedAt: now, UpdatedAt: now}
	require.NoError(t, db.Sites().Create(ctx, site))
	require.NoError(t, db.Grants().Add(ctx, &store.Grant{SiteID: "S", Email: "grantee@example.com", AddedBy: "OWNER", AddedAt: now}))

	owner := auth.Principal{UserID: "OWNER"}
	grantee := auth.Principal{UserID: "GRANTEE"}
	other := auth.Principal{UserID: "OTHER"}
	admin := auth.Principal{UserID: "ADMIN", Admin: true}
	for _, tc := range []struct {
		visibility string
		p          auth.Principal
		want       bool
	}{
		{store.VisibilityPublic, owner, true}, {store.VisibilityPublic, grantee, true}, {store.VisibilityPublic, other, true}, {store.VisibilityPublic, admin, true},
		{store.VisibilityRestricted, owner, true}, {store.VisibilityRestricted, grantee, true}, {store.VisibilityRestricted, other, false}, {store.VisibilityRestricted, admin, true},
		{store.VisibilityPrivate, owner, true}, {store.VisibilityPrivate, grantee, false}, {store.VisibilityPrivate, other, false}, {store.VisibilityPrivate, admin, true},
		// A row from before the column has an empty value in a Site literal; it is public.
		{"", other, true},
	} {
		s := *site
		s.Visibility = tc.visibility
		got, err := CanView(ctx, db.Grants(), tc.p, &s)
		require.NoError(t, err)
		require.Equal(t, tc.want, got, "%s as %s", tc.visibility, tc.p.UserID)
	}
	require.True(t, CanManage(owner, site))
	require.True(t, CanManage(admin, site))
	require.False(t, CanManage(grantee, site), "a grant is sight, not management")
}

// recordingGrants is a GrantRepo that answers Has from a fixed script and remembers every call, so
// a test can pin both the answer and the fact that the lookup happened at all.
type recordingGrants struct {
	has  bool
	err  error
	call [][2]string // site id, user id, one entry per Has
}

func (g *recordingGrants) Has(_ context.Context, siteID, userID string) (bool, error) {
	g.call = append(g.call, [2]string{siteID, userID})
	return g.has, g.err
}

func (g *recordingGrants) Add(context.Context, *store.Grant) error      { panic("not used") }
func (g *recordingGrants) Remove(context.Context, string, string) error { panic("not used") }
func (g *recordingGrants) ListBySite(context.Context, string) ([]store.Grant, error) {
	panic("not used")
}
func (g *recordingGrants) ResolveForUser(context.Context, string, string) error { panic("not used") }
func (g *recordingGrants) DeleteBySite(context.Context, string) error           { panic("not used") }

var _ store.GrantRepo = (*recordingGrants)(nil)

// TestCanViewConsultsTheGrantsOnlyWhereItMust proves which visibilities reach the grants table and
// which are settled by the row alone. Dropping the lookup from the restricted branch turns the
// first case red on the call count, not only on the answer.
func TestCanViewConsultsTheGrantsOnlyWhereItMust(t *testing.T) {
	ctx := context.Background()
	other := auth.Principal{UserID: "OTHER"}
	site := func(v string) *store.Site { return &store.Site{ID: "S", OwnerID: "OWNER", Visibility: v} }

	g := &recordingGrants{has: true}
	ok, err := CanView(ctx, g, other, site(store.VisibilityRestricted))
	require.NoError(t, err)
	require.True(t, ok, "a resolved grant opens a restricted site")
	require.Equal(t, [][2]string{{"S", "OTHER"}}, g.call, "restricted must ask the grants table, by site and user id")

	g = &recordingGrants{has: false}
	ok, err = CanView(ctx, g, other, site(store.VisibilityRestricted))
	require.NoError(t, err)
	require.False(t, ok, "no grant, no sight")
	require.Len(t, g.call, 1)

	// The other visibilities are decided by the row. A lookup here would be a needless query, and
	// the panicking methods above say the rest of the repo is off limits too.
	for _, v := range []string{store.VisibilityPublic, "", store.VisibilityPrivate} {
		g = &recordingGrants{has: true}
		if _, err := CanView(ctx, g, other, site(v)); err != nil {
			t.Fatalf("visibility %q: %v", v, err)
		}
		require.Empty(t, g.call, "visibility %q must not touch the grants table", v)
	}

	// The owner and the admin are answered before the switch, restricted or not.
	for _, p := range []auth.Principal{{UserID: "OWNER"}, {UserID: "ADMIN", Admin: true}} {
		g = &recordingGrants{has: false}
		ok, err := CanView(ctx, g, p, site(store.VisibilityRestricted))
		require.NoError(t, err)
		require.True(t, ok, "%s sees a restricted site without a grant", p.UserID)
		require.Empty(t, g.call)
	}

	// An unknown visibility is a closed one, and it is closed without a query.
	g = &recordingGrants{has: true}
	ok, err = CanView(ctx, g, other, site("wat"))
	require.NoError(t, err)
	require.False(t, ok, "a value the code does not know is not an open door")
	require.Empty(t, g.call)
}

// TestCanViewReturnsTheLookupError pins the error path: a grants table that cannot answer is
// neither a yes nor a no.
func TestCanViewReturnsTheLookupError(t *testing.T) {
	boom := errors.New("grants: down")
	g := &recordingGrants{has: true, err: boom}
	ok, err := CanView(context.Background(), g, auth.Principal{UserID: "OTHER"},
		&store.Site{ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityRestricted})
	require.ErrorIs(t, err, boom)
	require.False(t, ok, "an unreadable grants table must not open the site")
	require.Len(t, g.call, 1)
}

// TestAnonymousIsNobody covers the zero principal the site host hands in for a visitor with no
// session, including against a site whose OwnerID is empty. Two empty strings are not an owner.
func TestAnonymousIsNobody(t *testing.T) {
	ctx := context.Background()
	var anon auth.Principal

	ownerless := &store.Site{ID: "S", OwnerID: ""}
	require.False(t, CanManage(anon, ownerless), "an empty user id matches no owner, not even an empty one")
	require.False(t, CanManage(auth.Principal{UserID: "OTHER"}, ownerless))
	require.True(t, CanManage(auth.Principal{UserID: "OWNER"}, &store.Site{OwnerID: "OWNER"}))
	require.True(t, CanManage(auth.Principal{UserID: "OTHER", Admin: true}, ownerless), "an admin manages any site")

	// Public is public to a visitor with no session; private is not; restricted is not, and is
	// refused without asking the grants table about the empty user id.
	g := &recordingGrants{has: true}
	ok, err := CanView(ctx, g, anon, &store.Site{ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityPublic})
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = CanView(ctx, g, anon, &store.Site{ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityPrivate})
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = CanView(ctx, g, anon, &store.Site{ID: "S", OwnerID: "OWNER", Visibility: store.VisibilityRestricted})
	require.NoError(t, err)
	require.False(t, ok, "no session, no grant")
	require.Empty(t, g.call, "an empty user id is settled without a query")
	// The ownerless site is not a back door either, whatever it says.
	for _, v := range []string{store.VisibilityPrivate, store.VisibilityRestricted} {
		ok, err := CanView(ctx, g, anon, &store.Site{ID: "S", OwnerID: "", Visibility: v})
		require.NoError(t, err)
		require.False(t, ok, "visibility %q on an ownerless site", v)
	}
}
