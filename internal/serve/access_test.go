package serve

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/usercache"
)

// asUser is a visitor authenticator that says every request is one member, the way the visitor
// cookie does: a user id and nothing else. The admin flag is the store's to say.
type asUser struct{ id string }

func (a asUser) Authenticate(http.ResponseWriter, *http.Request) (*auth.Principal, error) {
	return &auth.Principal{UserID: a.id, Kind: auth.KindSession}, nil
}
func (asUser) Challenge(w http.ResponseWriter, _ *http.Request)                    { w.WriteHeader(418) }
func (asUser) StreamCheck(context.Context, *http.Request, time.Time) StreamVerdict { return StreamKeep }

func TestVisibilityOnTheDropHost(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	f.publish(t, "secret", map[string]string{"index.html": "shh"})

	rr := f.get("GET", "secret", "/", nil)
	require.Equal(t, 200, rr.Code, "public by default")

	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("secret")
	rr = f.get("GET", "secret", "/", nil)
	require.Equal(t, 404, rr.Code, "a private drop is refused to a member with no access")
	require.Contains(t, rr.Body.String(), "This drop is not shared with you")
	require.NotContains(t, rr.Body.String(), "shh")

	f.visitor = asUser{"U"}
	f.rebind(f.blob, 5<<20)
	rr = f.get("GET", "secret", "/", nil)
	require.Equal(t, 200, rr.Code, "the owner sees it")

	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("secret")
	f.visitor = asUser{"V"}
	f.rebind(f.blob, 5<<20)
	rr = f.get("GET", "secret", "/", nil)
	require.Equal(t, 404, rr.Code, "restricted without a grant")
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "v@example.com", AddedBy: "U", AddedAt: f.now}))
	rr = f.get("GET", "secret", "/", nil)
	require.Equal(t, 200, rr.Code, "a grant opens it on the next request, no cache in the way")
	require.NoError(t, f.st.Grants().Remove(ctx, f.drop.ID, "v@example.com"))
	rr = f.get("GET", "secret", "/", nil)
	require.Equal(t, 404, rr.Code, "and a removal closes it on the next request")

	// Private is the owner's alone (design 2026-10-18 section 4): a grant opens nothing, and the page
	// is the plain unknown one, with no owner to ask, since asking cannot help while it is private.
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "v@example.com", AddedBy: "U", AddedAt: f.now}))
	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityPrivate, f.now))
	f.drops.Invalidate("secret")
	rr = f.get("GET", "secret", "/", nil)
	require.Equal(t, 404, rr.Code, "private with a grant")
	require.NotContains(t, rr.Body.String(), "This drop is not shared with you", "no ask-the-owner page for a private drop")
	require.NotContains(t, rr.Body.String(), "shh")
	require.NoError(t, f.st.Grants().Remove(ctx, f.drop.ID, "v@example.com"))
	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("secret")

	// An admin sees everything, and the flag comes from the row, not from the cookie.
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "A", Email: "a@example.com", IsAdmin: true, CreatedAt: f.now, LastLoginAt: f.now}))
	f.visitor = asUser{"A"}
	f.rebind(f.blob, 5<<20)
	rr = f.get("GET", "secret", "/", nil)
	require.Equal(t, 200, rr.Code)
}

// TestVisibilityRefusesAnAnonymousVisitor covers the visitor the table's empty id is written for. The
// cookie path challenges before the handler gets this far, but auth.provider none hands the drop host
// a principal for whoever asked, and a bearer or a future VisitorAuth may carry no id at all.
func TestVisibilityRefusesAnAnonymousVisitor(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{""}, 5<<20)
	f.publish(t, "anon", map[string]string{"index.html": "shh"})

	rr := f.get("GET", "anon", "/", nil)
	require.Equal(t, 200, rr.Code, "a public drop is served to anyone who asks")
	require.Equal(t, "shh", rr.Body.String())

	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("anon")
	rr = f.get("GET", "anon", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.NotContains(t, rr.Body.String(), "shh")

	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("anon")
	require.Equal(t, 404, f.get("GET", "anon", "/", nil).Code, "nobody holds a grant")
}

// TestVisibilityOpensOnlyWhenAGrantIsResolved is the other half of a share: a grant made for an
// address nobody has signed in with yet holds no user id, and it opens the drop at that person's
// first login rather than before it. The row alone is what decides, so a grant that names the right
// address and resolves to nobody must not be mistaken for one that names this visitor.
func TestVisibilityOpensOnlyWhenAGrantIsResolved(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"L"}, 5<<20)
	f.publish(t, "shared", map[string]string{"index.html": "members only"})
	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("shared")

	// The share is made before the invitee has ever signed in, so the grant carries no user id.
	require.NoError(t, f.st.Grants().Add(ctx, &store.Grant{DropID: f.drop.ID, Email: "later@example.com", AddedBy: "U", AddedAt: f.now}))
	grants, err := f.st.Grants().ListByDrop(ctx, f.drop.ID)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	require.Nil(t, grants[0].UserID, "nothing to resolve it to yet")

	// The invitee's first login: the user row appears, and until the login path resolves the grant
	// the drop is still an unknown address to them.
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "L", Email: "later@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	rr := f.get("GET", "shared", "/", nil)
	require.Equal(t, 404, rr.Code, "an unresolved grant is not a grant this visitor holds")
	require.NotContains(t, rr.Body.String(), "members only")

	require.NoError(t, f.st.Grants().ResolveForUser(ctx, "L", "later@example.com"))
	rr = f.get("GET", "shared", "/", nil)
	require.Equal(t, 200, rr.Code, "and it opens on the login that resolved it")
	require.Equal(t, "members only", rr.Body.String())
}

