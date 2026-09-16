package reaper

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
)

type flaky struct {
	blob.Store
	fail bool
	// onDelete fires before each delete, carrying the keys about to go. It is the hook half of the
	// interleaving TestAPurgePassThatOutrunsItsLeaseLeavesTheRestOfItsBatch drives: the finding there
	// is about a blob store slow enough for the pass's lease to lapse while the batch runs, and a
	// callback here is where that test puts the publish which races it. It fires on the pass's own
	// goroutine, so the ordering is a rendezvous rather than a duration.
	onDelete func(keys []string)
}

func (f *flaky) Delete(ctx context.Context, keys []string) error {
	if f.onDelete != nil {
		f.onDelete(keys)
	}
	if f.fail {
		return errors.New("bucket unavailable")
	}
	return f.Store.Delete(ctx, keys)
}

type env struct {
	r       *Reaper
	st      store.Store
	bl      *flaky
	now     time.Time
	changed []string
}

func newEnv(t *testing.T) *env {
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	e := &env{st: db, bl: &flaky{Store: inner}, now: time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)}
	require.NoError(t, db.Users().Create(ctx, &store.User{ID: "U", Email: "u@example.com", CreatedAt: e.now, LastLoginAt: e.now}))
	e.r = &Reaper{Store: db, Blob: e.bl, Interval: time.Minute, GracePeriod: time.Minute, LeaseTTL: 5 * time.Minute, Batch: 10,
		Now: func() time.Time { return e.now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnChange: func(s string) { e.changed = append(e.changed, s) }}
	return e
}

func (e *env) site(t *testing.T, slug string, expires *time.Time) *store.Site {
	days := 7
	s := &store.Site{ID: "S-" + slug, Slug: slug, OwnerID: "U", RetentionDays: &days, ExpiresAt: expires, CreatedAt: e.now, UpdatedAt: e.now}
	require.NoError(t, e.st.Sites().Create(context.Background(), s))
	return s
}

// serving points a site at a deploy the way the flip in internal/deploy does, through the one store
// method that writes the column. A whole-row write from a row read earlier is what reverted a flip's
// pointer once and a pin the next time, which is why there is a statement for this column alone.
func (e *env) serving(t *testing.T, s *store.Site, d *store.Deploy) {
	t.Helper()
	fired, err := e.st.Sites().SetCurrentDeploy(context.Background(), s.ID, d.ID, s.CurrentDeployID, e.now)
	require.NoError(t, err)
	require.True(t, fired, "the fixture's pointer has to be the one the row holds")
	s.CurrentDeployID = &d.ID
	s.UpdatedAt = e.now
}

func (e *env) deployWithObjects(t *testing.T, site *store.Site, id string, status store.DeployStatus, lease *time.Time) *store.Deploy {
	ctx := context.Background()
	for _, p := range []string{"index.html", "a.txt"} {
		require.NoError(t, e.bl.Put(ctx, deploy.ObjectKey(site.ID, id, p), strings.NewReader("x"), 1, blob.PutOptions{}))
	}
	d := &store.Deploy{ID: id, SiteID: site.ID, Status: status, Source: "api", CreatedBy: "U", CreatedAt: e.now, LeaseUntil: lease}
	require.NoError(t, e.st.Deploys().Create(ctx, d))
	return d
}

func (e *env) count(t *testing.T, prefix string) int {
	n := 0
	require.NoError(t, e.bl.List(context.Background(), prefix, func(blob.Info) error { n++; return nil }))
	return n
}

