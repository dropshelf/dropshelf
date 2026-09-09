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
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
)

type flaky struct {
	blob.Store
	fail bool
}

func (f *flaky) Delete(ctx context.Context, keys []string) error {
	if f.fail {
		return errors.New("bucket unavailable")
	}
	return f.Store.Delete(ctx, keys)
}

// hookStore fires a callback right after a claim returns. That is where every interesting race in
// this package lives: a claim only moves lease_until, so the row can change between the claim and
// the write that acts on what it returned. Tx delegates to the wrapped store, so the callbacks the
// reaper runs inside a transaction see the real store and not this wrapper.
type hookStore struct {
	store.Store
	afterClaimLapsedPending func()
	afterClaimForPurge      func()
	afterListBySite         func()
}

func (h *hookStore) Deploys() store.DeployRepo {
	return &hookDeploys{DeployRepo: h.Store.Deploys(), after: h.afterClaimLapsedPending, afterList: h.afterListBySite}
}

func (h *hookStore) Sites() store.SiteRepo {
	return &hookSites{SiteRepo: h.Store.Sites(), after: h.afterClaimForPurge}
}

type hookDeploys struct {
	store.DeployRepo
	after     func()
	afterList func()
}

func (h *hookDeploys) ClaimLapsedPending(ctx context.Context, now, leaseUntil time.Time, limit int) ([]store.Deploy, error) {
	out, err := h.DeployRepo.ClaimLapsedPending(ctx, now, leaseUntil, limit)
	if h.after != nil {
		h.after()
	}
	return out, err
}

func (h *hookDeploys) ListBySite(ctx context.Context, siteID string) ([]store.Deploy, error) {
	out, err := h.DeployRepo.ListBySite(ctx, siteID)
	if h.afterList != nil {
		h.afterList()
	}
	return out, err
}

type hookSites struct {
	store.SiteRepo
	after func()
}

func (h *hookSites) ClaimForPurge(ctx context.Context, deletedBefore, now, leaseUntil time.Time, limit int) ([]store.Site, error) {
	out, err := h.SiteRepo.ClaimForPurge(ctx, deletedBefore, now, leaseUntil, limit)
	if h.after != nil {
		h.after()
	}
	return out, err
}

func once(fn func()) func() {
	var o sync.Once
	return func() { o.Do(fn) }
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

// serving points a site at a deploy the way the flip in internal/deploy does: inside a transaction,
// on a row re-read there. SiteRepo.Update is refused anywhere else, because a whole-row write from a
// row read outside the transaction is what reverted a flip's pointer once already.
func (e *env) serving(t *testing.T, s *store.Site, d *store.Deploy) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, e.st.Tx(ctx, func(tx store.Store) error {
		cur, err := tx.Sites().Get(ctx, s.ID)
		if err != nil {
			return err
		}
		cur.CurrentDeployID = &d.ID
		cur.UpdatedAt = e.now
		return tx.Sites().Update(ctx, cur)
	}))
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
	d := e.deployWithObjects(t, s, "D1", store.DeployLive, nil)
	e.serving(t, s, d)
	future := e.now.Add(time.Hour)
	e.site(t, "young", &future)

	// Purge happens in the same tick, after expire, so the only place the expired row is visible is
	// between the two steps: this reads it as the purge step's claim saw it.
	var atPurge *store.Site
	e.r.Store = &hookStore{Store: e.st, afterClaimForPurge: once(func() {
		var err error
		atPurge, err = e.st.Sites().Get(ctx, s.ID)
		require.NoError(t, err)
	})}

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
func TestJanitorLeavesADeployThatWentLive(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	future := e.now.Add(time.Hour)
	s := e.site(t, "race", &future)
	lapsed := e.now.Add(-time.Second)
	d := e.deployWithObjects(t, s, "DRACE", store.DeployPending, &lapsed)

	e.r.Store = &hookStore{Store: e.st, afterClaimLapsedPending: once(func() {
		fresh, err := e.st.Deploys().Get(ctx, d.ID)
		require.NoError(t, err)
		fresh.Status = store.DeployLive
		finished := e.now
		fresh.FinishedAt = &finished
		fresh.LeaseUntil = nil
		require.NoError(t, e.st.Deploys().Update(ctx, fresh))
		e.serving(t, s, d)
	})}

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
	e.r.Store = &hookStore{Store: e.st, afterListBySite: once(func() {
		e.deployWithObjects(t, s, "DNEW", store.DeployPending, &lease)
	})}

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

	e.r.Store = &hookStore{Store: e.st, afterClaimForPurge: once(func() {
		require.NoError(t, e.st.Deploys().DeleteBySite(ctx, s.ID))
		require.NoError(t, e.st.Sites().HardDelete(ctx, s.ID))
	})}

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