// TestVisibilityHiddenIsTheSameAnswerAsAbsentForAnonymousVisitors is the claim D22 still makes, and
// the whole of what the restricted page left standing: a visitor with no account must not be able to
// tell a drop they may not see from a name nobody has taken, so the two answers are compared status,
// header and byte, rather than both being called "a 404". A signed-in member is told more, and the
// end of this test is what says the two visitors are not being given the same page by accident.
func TestVisibilityHiddenIsTheSameAnswerAsAbsentForAnonymousVisitors(t *testing.T) {
	ctx := context.Background()

	hidden := newFixture(t, asUser{""}, 5<<20)
	hidden.publish(t, "taken", map[string]string{"index.html": "shh"})
	require.NoError(t, hidden.st.Drops().SetVisibility(ctx, hidden.drop.ID, store.VisibilityRestricted, hidden.now))
	hidden.drops.Invalidate("taken")

	// A second server where the name was never taken, asked for the same name by the same visitor.
	absent := newFixture(t, asUser{""}, 5<<20)

	for _, path := range []string{"/", "/index.html", "/deep/enough/to/miss"} {
		h := hidden.get("GET", "taken", path, nil)
		a := absent.get("GET", "taken", path, nil)
		require.Equal(t, a.Code, h.Code, "the same status")
		require.Equal(t, a.Header(), h.Header(), "the same headers, and no header that only a real drop could carry")
		require.Equal(t, a.Body.String(), h.Body.String(), "the same page, down to the byte")
		require.NotContains(t, h.Body.String(), "shh")
		require.Empty(t, h.Header().Get("ETag"), "no header drawn from the deploy")
	}

	// A HEAD tells no more than a GET does, and neither answers with a length the drop would have had.
	h := hidden.get("HEAD", "taken", "/", nil)
	a := absent.get("HEAD", "taken", "/", nil)
	require.Equal(t, a.Code, h.Code)
	require.Equal(t, a.Header(), h.Header())
	require.Equal(t, a.Body.String(), h.Body.String())

	// The same drop, the same refusal, asked by a member who is signed in: this one is told the name
	// is taken. Without this the test above would go on passing if the anonymous answer were the only
	// answer left, which is the behaviour this page replaced.
	anonymous := hidden.get("GET", "taken", "/", nil).Body.String()
	hidden.visitor = asUser{"V"}
	hidden.rebind(hidden.blob, 5<<20)
	member := hidden.get("GET", "taken", "/", nil)
	require.Equal(t, 404, member.Code)
	require.NotEqual(t, anonymous, member.Body.String(), "a signed-in member is not told what a stranger is told")
	require.Contains(t, member.Body.String(), "This drop is not shared with you")
	require.NotContains(t, member.Body.String(), "shh")
}

// TestVisibilityIsDecidedBeforeAnythingIsRead pins where the check sits. Everything past it can leak:
// the object cache holds the bytes of a drop this replica served while it was public, the manifest
// names every file in the deploy, and the headers are drawn from both. So a warm replica must refuse
// the same way a cold one does, and a handler whose bucket is gone must still answer 404 rather than
// the 503 a manifest read would produce.
func TestVisibilityIsDecidedBeforeAnythingIsRead(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	f.publish(t, "warm", map[string]string{"index.html": "shh", "404.html": "custom 404"})

	// Warm both caches while the drop is public: the manifest is in memory and the object is on disk.
	require.Equal(t, "shh", f.get("GET", "warm", "/", nil).Body.String())
	_, objects := f.h.cache.Stats()
	require.Equal(t, int64(1), objects, "the object cache holds the file")
	gets := f.blob.gets.Load()

	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("warm")

	rr := f.get("GET", "warm", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "This drop is not shared with you")
	require.NotContains(t, rr.Body.String(), "shh", "the cached bytes are out of reach")
	require.Empty(t, rr.Header().Get("ETag"))
	require.Equal(t, gets, f.blob.gets.Load(), "and nothing was fetched")

	// The deploy's own 404 page is a file like any other, so a missing path must not reach it either.
	rr = f.get("GET", "warm", "/missing", nil)
	require.Equal(t, 404, rr.Code)
	require.NotContains(t, rr.Body.String(), "custom 404", "the deploy's own page is out of reach too")
	require.Contains(t, rr.Body.String(), "This drop is not shared with you")

	// A handler whose bucket answers nothing. A manifest read would be a 503, so the 404 is proof the
	// check ran before it, and the owner's 503 on the same handler is what makes that a real ordering
	// rather than a server that refuses everything.
	f.rebind(failingBlob{err: errors.New("s3 down")}, 5<<20)
	require.Equal(t, 404, f.get("GET", "warm", "/", nil).Code)
	f.visitor = asUser{"U"}
	f.rebind(failingBlob{err: errors.New("s3 down")}, 5<<20)
	require.Equal(t, 503, f.get("GET", "warm", "/", nil).Code, "the owner gets as far as the manifest")
}