func TestExpireThenPurge(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past := e.now.Add(-time.Minute)
	s := e.site(t, "old", &past)
	require.NoError(t, e.st.Grants().Add(ctx, &store.Grant{SiteID: s.ID, Email: "v@example.com", AddedBy: "U", AddedAt: e.now}))
	require.NoError(t, e.st.Social().Like(ctx, s.ID, "U", e.now))
	require.NoError(t, e.st.Social().Bookmark(ctx, s.ID, "U", e.now))
	require.NoError(t, e.st.Social().AddComment(ctx, &store.Comment{ID: "C1", SiteID: s.ID, UserID: "U", Body: "hello", CreatedAt: e.now}))
	d := e.deployWithObjects(t, s, "D1", store.DeployLive, nil)
	e.serving(t, s, d)
	future := e.now.Add(time.Hour)
	e.site(t, "young", &future)

	// Purge happens in the same tick, after expire, so the only place the expired row is visible is
	// between the two steps: this reads it as the purge step's claim saw it.
	var atPurge *store.Site
	e.r.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{AfterSiteClaimForPurge: lifecycletest.Once(func() {
		var err error
		atPurge, err = e.st.Sites().Get(ctx, s.ID)
		require.NoError(t, err)
	})})

	require.NoError(t, e.r.RunOnce(ctx))
	require.NotNil(t, atPurge)
	require.NotNil(t, atPurge.DeletedAt)
	require.Equal(t, store.ReasonExpired, atPurge.DeletedReason)
	require.Equal(t, []string{"old"}, e.changed)
	_, err := e.st.Sites().GetBySlug(ctx, "young")
	require.NoError(t, err, "unexpired site untouched")

	require.Equal(t, 0, e.count(t, deploy.SitePrefix(s.ID)))
	_, err = e.st.Sites().Get(ctx, s.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "rows are gone")
	list, _ := e.st.Deploys().ListBySite(ctx, s.ID)
	require.Empty(t, list)
	grants, err := e.st.Grants().ListBySite(ctx, s.ID)
	require.NoError(t, err)
	require.Empty(t, grants, "the purge takes the grants with the site")
	// The comment listing is the assertion that the reactions went, because it is the only one of the
	// three that does not read through the sites table: the site row is gone by now, so a summary
	// would answer with zeroes whether the rows had been deleted or not.
	comments, err := e.st.Social().ListComments(ctx, s.ID, store.ListOptions{Limit: 10})
	require.NoError(t, err)
	require.Empty(t, comments.Items, "the purge takes the reactions with the site")
	sum, err := e.st.Social().Summaries(ctx, []string{s.ID}, "U")
	require.NoError(t, err)
	require.Equal(t, store.SocialSummary{}, sum[s.ID])
}

// A site that expired this tick is a 404 on this replica at once, but the other replicas still hold
// its row for their slug cache TTL. Purging inside that window turns their 404 into a 503, so the
// purge waits out the grace period.
func TestPurgeWaitsForTheGracePeriod(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.r.PurgeGrace = 10 * time.Second
	past := e.now.Add(-time.Minute)
	s := e.site(t, "graced", &past)
	d := e.deployWithObjects(t, s, "DG", store.DeployLive, nil)
	e.serving(t, s, d)

	require.NoError(t, e.r.RunOnce(ctx))
	got, err := e.st.Sites().Get(ctx, s.ID)
	require.NoError(t, err, "expired this tick, but not purged")
	require.NotNil(t, got.DeletedAt)
	require.Nil(t, got.LeaseUntil, "and the purge did not even claim it")
	require.Equal(t, 2, e.count(t, deploy.SitePrefix(s.ID)), "its objects are still there")

	e.now = e.now.Add(11 * time.Second)
	require.NoError(t, e.r.RunOnce(ctx))
	_, err = e.st.Sites().Get(ctx, s.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "purged once the grace period passed")
	require.Equal(t, 0, e.count(t, deploy.SitePrefix(s.ID)))
}

func TestJanitorFailsLapsedPending(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	future := e.now.Add(time.Hour)
	fresh := e.site(t, "fresh", &future)
	lapsed := e.now.Add(-time.Second)
	dNew := e.deployWithObjects(t, fresh, "DN", store.DeployPending, &lapsed)

	existing := e.site(t, "existing", &future)
	live := e.deployWithObjects(t, existing, "DL", store.DeployLive, nil)
	e.serving(t, existing, live)
	dRe := e.deployWithObjects(t, existing, "DR", store.DeployPending, &lapsed)

	require.NoError(t, e.r.RunOnce(ctx))

	got, _ := e.st.Deploys().Get(ctx, dNew.ID)
	require.Equal(t, store.DeployFailed, got.Status)
	require.Contains(t, got.Error, "abandoned")
	require.NotNil(t, got.PurgedAt, "failed deploy objects are purged in the same tick")
	require.Equal(t, 0, e.count(t, deploy.DeployPrefix(fresh.ID, dNew.ID)))
	site, _ := e.st.Sites().Get(ctx, fresh.ID)
	require.Equal(t, store.ReasonFailedFirstDeploy, site.DeletedReason, "new site with no live deploy is soft-deleted")

	got, _ = e.st.Deploys().Get(ctx, dRe.ID)
	require.Equal(t, store.DeployFailed, got.Status)
	site, _ = e.st.Sites().Get(ctx, existing.ID)
	require.Nil(t, site.DeletedAt, "site with a live deploy stays")
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(existing.ID, live.ID)), "live objects untouched")
}

