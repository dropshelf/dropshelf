package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
)

const testSecret = "0123456789abcdef0123456789abcdef-test-only"

func testCodec(t *testing.T) *auth.Codec {
	t.Helper()
	c, err := auth.NewCodec([]string{testSecret}, false, "drop.localhost")
	require.NoError(t, err)
	return c
}

// The seeder writes a thousand members and ten thousand drops, so the one database it may be
// pointed at by accident, a development stack's on the default port, has to be refused.
func TestRefusesForeignDatabase(t *testing.T) {
	const dev = "postgres://dropshelf:dropshelf@localhost:5432/dropshelf?sslmode=disable"
	const load = "postgres://dropshelf:dropshelf@localhost:15432/dropshelf?sslmode=disable"

	require.ErrorContains(t, checkTarget(dev, false), "15432")
	require.NoError(t, checkTarget(load, false))
	require.NoError(t, checkTarget(dev, true), "-force is the operator saying they mean it")
	require.Error(t, checkTarget("not a url at all\x00", false))
	require.Error(t, checkTarget("postgres://dropshelf@localhost/dropshelf", false), "no port is the default port, 5432")
}

func TestMemberPlan(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	members, err := planMembers(1000, testCodec(t), now)
	require.NoError(t, err)
	require.Len(t, members, 1000)

	ids, emails, tokens := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i, m := range members {
		require.False(t, m.admin, "a load member is never an admin: an admin skips the grant check the run is there to measure")
		require.NotEmpty(t, m.ID)
		require.Equal(t, auth.HashToken(m.Token), m.tokenHash, "the stored hash is the hash of the token handed out")
		ids[m.ID], emails[m.Email], tokens[m.Token] = true, true, true
		if i == 0 {
			require.Equal(t, markerEmail, m.Email, "the first member is the marker a second run looks for")
		}
	}
	require.Len(t, ids, 1000)
	require.Len(t, emails, 1000)
	require.Len(t, tokens, 1000)
}

func TestCookiesOpenAsTheirMember(t *testing.T) {
	codec := testCodec(t)
	now := time.Unix(1_800_000_000, 0)
	members, err := planMembers(2, codec, now)
	require.NoError(t, err)

	for kind, value := range map[auth.CookieKind]string{auth.CookieVisitor: members[1].Visitor, auth.CookieSession: members[1].Session} {
		var claims auth.SessionClaims
		require.NoError(t, codec.Open(kind, value, &claims), string(kind))
		require.Equal(t, members[1].ID, claims.UserID)
		require.Equal(t, now.Unix(), claims.IssuedAt)
		require.Equal(t, now.Add(cookieLife).Unix(), claims.ExpiresAt)
	}
	// A visitor cookie is not a session cookie: the kind is part of what is sealed.
	var claims auth.SessionClaims
	require.Error(t, codec.Open(auth.CookieSession, members[1].Visitor, &claims))
}

func TestSeedFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seed.json")
	want := &SeedFile{
		Base:       "http://drop.localhost:18080",
		Metrics:    "http://127.0.0.1:19090",
		Admin:      SeedMember{ID: "a", Email: "load-admin@load.invalid", Token: "odp_a", Session: "s", Visitor: "v"},
		Members:    []SeedMember{{ID: "m0", Email: markerEmail, Token: "odp_0", Session: "s0", Visitor: "v0"}},
		Public:     []string{"load-pub-0"},
		Restricted: []SeedGranted{{Slug: "load-res-0", Viewers: []int{0}}},
		Data:       []SeedData{{Slug: "load-data-0", Collection: "items"}},
		Filler:     []string{"load-f-0"},
		Files:      []string{"/app.js"},
	}
	require.NoError(t, writeSeedFile(path, want))
	got, err := readSeedFile(path)
	require.NoError(t, err)
	require.Equal(t, want, got)

	_, err = readSeedFile(filepath.Join(t.TempDir(), "absent.json"))
	require.ErrorContains(t, err, "loadkit seed", "a missing file says how to make one")
}

// A viewer who also owned a published drop would pass that drop's access check as its owner, with
// no grant read, and the run would report the cheap path as the expensive one.
func TestViewersOwnNoPublishedDrop(t *testing.T) {
	const real, members, count = 5, 1000, 50
	seen := map[int]bool{}
	for n := range real {
		viewers := viewersOf(n, real, members, count)
		require.Len(t, viewers, count)
		for _, v := range viewers {
			require.GreaterOrEqual(t, v, 3*real, "members below 3*real own the published drops")
			require.Less(t, v, members)
			require.False(t, seen[v], "with members to spare, no member views two restricted drops")
			seen[v] = true
		}
	}
	// With few members the ring wraps, and still never reaches an owner.
	for _, v := range viewersOf(4, 5, 20, 50) {
		require.GreaterOrEqual(t, v, 15)
		require.Less(t, v, 20)
	}
}

// A stack seeded yesterday is still seeded, but its cookies have run out: a run on them would get
// a refusal for every request a browser makes. Each run mints them again for the same members.
func TestRemintGivesEveryMemberFreshCookies(t *testing.T) {
	codec := testCodec(t)
	seeded := time.Now().Add(-30 * time.Hour)
	members, err := planMembers(3, codec, seeded)
	require.NoError(t, err)
	admin, err := planMember("load-admin@load.invalid", codec, seeded)
	require.NoError(t, err)
	f := &SeedFile{Admin: admin.SeedMember}
	for _, m := range members {
		f.Members = append(f.Members, m.SeedMember)
	}
	// The codec opens a cookie whatever its age; the server's session check is what refuses one
	// past its expiry.
	var stale auth.SessionClaims
	require.NoError(t, codec.Open(auth.CookieVisitor, f.Members[1].Visitor, &stale))
	require.Less(t, stale.ExpiresAt, time.Now().Unix(), "the fixture's cookies have run out")

	now := time.Now()
	require.NoError(t, remint(f, codec, now))

	for i, m := range append([]SeedMember{f.Admin}, f.Members...) {
		for kind, sealed := range map[auth.CookieKind]string{auth.CookieSession: m.Session, auth.CookieVisitor: m.Visitor} {
			var c auth.SessionClaims
			require.NoError(t, codec.Open(kind, sealed, &c), "member %d", i)
			require.Equal(t, m.ID, c.UserID)
			require.Equal(t, now.Add(cookieLife).Unix(), c.ExpiresAt)
		}
	}
	require.Equal(t, members[2].Token, f.Members[2].Token, "tokens are stored hashed and stay as they were")
	require.Equal(t, members[2].ID, f.Members[2].ID)
}

func TestSeedFileFromAnotherStackIsRefused(t *testing.T) {
	f := &SeedFile{Members: []SeedMember{{ID: "01AAA", Email: markerEmail}}}
	require.NoError(t, sameStack(f, "01AAA"))
	err := sameStack(f, "01BBB")
	require.ErrorContains(t, err, "another stack")
	require.ErrorContains(t, sameStack(&SeedFile{}, "01AAA"), "names no members")
}