// TestVisibilityIsDecidedBeforeTheLifecyclePages is the same rule for the pages a row writes on its
// own. Each of them names when the drop was deleted or when it expired, or promises a deploy is on
// its way, and none of that is owed to someone who may not see the drop: the refusal page says the
// drop exists and nothing further. The owner still gets them, which is what says the pages were not
// simply removed.
func TestVisibilityIsDecidedBeforeTheLifecyclePages(t *testing.T) {
	ctx := context.Background()

	private := func(t *testing.T, visitor string) *fixture {
		t.Helper()
		f := newFixture(t, asUser{visitor}, 5<<20)
		f.publish(t, "hush", map[string]string{"index.html": "shh"})
		require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
		f.drops.Invalidate("hush")
		return f
	}

	t.Run("expired", func(t *testing.T) {
		for _, c := range []struct{ visitor, want string }{{"V", "This drop is not shared with you"}, {"U", "This drop expired"}} {
			f := private(t, c.visitor)
			past := f.now.Add(-time.Minute)
			require.NoError(t, f.st.Drops().SetRetention(ctx, f.drop.ID, f.drop.RetentionDays, &past, f.now))
			f.drops.Invalidate("hush")
			rr := f.get("GET", "hush", "/", nil)
			require.Equal(t, 404, rr.Code)
			require.Contains(t, rr.Body.String(), c.want)
			if c.visitor == "V" {
				require.NotContains(t, rr.Body.String(), "expired", "a refused visitor is not told the drop stopped being served")
			}
		}
	})

	t.Run("deleted", func(t *testing.T) {
		for _, c := range []struct{ visitor, want string }{{"V", "This drop is not shared with you"}, {"U", "This drop was deleted"}} {
			f := private(t, c.visitor)
			require.NoError(t, f.st.Drops().SoftDelete(ctx, f.drop.ID, store.ReasonDeleted, f.now))
			f.drops.Invalidate("hush")
			rr := f.get("GET", "hush", "/", nil)
			require.Equal(t, 404, rr.Code)
			require.Contains(t, rr.Body.String(), c.want)
			if c.visitor == "V" {
				require.NotContains(t, rr.Body.String(), f.now.Format(time.RFC1123), "nor when it happened")
			}
		}
	})

	t.Run("nothing serving", func(t *testing.T) {
		for _, c := range []struct {
			visitor string
			status  int
			want    string
		}{{"V", 404, "This drop is not shared with you"}, {"U", 503, "Publishing"}} {
			f := newFixture(t, asUser{c.visitor}, 5<<20)
			drop := f.newDrop(t, "quiet", f.pendingDeploy("D-quiet"))
			require.NoError(t, f.st.Drops().SetVisibility(ctx, drop.ID, store.VisibilityRestricted, f.now))
			f.drops.Invalidate("quiet")
			rr := f.get("GET", "quiet", "/", nil)
			require.Equal(t, c.status, rr.Code)
			require.Contains(t, rr.Body.String(), c.want)
		}
	})
}

