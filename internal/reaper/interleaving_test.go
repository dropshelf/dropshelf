package reaper

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/diskcache"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/serve"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
)

// pgEnv is one janitor, one deploy service and one drop host over one live Postgres schema and one
// object store, which is what finding F1 needs: the two writers whose interleaving it is about are a
// reaper replica and a deploy run, and posing either of them in the store would demonstrate
// something weaker than the two of them meeting. The drop host is there because the finding is about
// what a visitor gets, and an object that is present is a weaker claim than a request that is
// answered.
type pgEnv struct {
	st      store.Store
	held    *lifecycletest.HeldBlob
	svc     *deploy.Service
	r       *Reaper
	user    auth.Principal
	now     time.Time
	visitor serve.VisitorAuth
	log     *slog.Logger
}

func newPGEnv(t *testing.T) *pgEnv {
	db := lifecycletest.Postgres(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	objects, err := fs.New(t.TempDir())
	require.NoError(t, err)
	held := lifecycletest.NewHeldBlob(objects)
	// A unique owner id, for the reason internal/deploy's own environment gives: LockOwner is a
	// per-database advisory lock, so a fixed literal would have this package's deploys wait on
	// another package's drop-limit transaction and put that wait in these tests' timings.
	u := &store.User{ID: ulid.Make().String(), Email: "u@example.com", Name: "U", CreatedAt: now, LastLoginAt: now}
	require.NoError(t, db.Users().Create(ctx, u))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	svc := &deploy.Service{Store: db, Blob: held,
		Uploader:  &deploy.Uploader{Blob: held, Concurrency: 2, SpoolDir: t.TempDir()},
		Limits:    deploy.Limits{MaxFiles: 100, MaxFileBytes: 1 << 20, MaxTotalBytes: 4 << 20},
		Retention: retention.Rules{Default: 7, MaxCustom: 365, AllowForever: true},
		Slugs:     slug.NewChecker(nil), MaxDropsPerUser: 10, MaxZipBytes: 1 << 20, MaxConcurrent: 2,
		LeaseTTL: 2 * time.Minute, SpoolDir: t.TempDir(),
		Now: func() time.Time { return now }, Log: log}
	svc.Init()

	// The janitor's clock is an hour ahead of the deploy's, which is the finding's precondition: the
	// deploy's lease looks lapsed to this replica while the run that owns it is still going. Clock
	// skew past three quarters of the lease TTL does this, and so does a resumed process.
	r := &Reaper{Store: db, Blob: held, Interval: time.Minute, GracePeriod: time.Minute,
		PurgeGrace: time.Minute, LeaseTTL: 5 * time.Minute, Batch: 10,
		Now: func() time.Time { return now.Add(time.Hour) }, Log: log}

	// The drop host's visitor authentication, wired the way internal/server wires auth.provider none.
	// Nothing below turns on who the visitor is; what matters is that the request goes through the
	// real handler's first step rather than around it.
	none, err := auth.NewNone(ctx, db, now)
	require.NoError(t, err)

	return &pgEnv{st: db, held: held, svc: svc, r: r,
		user: auth.Principal{UserID: u.ID, Email: u.Email, Kind: auth.KindSession}, now: now,
		visitor: serve.OpenVisitor{Auth: none}, log: log}
}

// request drives the real drop host for one visitor request and returns the status and the body.
//
// It is the production handler over the production caches, the production slug lookup and the
// production newest-deploy reader, because the claim this test makes is about what a visitor of a
// live drop gets and any of those posed differently would be a claim about something else.
//
// The caches are built per call and that is deliberate. They are per replica and hold a drop for a
// second, so a request that finds them cold is what every replica's next request is; building them
// fresh is what keeps an answer after the purge from being an answer an earlier request warmed into
// the object cache.
func (e *pgEnv) request(ctx context.Context, cache *diskcache.Cache, name, path string) (int, string) {
	drops := serve.NewSlugCache(func(ctx context.Context, s string) (*store.Drop, error) {
		return e.st.Drops().GetBySlugIncludingDeleted(ctx, s)
	}, time.Second, func() time.Time { return e.now })
	h := serve.New(serve.Config{DashboardURL: "https://drop.example.com", MaxObjectBytes: 1 << 20},
		drops, serve.NewManifestCache(e.held, 1<<20, nil), serve.NewStoreDropReader(e.st),
		serve.NewStoreAccess(e.st, func() time.Time { return e.now }), cache, e.held,
		e.visitor, func() time.Time { return e.now }, nil, e.log, nil)
	req := httptest.NewRequest(http.MethodGet, "https://"+name+".drop.example.com"+path, nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req.WithContext(serve.WithSlug(ctx, name)))
	return rr.Code, rr.Body.String()
}

func zipOf(t *testing.T, files map[string]string) (io.Reader, int64) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(body))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return bytes.NewReader(buf.Bytes()), int64(buf.Len())
}