// The claim only moves lease_until, so the run that owns the deploy can still flip it live in the
// window between the claim and the janitor's write. A whole-row write from the claimed copy would
// turn that live deploy back into a failed one, and the purge step would then empty the prefix the
// site's current_deploy_id points at.
//
// Which window this covers is worth naming, because it is not the one finding F1 was about and this
// test could never have seen that one. The hook fires after the claim and before failAbandoned opens
// its transaction, so what stops the write here is the status check on the re-read inside it: the
// row already says live when the janitor reads it. F1's window is the next one along, between that
// re-read and the write it feeds, and it is why the write is conditional as well as the read
// checked. TestJanitorLeavesADeployThatWentLiveAfterItsReRead below covers that one on this driver,
// and internal/reaper/interleaving_test.go drives it against a live Postgres with two real
// transactions.
func TestJanitorLeavesADeployThatWentLive(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	future := e.now.Add(time.Hour)
	s := e.site(t, "race", &future)
	lapsed := e.now.Add(-time.Second)
	d := e.deployWithObjects(t, s, "DRACE", store.DeployPending, &lapsed)

	e.r.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{AfterDeployClaimLapsedPending: lifecycletest.Once(func() {
		fresh, err := e.st.Deploys().Get(ctx, d.ID)
		require.NoError(t, err)
		fresh.Status = store.DeployLive
		finished := e.now
		fresh.FinishedAt = &finished
		fresh.LeaseUntil = nil
		require.NoError(t, e.st.Deploys().Update(ctx, fresh))
		e.serving(t, s, d)
	})})

	require.NoError(t, e.r.RunOnce(ctx))

	got, err := e.st.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, got.Status, "the janitor must not write over a deploy that went live")
	require.Empty(t, got.Error)
	require.Nil(t, got.PurgedAt)
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(s.ID, d.ID)), "the live site keeps its objects")
	site, err := e.st.Sites().Get(ctx, s.ID)
	require.NoError(t, err)
	require.Nil(t, site.DeletedAt, "and the site is not soft-deleted behind the deploy that just landed")
	require.Empty(t, e.changed)
}

// TestJanitorLeavesADeployThatWentLiveAfterItsReRead is finding F1's own window, hermetically. The
// janitor claims a lapsed pending deploy, the run that owns it commits its flip, and the janitor's
// re-read still answers pending: on Postgres because a READ COMMITTED re-read takes no row lock,
// here because that one read is posed. Either way the only thing left to stop failed landing on top
// of live is the write, which names the status it expects to find and therefore matches nothing.
//
// Everything but the read is real. The claim runs against a row that is genuinely pending at that
// moment, the flip is a real committed write made after it, and the statement the janitor writes
// with is production's own against the real row.
func TestJanitorLeavesADeployThatWentLiveAfterItsReRead(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	future := e.now.Add(time.Hour)
	s := e.site(t, "gap", &future)
	lapsed := e.now.Add(-time.Second)
	d := e.deployWithObjects(t, s, "DGAP", store.DeployPending, &lapsed)
	// The copy the claim returns, which is what the re-read goes on answering with once the flip has
	// moved the row on.
	claimed, err := e.st.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployPending, claimed.Status)

	// The flip, committed after the claim and before the janitor's transaction opens, exactly as in
	// the test above. From there the row says live and the janitor's re-read says pending, which is
	// the pair F1 turned on.
	e.r.Store = lifecycletest.Wrap(lifecycletest.StaleDeploy(e.st, claimed),
		lifecycletest.Hooks{AfterDeployClaimLapsedPending: lifecycletest.Once(func() {
			live := *claimed
			live.Status, live.FinishedAt, live.LeaseUntil = store.DeployLive, &e.now, nil
			fired, ferr := e.st.Deploys().Transition(ctx, &live, store.DeployPending)
			require.NoError(t, ferr)
			require.True(t, fired, "the flip has to commit for this test to be about anything")
			e.serving(t, s, d)
		})})

	require.NoError(t, e.r.RunOnce(ctx))

	got, err := e.st.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, got.Status, "the janitor wrote failed over a deploy that had gone live")
	require.Empty(t, got.Error)
	require.Nil(t, got.PurgedAt, "and the purge pass in the same tick claimed it")
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(s.ID, d.ID)), "so the live site keeps its objects")
	site, err := e.st.Sites().Get(ctx, s.ID)
	require.NoError(t, err)
	require.Nil(t, site.DeletedAt, "and the site is not soft-deleted behind the deploy that just landed")
	require.NotNil(t, site.CurrentDeployID, "which is the invariant: no site points at a deploy whose objects are gone")
	require.Equal(t, d.ID, *site.CurrentDeployID)
	require.Empty(t, e.changed)
}