// TestVisibilityIsRecheckedOnTheReReadRow is the window between the two rows a request can be
// decided by. The check in ServeHTTP runs on the slug cache's row, and that cache is invalidated only
// on the replica that handled the write: every other replica goes on holding the old row until its
// TTL lapses. So a drop made private on replica A, whose first deploy goes live behind the change, is
// still cached as public with nothing serving on replica B, and the row B re-reads to decide what a
// drop with nothing serving is owed is the private one with a deploy live.
//
// Serving that row on the strength of the cached row's visibility hands a visitor with no access the
// content. The softer versions of the same window hand them a deletion date or a promise that a deploy
// is coming, through the holding page, the failed-deploy page and the deletion page, each of which is
// written from the re-read row. The refusal written here is the same one the first check writes, so a
// visitor cannot tell which row decided their request.
func TestVisibilityIsRecheckedOnTheReReadRow(t *testing.T) {
	ctx := context.Background()

	// stale builds a replica whose slug cache holds a public row with nothing serving, warmed by one
	// request, and then applies to the store what another replica did. The invalidation hook is
	// deliberately never fired: that is the whole point of the window.
	stale := func(t *testing.T, visitor string, elsewhere func(f *fixture, drop *store.Drop, dep *store.Deploy)) *fixture {
		t.Helper()
		f := newFixture(t, asUser{visitor}, 5<<20)
		dep := f.pendingDeploy("D-flip")
		drop := f.newDrop(t, "flip", dep)
		require.Equal(t, 503, f.get("GET", "flip", "/", nil).Code, "the cached row is public with nothing serving")
		require.NoError(t, f.st.Drops().SetVisibility(ctx, drop.ID, store.VisibilityRestricted, f.now))
		if elsewhere != nil {
			elsewhere(f, drop, dep)
		}
		return f
	}

	t.Run("a deploy that went live behind the change", func(t *testing.T) {
		f := stale(t, "V", func(f *fixture, drop *store.Drop, dep *store.Deploy) {
			f.goLive(t, drop, dep, map[string]string{"index.html": "shh"})
		})
		rr := f.get("GET", "flip", "/", nil)
		require.Equal(t, 404, rr.Code)
		require.Contains(t, rr.Body.String(), "This drop is not shared with you")
		require.Contains(t, rr.Body.String(), "Ada Owner", "the re-read row names its owner too")
		require.NotContains(t, rr.Body.String(), "shh", "the content of a drop this visitor may not see")
		require.Empty(t, rr.Header().Get("ETag"))

		// The stale entry is dropped with the denial, so the next request is decided by the row that
		// is current, in the first check. It is the other refusal drop, on another row, and it has to
		// give the same page down to the byte: which row a request happened to be decided by is not
		// something a visitor may be shown.
		again := f.get("GET", "flip", "/", nil)
		require.Equal(t, rr.Code, again.Code)
		require.Equal(t, rr.Header(), again.Header())
		require.Equal(t, rr.Body.String(), again.Body.String())
	})

	// The same window for a visitor with no account, who is owed the answer D22 still promises: what a
	// name nobody has taken gets, down to the byte, from the re-read row as much as from the cached one.
	t.Run("an anonymous visitor through the re-read row", func(t *testing.T) {
		f := stale(t, "", func(f *fixture, drop *store.Drop, dep *store.Deploy) {
			f.goLive(t, drop, dep, map[string]string{"index.html": "shh"})
		})
		rr := f.get("GET", "flip", "/", nil)
		require.NotContains(t, rr.Body.String(), "shh")

		absent := newFixture(t, asUser{""}, 5<<20)
		a := absent.get("GET", "flip", "/", nil)
		require.Equal(t, a.Code, rr.Code)
		require.Equal(t, a.Header(), rr.Header())
		require.Equal(t, a.Body.String(), rr.Body.String())
		require.NotContains(t, rr.Body.String(), "Ada Owner", "and no owner is named to a stranger")

		// And again through the first check, on the row that is current after the invalidation.
		again := f.get("GET", "flip", "/", nil)
		require.Equal(t, a.Code, again.Code)
		require.Equal(t, a.Header(), again.Header())
		require.Equal(t, a.Body.String(), again.Body.String())
	})

	t.Run("the owner still gets what the re-read row says", func(t *testing.T) {
		f := stale(t, "U", func(f *fixture, drop *store.Drop, dep *store.Deploy) {
			f.goLive(t, drop, dep, map[string]string{"index.html": "shh"})
		})
		rr := f.get("GET", "flip", "/", nil)
		require.Equal(t, 200, rr.Code, "the re-read row is served to whoever may see it")
		require.Equal(t, "shh", rr.Body.String())
	})

	t.Run("a deploy still running", func(t *testing.T) {
		f := stale(t, "V", nil)
		rr := f.get("GET", "flip", "/", nil)
		require.Equal(t, 404, rr.Code)
		require.NotContains(t, rr.Body.String(), "Publishing", "the holding page is not this visitor's answer")
		require.Contains(t, rr.Body.String(), "This drop is not shared with you")
	})

	t.Run("a first deploy that failed", func(t *testing.T) {
		f := stale(t, "V", func(f *fixture, drop *store.Drop, dep *store.Deploy) {
			finished := f.now
			dep.Status, dep.Error, dep.FinishedAt, dep.LeaseUntil = store.DeployFailed, "zip: not a valid archive", &finished, nil
			require.NoError(t, f.st.Deploys().Update(ctx, dep))
		})
		rr := f.get("GET", "flip", "/", nil)
		require.Equal(t, 404, rr.Code)
		require.NotContains(t, rr.Body.String(), "Nothing was published here", "which is about a deploy, not about access")
		require.Contains(t, rr.Body.String(), "This drop is not shared with you")
	})

	t.Run("a drop deleted behind the change", func(t *testing.T) {
		f := stale(t, "V", func(f *fixture, drop *store.Drop, _ *store.Deploy) {
			require.NoError(t, f.st.Drops().SoftDelete(ctx, drop.ID, store.ReasonDeleted, f.now))
		})
		rr := f.get("GET", "flip", "/", nil)
		require.Equal(t, 404, rr.Code)
		require.NotContains(t, rr.Body.String(), "This drop was deleted")
		require.NotContains(t, rr.Body.String(), f.now.Format(time.RFC1123), "nor when")
		require.Contains(t, rr.Body.String(), "This drop is not shared with you")
	})

	t.Run("a decision that could not be made", func(t *testing.T) {
		f := stale(t, "V", func(f *fixture, drop *store.Drop, dep *store.Deploy) {
			f.goLive(t, drop, dep, map[string]string{"index.html": "shh"})
		})
		logged := f.captureLog(slog.LevelError)
		// The cached row has nothing serving and the re-read one has a deploy live, so this fails the
		// second decision and nothing else: the first still answers over the store.
		f.h.access = failOnServingRow{inner: f.access, err: errors.New("sqlite: database is locked")}
		rr := f.get("GET", "flip", "/", nil)
		require.Equal(t, 503, rr.Code)
		require.NotContains(t, rr.Body.String(), "shh")
		require.Contains(t, logged.String(), "drop access could not be decided")
	})
}

// failOnServingRow answers as the real reader does for a row with nothing serving, and fails for the
// row the re-read produces, so a test can break the second decision without touching the first.
type failOnServingRow struct {
	inner Access
	err   error
}

func (f failOnServingRow) CanView(ctx context.Context, userID string, drop *store.Drop) (bool, error) {
	if drop.CurrentDeployID != nil {
		return true, f.err
	}
	return f.inner.CanView(ctx, userID, drop)
}

func (f failOnServingRow) CanEdit(ctx context.Context, userID string, drop *store.Drop) (bool, error) {
	return f.inner.CanEdit(ctx, userID, drop)
}

func (f failOnServingRow) OwnerName(ctx context.Context, drop *store.Drop) (string, error) {
	return f.inner.OwnerName(ctx, drop)
}

// erroringAccess is an access reader whose store did not answer. It is the one failure the decision
// has, and it must not become a decision.
type erroringAccess struct{ err error }

func (e erroringAccess) CanView(context.Context, string, *store.Drop) (bool, error) {
	// true with the error, which is what a caller that reads the boolean first would be served on.
	return true, e.err
}
func (e erroringAccess) CanEdit(context.Context, string, *store.Drop) (bool, error) {
	return true, e.err
}
func (e erroringAccess) OwnerName(context.Context, *store.Drop) (string, error) {
	// A name beside the error, which is what a caller that reads the string first would put on a page.
	return "leaked owner", e.err
}