// served is the one file the drop publishes, and what a visitor has to get back for the drop to be
// serving it.
const served = "<h1>served</h1>"

// TestTheJanitorNeverFailsADeployThatIsGoingLive is finding F1, the Critical both review seats
// reached independently and neither reached from a test. The comment the defect lived under rested
// failAbandoned on the store taking a write lock at BEGIN. internal/store/postgres opens READ
// COMMITTED, and the janitor's re-read takes no row lock there, so the claimed copy of the row it
// writes back can be stale by the time it writes it.
//
// The interleaving, driven rather than posed. A deploy is parked between its pending row and its
// flip, where a real one spends its time. The janitor claims its lapsed lease, opens its
// transaction, and re-reads the deploy: still pending. Inside that read-write gap the deploy is
// released, and its flip makes the deploy live, writes the drop pointer and commits. The janitor
// then writes its whole claimed row back, and the statement re-evaluates only WHERE id, so failed
// lands on top of live. The purge pass in the same tick claims the deploy, because a failed deploy
// with purged_at null is exactly what it is for, and empties the prefix the live drop is serving
// from.
//
// The fix, and what this test says about it. Both of the deploy's status transitions are now
// conditional on the status their own read returned: the janitor writes failed only from pending,
// and the flip writes live only from pending. Guarding one of the two would have passed this test
// and left the other direction open, which is a flip writing live over a deploy the janitor had
// already failed and purged, so the store has no unconditional status write left at all.
//
// The flip runs on a schedule of its own inside a lifecycletest.Gap, and that is what keeps this
// test honest across a different fix as well: a locked re-read on the janitor's side would make the
// flip wait for the janitor rather than deadlock against it, and the janitor would give up waiting
// and finish. The two end with different writers winning, and the assertions below are written
// about the invariant rather than about the winner, so both pass:
//
//   - Conditional transitions, which is what landed. The flip wins the gap, the janitor's write
//     matches nothing, and the drop serves.
//   - A locked re-read as well, so the flip cannot commit inside the gap at all. The janitor wins,
//     the deploy is failed and purged, and the drop is soft-deleted with nothing ever having pointed
//     at that prefix.
//
// Both are the invariant holding: a drop is never left pointing at a deploy whose objects are gone.
func TestTheJanitorNeverFailsADeployThatIsGoingLive(t *testing.T) {
	e := newPGEnv(t)
	ctx := context.Background()

	body, n := zipOf(t, map[string]string{"index.html": served})
	release := e.held.Hold("")
	res, err := e.svc.Create(ctx, deploy.Request{Type: store.TypeSite, Principal: e.user, Slug: "served", Retention: "30d",
		Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	// The run has to be inside its upload before the janitor claims it, so that this is a deploy in
	// flight racing the janitor rather than one that had not begun.
	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	require.NoError(t, e.held.Arrived(actx), "the deploy has to park inside its upload")
	pending, err := e.st.Drops().Get(ctx, res.Drop.ID)
	require.NoError(t, err)
	require.Nil(t, pending.CurrentDeployID, "nothing is serving yet: the deploy is still uploading")

	// The flip is released inside the janitor's read-write gap and runs there on its own goroutine,
	// which is what lets the janitor stop waiting for it. Every observation it makes is captured and
	// asserted below, on the test's goroutine.
	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var orderErr, flipErr, servingErr error
	var flipped *store.Deploy
	var serving *store.Drop
	var duringStatus int
	var duringBody string
	duringCache, err := diskcache.New(t.TempDir(), 1<<20)
	require.NoError(t, err)
	flipDone := make(chan struct{})
	go func() {
		defer close(flipDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		release()
		e.svc.Wait()
		flipped, flipErr = e.st.Deploys().Get(ctx, res.Deploy.ID)
		serving, servingErr = e.st.Drops().Get(ctx, res.Drop.ID)
		duringStatus, duringBody = e.request(ctx, duringCache, "served", "/")
	}()

	// One hook at both ends of the gap: after the janitor's re-read, and before the write it makes
	// from what it read. A fix closes the gap by replacing one of those two, and whichever one it
	// leaves alone still opens the gap here. The guards are what keep the hook off the purge pass's
	// own read-write pair on the same row, later in the same tick: the janitor's re-read sees a
	// pending row, and the write it makes carries failed with no purge stamp.
	atGap := lifecycletest.Once(func() { gap.Reach() })
	e.r.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{InTx: true,
		AfterDeployGet: func(d *store.Deploy) {
			if d != nil && d.ID == res.Deploy.ID && d.Status == store.DeployPending {
				atGap()
			}
		},
		BeforeDeployUpdate: func(d *store.Deploy) {
			if d != nil && d.ID == res.Deploy.ID && d.Status == store.DeployFailed && d.PurgedAt == nil {
				atGap()
			}
		}})

	require.NoError(t, e.r.RunOnce(ctx))
	<-flipDone

	// The two writers met, and these assertions say so. They are separate from the invariant
	// assertions at the end for a reason that outlives the fix: a test that stopped driving the
	// interleaving would otherwise pass while establishing nothing, and these are what make that a
	// red test with an instruction in it.
	require.True(t, e.held.Held(), "the deploy has to have parked between its pending row and its flip")
	require.True(t, gap.Reached(),
		"the janitor has to have reached its read-write gap on this deploy; if a fix replaced both the re-read and the write it makes, move this hook to the calls it makes instead")
	require.NoError(t, orderErr, "the flip must not be released before the janitor is inside that gap")
	require.NoError(t, flipErr, "the deploy row has to be readable after the run")
	require.NoError(t, servingErr, "and so does the drop row")
	require.NotNil(t, flipped)
	require.NotNil(t, serving)

	if gap.Interleaved() {
		// The flip won the gap, which the fix that landed lets it do. The drop was live and answering
		// for its files while the janitor's transaction was still open, which is the whole
		// precondition of the loss: what the janitor goes on to write, it writes over a published drop.
		require.Equal(t, store.DeployLive, flipped.Status, "the flip committed inside the janitor's read-write gap")
		require.NotNil(t, serving.CurrentDeployID)
		require.Equal(t, res.Deploy.ID, *serving.CurrentDeployID, "and the drop was pointed at it")
		require.Equal(t, http.StatusOK, duringStatus, "the drop answered for its files: a visitor's request was served")
		require.Equal(t, served, duringBody, "with the body the deploy uploaded")
	}

	// What is on the record after the tick, read here so that a read which fails is a failure of its
	// own rather than a claim about the invariant that follows.
	after, err := e.st.Drops().Get(ctx, res.Drop.ID)
	require.NoError(t, err)
	got, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	_, manifestErr := e.held.Head(ctx, deploy.ManifestKey(res.Drop.ID, res.Deploy.ID))
	_, indexErr := e.held.Head(ctx, deploy.ObjectKey(res.Drop.ID, res.Deploy.ID, "index.html"))
	for _, err := range []error{manifestErr, indexErr} {
		if err != nil {
			require.ErrorIs(t, err, blob.ErrNotFound,
				"an object read that failed for any other reason says nothing about whether the purge ran")
		}
	}
	// Both rows were readable a line above, on assertions that would have failed loudly, so a 503
	// below is the drop host unable to read the objects and never this test unable to reach its store.
	cache, err := diskcache.New(t.TempDir(), 1<<20)
	require.NoError(t, err)
	status, page := e.request(ctx, cache, "served", "/")

	if after.CurrentDeployID != nil && *after.CurrentDeployID == res.Deploy.ID {
		// The drop is still serving this deploy, so everything the drop promises about it has to
		// hold: the row says live, nothing has purged it, its objects are there, and a request for
		// its one file is answered with that file. Before the fix not one of those was true.
		assert.Equal(t, store.DeployLive, got.Status, "the janitor wrote failed over a deploy that had gone live")
		assert.Empty(t, got.Error)
		assert.Nil(t, got.PurgedAt, "and the purge pass in the same tick claimed it")
		assert.NoError(t, manifestErr, "the manifest of the deploy the live drop points at is gone")
		assert.NoError(t, indexErr, "and so is index.html")
		assert.Equal(t, http.StatusOK, status,
			"so the live drop no longer answers for its files: the drop host cannot read them and says 503")
		// The body is asserted only against a 200, so that a failure report carries the status a
		// visitor got rather than a page of error HTML. The claim is unweakened: the two together
		// are what serving the file means, and a 200 that carried anything else would fail here.
		if status == http.StatusOK {
			assert.Equal(t, served, page, "and answers it with the file the deploy uploaded")
		}
	} else {
		// The janitor won the race, which a fix that locks its re-read would make it do. Then
		// nothing ever pointed at the purged prefix, and this is the load-bearing claim: no drop row
		// names a deploy whose objects are gone.
		assert.Nil(t, after.CurrentDeployID, "the drop points at no deploy at all")
		// The status is worth asserting and worth reading carefully. It is not the difference
		// between a page and an outage: the publishing page is a 503 by design, so a live drop with
		// nothing serving would answer 503 here and be right to. What makes 503 wrong on this path
		// is that the janitor's own pass soft-deletes a drop whose first deploy it failed, and a
		// deleted row is answered from the row itself with the drop's 404 page. A 503 here would mean
		// the row said something else.
		assert.NotEqual(t, http.StatusServiceUnavailable, status,
			"the janitor failed this drop's only deploy and soft-deleted it, so a visitor gets its deleted page")
	}
}

// TestAPurgePassThatOutrunsItsLeaseLeavesTheRestOfItsBatch is the Critical from the final
// whole-branch review. It needs no staged transaction, and that is a claim about the finding rather
// than a convenience: the two operations meet between this package's transactions rather than
// inside one, so what it turns on is the pass's own bookkeeping and newEnv's store is enough to
// show it. The Postgres tests above are the ones whose findings live inside a transaction.
//
// The finding. ClaimUnpurged leases up to a batch of versions for one lease TTL, and the pass then
// works through them one object prefix at a time without renewing anything. A blob store slow
// enough to push that pass past the TTL leaves the rows at the end of its batch carrying a lease
// that has lapsed, and a lapsed lease is exactly what internal/deploy's Publish is allowed to write
// live through: its own read of the lease passes, the condition in swap's statement passes, the
// manager is told 200, and this pass then empties the prefix the drop has just been pointed at.
// markPurged refuses to stamp a row that is live, which is the backstop doing its job and no help
// at all to the visitor: what is left is a drop that answers 503 on every path until somebody
// publishes again, a row that still says live, and no purged_at to say what happened.
//
// The interleaving, driven rather than posed. The pass is held inside the delete of the first
// version of its batch, which is where a real slow one spends its time, and inside that hook, on
// the pass's own goroutine, the clock moves past the lease the claim took and a manager publishes
// the second version of the batch. The hook is a rendezvous and not a duration: no sleep, no second
// goroutine and no bound, so the order is the same on a loaded machine as on an idle one. The Gap
// the other tests here use is for an operation that has to commit from a goroutine of its own so
// that a fix which serialises the two completes rather than deadlocks; nothing can block here,
// because the fix is one conditional statement made outside any transaction.
//
// The fix, and what this test says about it. The lease is renewed per deploy as the pass works
// through its batch, conditionally on still being held, so a pass that has outrun its claim is told
// so and leaves that version where it is for the next tick. The assertions are the invariant rather
// than the mechanism, which is what keeps them worth reading after a different fix: the objects of
// the version a drop points at are there. Before the fix they were gone.
func TestAPurgePassThatOutrunsItsLeaseLeavesTheRestOfItsBatch(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Nothing is kept, so both versions below are candidates and one claim leases the pair: a batch
	// is the precondition of the finding, since the lease is what the batch shares.
	e.r.KeepHistory = 0
	future := e.now.Add(time.Hour)
	s := e.drop(t, "batch", &future)

	ended := e.now.Add(-10 * time.Minute)
	mk := func(id string, status store.DeployStatus, finished time.Time) *store.Deploy {
		d := e.deployWithObjects(t, s, id, status, nil)
		d.FinishedAt = &finished
		require.NoError(t, e.st.Deploys().Update(ctx, d))
		return d
	}
	e.serving(t, s, mk("LIVE", store.DeployLive, ended))
	v1 := mk("V1", store.DeployReady, ended)
	v2 := mk("V2", store.DeployReady, ended.Add(time.Minute))

	// Publish is the manager's half, through the real service: what the finding is about is a
	// version that internal/deploy let somebody make live, and a row this test made live by hand
	// would be a claim about something else.
	svc := &deploy.Service{Store: e.st, Now: func() time.Time { return e.now },
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}

	var target string
	var publishErr error
	e.bl.onDelete = lifecycletest.OnceWith(func(keys []string) {
		// Which of the two the pass reaches first is the store's to decide, since the claim's
		// RETURNING promises no order, so the publish aims at whichever one is not being deleted
		// here. That is the version still ahead of the pass, and the one the finding is about.
		switch {
		case strings.HasPrefix(keys[0], deploy.DeployPrefix(s.ID, v1.ID)):
			target = v2.ID
		case strings.HasPrefix(keys[0], deploy.DeployPrefix(s.ID, v2.ID)):
			target = v1.ID
		default:
			return
		}
		// The clock moves past the lease the claim took, which is what a slow blob store does to a
		// batch: five minutes of deleting, and the rows still ahead of the pass are no longer its.
		e.now = e.now.Add(6 * time.Minute)
		// force: the drafts here are made by hand with no base, and the finding is about leases, not
		// about what a draft was built on.
		publishErr = svc.Publish(ctx, auth.Principal{UserID: s.OwnerID, Kind: auth.KindSession}, s, target, true)
	})

	require.NoError(t, e.r.RunOnce(ctx))

	// The two operations met, and these say so. They are separate from the invariant below because a
	// test that stopped driving the interleaving has to be a red test rather than a pass that
	// established nothing.
	require.NotEmpty(t, target, "the pass has to have reached one of the two claimed versions; if the fixture stopped producing a batch, this hook is no longer inside one")
	require.NoError(t, publishErr, "and the manager's publish of the version still ahead of the pass has to have succeeded, through a lease that had lapsed")

	published, err := e.st.Deploys().Get(ctx, target)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, published.Status, "the version the manager published is the live one")
	drop, err := e.st.Drops().Get(ctx, s.ID)
	require.NoError(t, err)
	require.NotNil(t, drop.CurrentDeployID)
	require.Equal(t, target, *drop.CurrentDeployID, "and the drop points at it")

	// The invariant: a drop never points at a version whose objects are gone.
	require.Nil(t, published.PurgedAt, "a live version is never stamped as purged")
	require.Equal(t, 2, e.count(t, deploy.DeployPrefix(s.ID, target)),
		"the pass emptied the prefix of the version the drop is serving, under a lease it had already outrun")

	// The rest of the batch is still done, which is what makes the refusal above one row's rather
	// than the pass giving up.
	first := v1.ID
	if target == v1.ID {
		first = v2.ID
	}
	purged, err := e.st.Deploys().Get(ctx, first)
	require.NoError(t, err)
	require.NotNil(t, purged.PurgedAt, "the version the pass still held its lease on is purged")
	require.Equal(t, 0, e.count(t, deploy.DeployPrefix(s.ID, first)))
}