func TestSupersededCleanupRespectsGrace(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	future := e.now.Add(time.Hour)
	s := e.site(t, "s", &future)
	live := e.deployWithObjects(t, s, "LIVE", store.DeployLive, nil)
	e.serving(t, s, live)
	old := e.deployWithObjects(t, s, "OLD", store.DeploySuperseded, nil)
	oldAt := e.now.Add(-2 * time.Minute)
	old.SupersededAt = &oldAt
	require.NoError(t, e.st.Deploys().Update(ctx, old))
	recent := e.deployWithObjects(t, s, "RECENT", store.DeploySuperseded, nil)
	recentAt := e.now.Add(-10 * time.Second)
	recent.SupersededAt = &recentAt
	require.NoError(t, e.st.Deploys().Update(ctx, recent))

	require.NoError(t, e.r.RunOnce(ctx))
	got, _ := e.st.Deploys().Get(ctx, old.ID)
	require.NotNil(t, got.PurgedAt)
	require.Equal(t, 0, e.count(t, deploy.DeployPrefix(s.ID, old.ID)))
	got, _ = e.st.Deploys().Get(ctx, recent.ID)
	require.Nil(t, got.PurgedAt)
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(s.ID, recent.ID)))

	e.now = e.now.Add(2 * time.Minute)
	require.NoError(t, e.r.RunOnce(ctx))
	got, _ = e.st.Deploys().Get(ctx, recent.ID)
	require.NotNil(t, got.PurgedAt, "purged once past the grace period")
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(s.ID, live.ID)))
}

func TestPurgeRetriesAfterBlobFailure(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past := e.now.Add(-time.Minute)
	s := e.site(t, "retry", &past)
	e.deployWithObjects(t, s, "D", store.DeployLive, nil)

	e.bl.fail = true
	err := e.r.RunOnce(ctx)
	require.Error(t, err, "errors are reported")
	got, gerr := e.st.Sites().Get(ctx, s.ID)
	require.NoError(t, gerr, "row survives a failed purge")
	require.Equal(t, store.ReasonExpired, got.DeletedReason)

	e.bl.fail = false
	require.NoError(t, e.r.RunOnce(ctx))
	_, gerr = e.st.Sites().Get(ctx, s.ID)
	require.NoError(t, gerr, "lease is still held by the failed attempt")

	e.now = e.now.Add(6 * time.Minute)
	require.NoError(t, e.r.RunOnce(ctx))
	_, gerr = e.st.Sites().Get(ctx, s.ID)
	require.ErrorIs(t, gerr, store.ErrNotFound, "retried after the lease lapsed")
}

// A purge racing a pending deploy would reach DeleteBySite while the upload is still writing objects
// under sites/<siteId>/, leaving orphans behind and failing the deploy in a confusing way.
func TestPurgeSkipsSiteWithADeployInFlight(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past := e.now.Add(-time.Minute)
	s := e.site(t, "inflight", &past)
	live := e.deployWithObjects(t, s, "DLIVE", store.DeployLive, nil)
	e.serving(t, s, live)
	held := e.now.Add(4 * time.Minute) // a lease the replica running the deploy is still renewing
	pending := e.deployWithObjects(t, s, "DPEND", store.DeployPending, &held)

	require.NoError(t, e.r.RunOnce(ctx))
	got, err := e.st.Sites().Get(ctx, s.ID)
	require.NoError(t, err, "the row survives")
	require.Equal(t, store.ReasonExpired, got.DeletedReason)
	require.Equal(t, 4, e.count(t, deploy.SitePrefix(s.ID)), "nothing under the site prefix is touched")
	stillPending, err := e.st.Deploys().Get(ctx, pending.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployPending, stillPending.Status)

	// Once the deploy is over, the pass after the purge lease lapses takes the site.
	stillPending.Status = store.DeployFailed
	finished := e.now
	stillPending.FinishedAt = &finished
	stillPending.LeaseUntil = nil
	require.NoError(t, e.st.Deploys().Update(ctx, stillPending))
	e.now = e.now.Add(6 * time.Minute)
	require.NoError(t, e.r.RunOnce(ctx))
	_, err = e.st.Sites().Get(ctx, s.ID)
	require.ErrorIs(t, err, store.ErrNotFound)
	require.Equal(t, 0, e.count(t, deploy.SitePrefix(s.ID)))
}