// TestVisibilityErrorNeverServesTheDrop: a decision that could not be made is a 503, like every other
// dependency failure a drop host has. It is deliberately not a 404 either, because the visitor may
// well be the owner and a page that says nothing is here would be a lie about their own drop.
func TestVisibilityErrorNeverServesTheDrop(t *testing.T) {
	f := newFixture(t, asUser{"V"}, 5<<20)
	f.publish(t, "blip", map[string]string{"index.html": "shh"})
	logged := f.captureLog(slog.LevelError)
	f.h.access = erroringAccess{err: errors.New("sqlite: database is locked")}

	rr := f.get("GET", "blip", "/", nil)
	require.Equal(t, 503, rr.Code)
	require.NotContains(t, rr.Body.String(), "shh", "the boolean beside the error decides nothing")
	require.Equal(t, "5", rr.Header().Get("Retry-After"))
	require.Contains(t, logged.String(), "drop access could not be decided")
	require.Contains(t, logged.String(), "database is locked")
}

// countingUsers counts the row reads the admin cache is there to save.
type countingUsers struct {
	store.UserRepo
	reads atomic.Int32
	err   error
}

func (c *countingUsers) Get(ctx context.Context, id string) (*store.User, error) {
	c.reads.Add(1)
	if c.err != nil {
		return nil, c.err
	}
	return c.UserRepo.Get(ctx, id)
}

// TestStoreAccessReadsTheAdminFlagFromTheRow is the carried-over defect from task 4 in one test. The
// visitor principal a drop host builds has no admin flag, so a decision that trusted it would refuse
// an admin every private drop. The flag is read from the user row here, cached for usercache.TTL and
// no longer, so a demotion takes effect within the same window it does on the dashboard.
func TestStoreAccessReadsTheAdminFlagFromTheRow(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "A", Email: "a@example.com", IsAdmin: true, CreatedAt: f.now, LastLoginAt: f.now}))
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	drop := &store.Drop{Type: store.TypeSite, ID: "S", Slug: "s", OwnerID: "U", Visibility: store.VisibilityRestricted}

	now := f.now
	users := &countingUsers{UserRepo: f.st.Users()}
	acc := NewStoreAccessWith(usercache.New(users, func() time.Time { return now }), f.st.Grants())

	ok, err := acc.CanView(ctx, "A", drop)
	require.NoError(t, err)
	require.True(t, ok, "an admin sees a private drop they do not own")
	ok, err = acc.CanEdit(ctx, "A", drop)
	require.NoError(t, err)
	require.True(t, ok, "and may manage it, which is what a version's own host turns on")

	ok, err = acc.CanView(ctx, "V", drop)
	require.NoError(t, err)
	require.False(t, ok, "an ordinary member does not")
	ok, err = acc.CanEdit(ctx, "V", drop)
	require.NoError(t, err)
	require.False(t, ok)

	// A visitor whose user row is gone is not an admin, and it is not an error either: the row can be
	// deleted between the cookie being issued and this read.
	ok, err = acc.CanView(ctx, "ghost", drop)
	require.NoError(t, err)
	require.False(t, ok)

	reads := users.reads.Load()
	require.Equal(t, int32(3), reads, "one row read per distinct visitor, and the second answer about each reused it")
	for i := 0; i < 5; i++ {
		ok, err = acc.CanView(ctx, "A", drop)
		require.NoError(t, err)
		require.True(t, ok)
	}
	require.Equal(t, reads, users.reads.Load(), "the flag is cached for usercache.TTL")

	// Demoted. Within the window the cached flag still stands, and past it the row decides again.
	require.NoError(t, f.st.Users().UpdateProfile(ctx, &store.User{ID: "A", Email: "a@example.com", IsAdmin: false, LastLoginAt: f.now}))
	now = f.now.Add(usercache.TTL - time.Nanosecond)
	ok, err = acc.CanView(ctx, "A", drop)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, reads, users.reads.Load())

	now = f.now.Add(usercache.TTL)
	ok, err = acc.CanView(ctx, "A", drop)
	require.NoError(t, err)
	require.False(t, ok, "a demoted admin loses sight of the drop within usercache.TTL")
	require.Equal(t, reads+1, users.reads.Load())
}

// TestStoreAccessReportsAFailedRowRead: a store that did not answer is an error rather than a
// visitor who is not an admin, or an outage would quietly hand every private drop its 404.
func TestStoreAccessReportsAFailedRowRead(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20)
	drop := &store.Drop{Type: store.TypeSite, ID: "S", Slug: "s", OwnerID: "U", Visibility: store.VisibilityRestricted}
	users := &countingUsers{UserRepo: f.st.Users(), err: errors.New("sqlite: database is locked")}
	acc := NewStoreAccessWith(usercache.New(users, f.nowFn), f.st.Grants())

	ok, err := acc.CanView(ctx, "V", drop)
	require.Error(t, err)
	require.False(t, ok)
	ok, err = acc.CanEdit(ctx, "V", drop)
	require.Error(t, err)
	require.False(t, ok)

	// And the failure is not cached as "not an admin": the next read asks again.
	require.Equal(t, int32(2), users.reads.Load())
	_, _ = acc.CanView(ctx, "V", drop)
	require.Equal(t, int32(3), users.reads.Load())
}

// TestStoreAccessRefusesTheEmptyVisitor pins the guard the owner fast path carries. A Drop literal or
// a row written before the column existed can hold no owner, and an anonymous visitor arrives with no
// id, so a bare equality would make those two empties an owner and open the drop to everyone. It is
// the same guard internal/access.CanAdminister documents.
func TestStoreAccessRefusesTheEmptyVisitor(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20)
	acc := NewStoreAccess(f.st, f.nowFn)

	ownerless := &store.Drop{Type: store.TypeSite, ID: "S", Slug: "s", Visibility: store.VisibilityRestricted}
	ok, err := acc.CanView(ctx, "", ownerless)
	require.NoError(t, err)
	require.False(t, ok, "nobody owns a drop")
	ok, err = acc.CanEdit(ctx, "", ownerless)
	require.NoError(t, err)
	require.False(t, ok)

	owned := &store.Drop{Type: store.TypeSite, ID: "S", Slug: "s", OwnerID: "U", Visibility: store.VisibilityRestricted}
	ok, err = acc.CanView(ctx, "", owned)
	require.NoError(t, err)
	require.False(t, ok)

	// A public drop is still public to a visitor with no id: the guard shuts one door and no others.
	ok, err = acc.CanView(ctx, "", &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "U", Visibility: store.VisibilityPublic})
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = acc.CanView(ctx, "", &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "U"})
	require.NoError(t, err)
	require.True(t, ok, "an empty visibility is a row from before the column")
}

// TestStoreAccessSettlesTheEmptyVisitorWithoutAStoreRead: the empty id is nobody, and nobody is not
// an admin, so the answer is settled before the user table is touched. It is not only a saved read.
// A version's own host calls CanEdit on every request to it, and those addresses are guessable, so
// without this an anonymous request to one would depend on the user table where the same request to
// the drop's own address depends on nothing: a store that is down would turn their refusal into a
// 503, and a stranger could put load on the user table by guessing hosts. The repository here fails
// every read, so a lookup does not merely show up in the counter, it changes the answer.
func TestStoreAccessSettlesTheEmptyVisitorWithoutAStoreRead(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20)
	users := &countingUsers{UserRepo: f.st.Users(), err: errors.New("sqlite: database is locked")}
	acc := NewStoreAccessWith(usercache.New(users, f.nowFn), f.st.Grants())

	for _, drop := range []*store.Drop{
		{ID: "S", OwnerID: "U", Visibility: store.VisibilityRestricted},
		{ID: "S", Visibility: store.VisibilityRestricted},
	} {
		ok, err := acc.CanView(ctx, "", drop)
		require.NoError(t, err, "visibility %q", drop.Visibility)
		require.False(t, ok, "visibility %q", drop.Visibility)
		ok, err = acc.CanEdit(ctx, "", drop)
		require.NoError(t, err, "visibility %q", drop.Visibility)
		require.False(t, ok, "visibility %q", drop.Visibility)
	}
	// And the public drop, which the drop's own address answers without a read and a version's host
	// must not make any more expensive.
	ok, err := acc.CanEdit(ctx, "", &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "U", Visibility: store.VisibilityPublic})
	require.NoError(t, err)
	require.False(t, ok)

	require.Zero(t, users.reads.Load(), "the empty id never reaches the user table")
}

// TestStoreAccessRefusesAUserRepoThatAnswersNothing: a nil user with a nil error breaks UserRepo's
// contract. Assuming a flag off it would hand a stranger an admin's sight of every private drop, so
// it is a fault the handler answers 503 to.
func TestStoreAccessRefusesAUserRepoThatAnswersNothing(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20)
	acc := NewStoreAccessWith(usercache.New(nilUsers{}, f.nowFn), f.st.Grants())
	drop := &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "U", Visibility: store.VisibilityRestricted}

	ok, err := acc.CanView(ctx, "V", drop)
	require.Error(t, err)
	require.False(t, ok)
	ok, err = acc.CanEdit(ctx, "V", drop)
	require.Error(t, err)
	require.False(t, ok)
}

// missingUsers is a user repository where nobody exists, which is what a flood of ids a drop host has
// never seen looks like from here.
type missingUsers struct{ store.UserRepo }

func (missingUsers) Get(context.Context, string) (*store.User, error) { return nil, store.ErrNotFound }

// TestStoreAccessAdminCacheIsBounded: the admin flag is remembered per user id, and a drop host is
// handed whatever id a cookie or a bearer carries. Without a cap a long-lived process accumulates one
// entry per id it has ever been shown, ghosts and the empty id included, and nothing ever removes
// them: the TTL decides when an entry is re-read, not when it is dropped.
func TestStoreAccessAdminCacheIsBounded(t *testing.T) {
	ctx := context.Background()
	acc := NewStoreAccessWith(usercache.New(missingUsers{}, func() time.Time { return time.Unix(0, 0) }), noGrants{})
	drop := &store.Drop{Type: store.TypeSite, ID: "S", OwnerID: "U", Visibility: store.VisibilityRestricted}

	for i := 0; i < usercache.Max+500; i++ {
		ok, err := acc.CanView(ctx, "ghost-"+strconv.Itoa(i), drop)
		require.NoError(t, err)
		require.False(t, ok)
	}
	require.Equal(t, usercache.Max, acc.Cache().Len(), "the coldest ids are evicted rather than kept forever")
}

// noGrants is a grants table that holds nothing: every user is a stranger to every drop.
type noGrants struct{ store.GrantRepo }

func (noGrants) Role(context.Context, string, string) (string, error) { return "", nil }

type nilUsers struct{ store.UserRepo }

func (nilUsers) Get(context.Context, string) (*store.User, error) { return nil, nil }

// ownerNameFails answers as the real reader does about who may view a drop, and fails on the owner's
// row. It hands back a name beside the error, which is what a caller that read the string first would
// put on the page.
type ownerNameFails struct {
	inner Access
	err   error
}

func (o ownerNameFails) CanView(ctx context.Context, userID string, drop *store.Drop) (bool, error) {
	return o.inner.CanView(ctx, userID, drop)
}

func (o ownerNameFails) CanEdit(ctx context.Context, userID string, drop *store.Drop) (bool, error) {
	return o.inner.CanEdit(ctx, userID, drop)
}