// The check for a deploy in flight is a moment old by the time the rows go, so a request that read
// the site while it was still live can start a deploy in between. Deleting the rows under it would
// leave every object that upload writes from then on with nothing to claim it, and no later pass
// could ever find them. Keeping the rows costs one more sweep instead.
func TestPurgeKeepsTheRowsWhenADeployStartsMidPurge(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past := e.now.Add(-time.Minute)
	s := e.site(t, "midpurge", &past)
	old := e.deployWithObjects(t, s, "DOLD", store.DeployLive, nil)
	e.serving(t, s, old)

	lease := e.now.Add(2 * time.Minute)
	e.r.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{AfterDeployListBySite: lifecycletest.Once(func() {
		e.deployWithObjects(t, s, "DNEW", store.DeployPending, &lease)
	})})

	require.NoError(t, e.r.RunOnce(ctx))
	_, err := e.st.Sites().Get(ctx, s.ID)
	require.NoError(t, err, "the rows stay, so a later pass still owns the prefix")
	got, err := e.st.Deploys().Get(ctx, "DNEW")
	require.NoError(t, err)
	require.Equal(t, store.DeployPending, got.Status, "and the deploy row is not deleted underneath the upload")

	// The pass that expired the site had already emptied the prefix, and the deploy that started
	// under it will fail against a site it can see is deleted. Both are recovered by later passes.
	e.r.Store = e.st
	e.now = e.now.Add(6 * time.Minute) // the purge lease and the deploy lease have both lapsed
	require.NoError(t, e.r.RunOnce(ctx), "purge defers again, the janitor fails the abandoned deploy")
	got, err = e.st.Deploys().Get(ctx, "DNEW")
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, got.Status)

	e.now = e.now.Add(6 * time.Minute)
	require.NoError(t, e.r.RunOnce(ctx))
	_, err = e.st.Sites().Get(ctx, s.ID)
	require.ErrorIs(t, err, store.ErrNotFound, "and the site is finally purged")
	require.Equal(t, 0, e.count(t, deploy.SitePrefix(s.ID)))
}

// A lapsed lease means another replica may have taken the same site and finished it first, so rows
// that are already gone are the expected outcome of a race, not a failure.
func TestPurgeToleratesRowsAlreadyGone(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past := e.now.Add(-time.Minute)
	s := e.site(t, "raced", &past)
	e.deployWithObjects(t, s, "DG", store.DeployLive, nil)

	e.r.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{AfterSiteClaimForPurge: lifecycletest.Once(func() {
		require.NoError(t, e.st.Deploys().DeleteBySite(ctx, s.ID))
		require.NoError(t, e.st.Sites().HardDelete(ctx, s.ID))
	})})

	require.NoError(t, e.r.RunOnce(ctx), "rows another replica already removed are success, not an error")
	require.Equal(t, 0, e.count(t, deploy.SitePrefix(s.ID)))
}

// Every step runs even when an earlier one fails, and each failure is reported.
func TestRunOnceRunsEveryStepAndJoinsErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past := e.now.Add(-time.Minute)
	future := e.now.Add(time.Hour)

	a := e.site(t, "a", &past)
	e.deployWithObjects(t, a, "DA", store.DeployLive, nil)

	b := e.site(t, "b", &future)
	bLive := e.deployWithObjects(t, b, "DB", store.DeployLive, nil)
	e.serving(t, b, bLive)
	sup := e.deployWithObjects(t, b, "DS", store.DeploySuperseded, nil)
	supAt := e.now.Add(-2 * time.Minute)
	sup.SupersededAt = &supAt
	require.NoError(t, e.st.Deploys().Update(ctx, sup))

	c := e.site(t, "c", &future)
	cLive := e.deployWithObjects(t, c, "DC", store.DeployLive, nil)
	e.serving(t, c, cLive)
	lapsed := e.now.Add(-time.Second)
	e.deployWithObjects(t, c, "DP", store.DeployPending, &lapsed)

	e.bl.fail = true
	err := e.r.RunOnce(ctx)
	require.Error(t, err)
	require.Contains(t, err.Error(), "purge:")
	require.Contains(t, err.Error(), "janitor:")
	require.Contains(t, err.Error(), "superseded:")

	// The row writes that need no blob store still happened, so the next pass has less to do.
	got, gerr := e.st.Deploys().Get(ctx, "DP")
	require.NoError(t, gerr)
	require.Equal(t, store.DeployFailed, got.Status)
	require.Nil(t, got.PurgedAt, "purged_at is only set once the objects are actually gone")

	e.bl.fail = false
	e.now = e.now.Add(6 * time.Minute)
	require.NoError(t, e.r.RunOnce(ctx))
	require.Equal(t, 0, e.count(t, deploy.SitePrefix(a.ID)))
	require.Equal(t, 0, e.count(t, deploy.DeployPrefix(b.ID, sup.ID)))
	require.Equal(t, 0, e.count(t, deploy.DeployPrefix(c.ID, "DP")))
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(b.ID, bLive.ID)), "live deploys keep their objects")
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(c.ID, cLive.ID)))
}