func (o ownerNameFails) OwnerName(context.Context, *store.Drop) (string, error) {
	return "Ada Owner", o.err
}

// TestRestrictedPageNamesTheOwner is the page a signed-in visitor with no access is given. It says
// the drop exists, that they may not open it, and who to ask, by name.
//
// The name is the whole of what the owner's row contributes. The address on that same row is a fact
// about a person rather than about the drop, and the id is of no use to a reader, so both are proven
// absent rather than left to the template's shape. The owner here is nobody else in this fixture, so
// asking whether their id is on the page is a real question.
func TestRestrictedPageNamesTheOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "OWNER-7Q3K", Email: "ada@example.invalid",
		Name: "Ada Owner", CreatedAt: f.now, LastLoginAt: f.now}))
	require.NoError(t, f.st.Drops().Create(ctx, &store.Drop{Type: store.TypeSite, ID: "S-own", Slug: "own", OwnerID: "OWNER-7Q3K",
		Visibility: store.VisibilityRestricted, CreatedAt: f.now, UpdatedAt: f.now}))

	rr := f.get("GET", "own", "/", nil)
	require.Equal(t, 404, rr.Code)
	body := rr.Body.String()
	require.Contains(t, body, "This drop is not shared with you")
	require.Contains(t, body, "exists", "the visitor is told the name is taken")
	require.Contains(t, body, "Ada Owner", "and who to ask for access")
	require.NotContains(t, body, "ada@example.invalid", "the owner's address is never put on this page")
	require.NotContains(t, body, "OWNER-7Q3K", "nor their id")
	requirePageHeaders(t, rr)
}

// TestRestrictedPageIsTheSameFromBothRefusals pins the two places the drop host refuses a view, which
// have to write one page between them. The first runs on the slug cache's row, the second on the row
// nothingServing re-reads, and a visitor must not be able to tell which one decided their request:
// otherwise a replica with a stale entry shows a different page for the same drop and the same person
// than the replica that handled the write.
//
// The first request here is decided by the second check, because the cached row is still public, and
// the invalidation that goes with the refusal leaves the next request to the first check.
func TestRestrictedPageIsTheSameFromBothRefusals(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	drop := f.newDrop(t, "both", f.pendingDeploy("D-both"))
	require.Equal(t, 503, f.get("GET", "both", "/", nil).Code, "the cached row is public with nothing serving")
	// Made private on another replica, so this one's slug cache is deliberately left holding the old row.
	require.NoError(t, f.st.Drops().SetVisibility(ctx, drop.ID, store.VisibilityRestricted, f.now))

	reread := f.get("GET", "both", "/", nil)
	require.Equal(t, 404, reread.Code, "the re-read row refuses, rather than the holding page being written")
	require.Contains(t, reread.Body.String(), "This drop is not shared with you")
	require.Contains(t, reread.Body.String(), "Ada Owner")
	require.NotContains(t, reread.Body.String(), "u@example.com", "no address, on either refusal")
	require.NotContains(t, reread.Body.String(), "Publishing")

	cached := f.get("GET", "both", "/", nil)
	require.Equal(t, reread.Code, cached.Code)
	require.Equal(t, reread.Header(), cached.Header())
	require.Equal(t, reread.Body.String(), cached.Body.String(), "one page, whichever row decided")
}

// TestRestrictedPageStandsWithoutTheOwnersName: the owner's name is what this page offers, and never
// what it depends on. A store that cannot answer for the owner's row costs the visitor the name and
// nothing else, and the failure is logged where an operator will see it rather than being swallowed.
func TestRestrictedPageStandsWithoutTheOwnersName(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, asUser{"V"}, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	f.publish(t, "noname", map[string]string{"index.html": "shh"})
	require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, store.VisibilityRestricted, f.now))
	f.drops.Invalidate("noname")

	logged := f.captureLog(slog.LevelError)
	f.h.access = ownerNameFails{inner: f.access, err: errors.New("sqlite: database is locked")}
	rr := f.get("GET", "noname", "/", nil)
	require.Equal(t, 404, rr.Code, "the request is answered, not failed")
	require.Contains(t, rr.Body.String(), "This drop is not shared with you")
	require.Contains(t, rr.Body.String(), "Ask its owner for access.")
	require.NotContains(t, rr.Body.String(), "Ada Owner", "a name handed back beside an error is not used")
	require.NotContains(t, rr.Body.String(), "shh")
	require.Contains(t, logged.String(), "drop owner could not be read")
	require.Contains(t, logged.String(), "database is locked")

	// And an owner whose row holds no name at all, which is not a failure and is not logged as one.
	f.h.access = f.access
	quiet := f.captureLog(slog.LevelError)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "NN", Email: "nn@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	require.NoError(t, f.st.Drops().Create(ctx, &store.Drop{Type: store.TypeSite, ID: "S-nn", Slug: "nn", OwnerID: "NN",
		Visibility: store.VisibilityRestricted, CreatedAt: f.now, UpdatedAt: f.now}))
	rr = f.get("GET", "nn", "/", nil)
	require.Equal(t, 404, rr.Code)
	require.Contains(t, rr.Body.String(), "Ask its owner for access.")
	require.NotContains(t, quiet.String(), "drop owner could not be read")
}

// TestRestrictedPageIsNeverGivenToAnAnonymousVisitor is the rule the page was added under, as a rule
// rather than as one comparison: whatever the drop's state, a visitor with no account is told what an
// unknown name is told, and is never told that a name is taken or who holds it.
func TestRestrictedPageIsNeverGivenToAnAnonymousVisitor(t *testing.T) {
	ctx := context.Background()
	for _, visibility := range []string{store.VisibilityRestricted} {
		f := newFixture(t, asUser{""}, 5<<20)
		f.publish(t, "hushed", map[string]string{"index.html": "shh"})
		require.NoError(t, f.st.Drops().SetVisibility(ctx, f.drop.ID, visibility, f.now))
		f.drops.Invalidate("hushed")

		rr := f.get("GET", "hushed", "/", nil)
		require.Equal(t, 404, rr.Code, "visibility %q", visibility)
		require.Contains(t, rr.Body.String(), "No drop at this address", "visibility %q", visibility)
		require.NotContains(t, rr.Body.String(), "Ada Owner", "visibility %q", visibility)
		require.NotContains(t, rr.Body.String(), "u@example.com", "visibility %q", visibility)
		require.NotContains(t, rr.Body.String(), "shh", "visibility %q", visibility)
	}
}

// UserState is read through the same cached row the admin flag comes from: a change lands within the
// window, and a missing row is a state rather than an error.
func TestUserStateIsReadThroughTheCache(t *testing.T) {
	db := lifecycletest.Postgres(t)
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	require.NoError(t, db.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", IsAdmin: true, CreatedAt: now, LastLoginAt: now}))
	a := NewStoreAccess(db, func() time.Time { return now })
	st, err := a.UserState(ctx, "U")
	require.NoError(t, err)
	require.Equal(t, UserState{}, st, "present, enabled, never signed out")

	at := now.Add(time.Second)
	require.NoError(t, db.Users().SetSessionsValidAfter(ctx, "U", at))
	disabledAt := now.Add(time.Second)
	require.NoError(t, db.Users().SetDisabled(ctx, "U", &disabledAt))
	st, err = a.UserState(ctx, "U")
	require.NoError(t, err)
	require.Equal(t, UserState{}, st, "the cached row, for the window")
	p, err := a.principal(ctx, "U")
	require.NoError(t, err)
	require.True(t, p.Admin, "and the cached admin flag with it")

	now = now.Add(31 * time.Second)
	st, err = a.UserState(ctx, "U")
	require.NoError(t, err)
	require.True(t, st.Disabled)
	require.NotNil(t, st.SessionsValidAfter)
	require.True(t, st.SessionsValidAfter.Equal(at))
	p, err = a.principal(ctx, "U")
	require.NoError(t, err)
	require.False(t, p.Admin, "a disabled admin is not an admin for the window either")

	st, err = a.UserState(ctx, "nobody")
	require.NoError(t, err)
	require.Equal(t, UserState{Missing: true}, st)
}

// FreshUserState reads past the cache and leaves the row it read there, so the decision that needs
// the row as it is now gets it, and the cached answers after it are no older than that read.
func TestFreshUserStateBypassesAndRefreshesTheCache(t *testing.T) {
	db := lifecycletest.Postgres(t)
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	require.NoError(t, db.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: now, LastLoginAt: now}))
	a := NewStoreAccess(db, func() time.Time { return now })
	st, err := a.UserState(ctx, "U")
	require.NoError(t, err)
	require.Nil(t, st.SessionsValidAfter)

	at := now.Add(time.Second)
	require.NoError(t, db.Users().SetSessionsValidAfter(ctx, "U", at))
	st, err = a.FreshUserState(ctx, "U")
	require.NoError(t, err)
	require.NotNil(t, st.SessionsValidAfter, "read past the cache")
	st, err = a.UserState(ctx, "U")
	require.NoError(t, err)
	require.NotNil(t, st.SessionsValidAfter, "and the cache now holds what the fresh read saw")

	st, err = a.FreshUserState(ctx, "nobody")
	require.NoError(t, err)
	require.Equal(t, UserState{Missing: true}, st)
}

// gatedUsers parks every read after it has taken its copy of the row, until release closes.
type gatedUsers struct {
	store.UserRepo
	taken   chan struct{}
	release chan struct{}
}

func (g gatedUsers) Get(ctx context.Context, id string) (*store.User, error) {
	u, err := g.UserRepo.Get(ctx, id)
	g.taken <- struct{}{}
	<-g.release
	return u, err
}

// TestStoreAccessReadRacingAnInvalidateDoesNotSeedTheCache: a disable that commits and invalidates
// while a drop host's read is in flight must not be undone by that read putting the old row back. The
// drop host used to insert whatever it read, so on that replica a visitor cookie kept working for the
// rest of the window after the session cookie had stopped.
func TestStoreAccessReadRacingAnInvalidateDoesNotSeedTheCache(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil, 5<<20)
	require.NoError(t, f.st.Users().Create(ctx, &store.User{ID: "V", Email: "v@example.com", CreatedAt: f.now, LastLoginAt: f.now}))
	gated := gatedUsers{UserRepo: f.st.Users(), taken: make(chan struct{}), release: make(chan struct{})}
	acc := NewStoreAccessWith(usercache.New(gated, f.nowFn), f.st.Grants())

	done := make(chan UserState)
	go func() {
		st, err := acc.UserState(ctx, "V")
		require.NoError(t, err)
		done <- st
	}()
	<-gated.taken
	dis := f.now
	require.NoError(t, f.st.Users().SetDisabled(ctx, "V", &dis))
	acc.Invalidate("V")
	close(gated.release)
	require.False(t, (<-done).Disabled, "the parked read answers from the row it took")

	go func() {
		for range gated.taken {
		}
	}()
	st, err := acc.UserState(ctx, "V")
	require.NoError(t, err)
	require.True(t, st.Disabled, "the next read sees the disable rather than the row the parked read held")
	close(gated.taken)
}