// Two replicas sweeping the same store at the same time: the leases must hand each row to exactly
// one of them, and neither may report a failure for work the other did.
func TestTwoReapersShareTheWork(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	past := e.now.Add(-time.Minute)
	var sites []*store.Site
	for _, name := range []string{"one", "two", "three", "four", "five", "six"} {
		s := e.site(t, name, &past)
		d := e.deployWithObjects(t, s, "D-"+name, store.DeployLive, nil)
		e.serving(t, s, d)
		sites = append(sites, s)
	}

	var mu sync.Mutex
	var seen []string
	e.r.OnChange = func(slug string) { mu.Lock(); seen = append(seen, slug); mu.Unlock() }
	second := *e.r
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, r := range []*Reaper{e.r, &second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = r.RunOnce(ctx)
		}()
	}
	wg.Wait()
	require.NoError(t, errors.Join(errs...))

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, seen, len(sites), "each site expires exactly once")
	for _, s := range sites {
		_, err := e.st.Sites().Get(ctx, s.ID)
		require.ErrorIs(t, err, store.ErrNotFound)
		require.Equal(t, 0, e.count(t, deploy.SitePrefix(s.ID)))
	}
}

func TestMetricsUseTheStepLabel(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.r.Metrics = obs.NewMetrics(nil)
	past := e.now.Add(-time.Minute)
	s := e.site(t, "m", &past)
	e.deployWithObjects(t, s, "DM", store.DeployLive, nil)
	future := e.now.Add(time.Hour)
	e.site(t, "kept", &future)

	require.NoError(t, e.r.RunOnce(ctx))
	rec := httptest.NewRecorder()
	e.r.Metrics.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	require.Contains(t, body, `dropshelf_reaper_processed_total{step="expire"} 1`)
	require.Contains(t, body, `dropshelf_reaper_processed_total{step="purge"} 1`)
	require.Contains(t, body, "dropshelf_reaper_errors_total 0")
	require.Contains(t, body, "dropshelf_sites_live 1")
	require.Contains(t, body, "dropshelf_reaper_last_run_timestamp 1.")
}

func TestDefaultsFillTheZeroValues(t *testing.T) {
	e := newEnv(t)
	r := &Reaper{Store: e.st, Blob: e.bl}
	require.Equal(t, defaultBatch, r.batch(), "a zero batch must never reach LIMIT, SQLite reads a negative limit as unlimited")
	require.Equal(t, defaultLeaseTTL, r.leaseTTL())
	require.False(t, r.now().IsZero(), "a nil clock falls back to the wall clock")
	require.NoError(t, r.RunOnce(context.Background()), "a nil clock, logger and metrics are usable")
}

func TestRunStopsOnContext(t *testing.T) {
	e := newEnv(t)
	e.r.Interval = 10 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() { e.r.Run(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop")
	}
}

// TestMarkPurgedRefusesALiveDeploy pins the backstop behind internal/deploy's own refusal. purged_at
// on a live deploy says the objects behind the prefix a site is serving are gone, which is the one
// state nothing downstream has an answer for, and the conditional write alone would not stop it: the
// status this pass read is the status it would write from, so the condition fires happily.
//
// Reaching it takes a deploy that went live after the claim, which is the interleaving Publish now
// refuses in the statement that writes. That is what makes this a backstop rather than a path, and
// it is asserted here so a later change to either side cannot quietly remove it.
func TestMarkPurgedRefusesALiveDeploy(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	s := e.site(t, "backstop", nil)
	lease := e.now.Add(5 * time.Minute)
	d := e.deployWithObjects(t, s, "01LIVEAGAIN", store.DeploySuperseded, &lease)
	e.serving(t, s, d)
	d.Status = store.DeployLive
	require.NoError(t, e.st.Deploys().Update(ctx, d))

	marked, err := e.r.markPurged(ctx, e.now, d.ID)
	require.NoError(t, err, "a refusal is not an error: the pass goes on to the rest of its batch")
	require.False(t, marked)
	got, err := e.st.Deploys().Get(ctx, d.ID)
	require.NoError(t, err)
	require.Nil(t, got.PurgedAt, "a live deploy is never stamped as purged")
	require.Equal(t, store.DeployLive, got.Status)
	require.NotNil(t, got.LeaseUntil, "and the row is left exactly as it was found")
}

// TestKeepHistoryKeepsTheNewestVersions pins design 2026-09-14 section 6.5 end to end: with
// KeepHistory 2 a site with three old versions loses the oldest and keeps the two newest, whatever
// their status, the live one is never a candidate, and a draft newer than the live one is kept.
func TestKeepHistoryKeepsTheNewestVersions(t *testing.T) {
	e := newEnv(t)
	e.r.KeepHistory = 2
	ctx := context.Background()
	future := e.now.Add(time.Hour)
	s := e.site(t, "kh", &future)
	old := e.now.Add(-2 * time.Minute)
	// The row is written here rather than through deployWithObjects because created_at is what the
	// ranking reads and the store's Update deliberately never rewrites it.
	mk := func(id string, status store.DeployStatus, createdAt time.Time) *store.Deploy {
		for _, p := range []string{"index.html", "a.txt"} {
			require.NoError(t, e.bl.Put(ctx, deploy.ObjectKey(s.ID, id, p), strings.NewReader("x"), 1, blob.PutOptions{}))
		}
		d := &store.Deploy{ID: id, SiteID: s.ID, Status: status, Source: "api", CreatedBy: "U", CreatedAt: createdAt, FinishedAt: &old}
		if status == store.DeploySuperseded {
			d.SupersededAt = &old
		}
		require.NoError(t, e.st.Deploys().Create(ctx, d))
		return d
	}
	v1 := mk("V1", store.DeploySuperseded, e.now.Add(-50*time.Minute))
	v2 := mk("V2", store.DeploySuperseded, e.now.Add(-40*time.Minute))
	live := mk("LIVE", store.DeployLive, e.now.Add(-30*time.Minute))
	e.serving(t, s, live)
	draft := mk("DRAFT", store.DeployReady, e.now.Add(-20*time.Minute))

	require.NoError(t, e.r.RunOnce(ctx))
	got, _ := e.st.Deploys().Get(ctx, v1.ID)
	require.NotNil(t, got.PurgedAt, "the third-newest version is beyond keepHistory 2")
	require.Equal(t, 0, e.count(t, deploy.DeployPrefix(s.ID, v1.ID)))
	for _, kept := range []*store.Deploy{v2, draft, live} {
		got, _ = e.st.Deploys().Get(ctx, kept.ID)
		require.Nil(t, got.PurgedAt, "%s is kept", kept.ID)
		require.Equal(t, 2, e.count(t, deploy.DeployPrefix(s.ID, kept.ID)))
	}
	got, _ = e.st.Deploys().Get(ctx, v2.ID)
	require.Equal(t, store.DeploySuperseded, got.Status, "the row stays as history")

	// keepHistory 0 keeps none: every superseded or ready version past the grace goes, the draft
	// with them, which is the cost of that setting.
	e.r.KeepHistory = 0
	require.NoError(t, e.r.RunOnce(ctx))
	for _, gone := range []*store.Deploy{v2, draft} {
		got, _ = e.st.Deploys().Get(ctx, gone.ID)
		require.NotNil(t, got.PurgedAt, "%s is purged under keepHistory 0", gone.ID)
		require.Equal(t, 0, e.count(t, deploy.DeployPrefix(s.ID, gone.ID)))
	}
	got, _ = e.st.Deploys().Get(ctx, live.ID)
	require.Nil(t, got.PurgedAt, "the live deploy is never a candidate")
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(s.ID, live.ID)))
}
