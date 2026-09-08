package deploy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
	"github.com/dropshelf/dropshelf/internal/store/sqlite"
)

// gate lets a test hold every Put until released, so a deploy stays pending, and fail some or all of
// them. failSuffix narrows the failure to the keys ending in it, which is how a test gets real
// objects into the store before the deploy goes wrong, and holdSuffix does the same for the hold: an
// empty one holds everything, so a deploy that has to have uploaded something before it stalls sets
// it to the manifest, which the uploader writes last.
type gate struct {
	blob.Store
	hold       chan struct{}
	holdSuffix string
	fail       error
	failSuffix string
}

func (g *gate) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) error {
	if g.hold != nil && strings.HasSuffix(key, g.holdSuffix) {
		// The hold gives up when the run's context does, which is what a driver that honours its
		// context does and what lets a shutdown cancel an upload that is still in flight.
		select {
		case <-g.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if g.fail != nil && strings.HasSuffix(key, g.failSuffix) {
		return g.fail
	}
	return g.Store.Put(ctx, key, r, size, opts)
}

// leaseStore wraps a store to watch the heartbeat: it counts renewals and can fail every one of them.
// A fixed clock writes the same lease_until every time, so counting the calls is the only way to see
// that the heartbeat is alive.
type leaseStore struct {
	store.Store
	renews atomic.Int32
	fail   error // set before the run starts, never while it is going
}

func (l *leaseStore) Deploys() store.DeployRepo {
	return &leaseDeploys{DeployRepo: l.Store.Deploys(), owner: l}
}

type leaseDeploys struct {
	store.DeployRepo
	owner *leaseStore
}

func (d *leaseDeploys) RenewLease(ctx context.Context, id string, until time.Time) error {
	d.owner.renews.Add(1)
	if d.owner.fail != nil {
		return d.owner.fail
	}
	return d.DeployRepo.RenewLease(ctx, id, until)
}

// unreadableDeploys wraps a store whose deploy reads fail from the moment on is set, the shape of a
// store that has gone away by the time the failure path needs it. Only Get is affected; a read inside
// a transaction goes to the store underneath, which is where the promoted Tx sends it.
type unreadableDeploys struct {
	store.Store
	on  atomic.Bool
	err error
}

func (u *unreadableDeploys) Deploys() store.DeployRepo {
	return &unreadableDeployRepo{DeployRepo: u.Store.Deploys(), owner: u}
}

type unreadableDeployRepo struct {
	store.DeployRepo
	owner *unreadableDeploys
}

func (d *unreadableDeployRepo) Get(ctx context.Context, id string) (*store.Deploy, error) {
	if d.owner.on.Load() {
		return nil, d.owner.err
	}
	return d.DeployRepo.Get(ctx, id)
}

// janitorFirst wraps a store whose deploy reads answer with a row the janitor has already failed and
// purged, and counts every write aimed at it.
type janitorFirst struct {
	store.Store
	row     *store.Deploy
	updates atomic.Int32
}

func (j *janitorFirst) Deploys() store.DeployRepo {
	return &janitorFirstRepo{DeployRepo: j.Store.Deploys(), owner: j}
}

type janitorFirstRepo struct {
	store.DeployRepo
	owner *janitorFirst
}

func (d *janitorFirstRepo) Get(ctx context.Context, id string) (*store.Deploy, error) {
	row := *d.owner.row
	return &row, nil
}

func (d *janitorFirstRepo) Update(ctx context.Context, dep *store.Deploy) error {
	d.owner.updates.Add(1)
	return nil
}

// lostAck wraps a store whose transactions commit and then report an error, the shape of a commit
// whose acknowledgement never came back. Work that actually landed is reported as a failure.
type lostAck struct {
	store.Store
	err error
}

func (l *lostAck) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	if err := l.Store.Tx(ctx, fn); err != nil {
		return err
	}
	return l.err
}

type env struct {
	svc   *Service
	st    store.Store
	blob  *gate
	admin auth.Principal
	user  auth.Principal
	now   time.Time
}

func newEnv(t *testing.T, maxConcurrent int) *env {
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	require.NoError(t, db.Migrate(ctx))
	inner, err := fs.New(t.TempDir())
	require.NoError(t, err)
	g := &gate{Store: inner}
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)

	none, err := auth.NewNone(ctx, db, now)
	require.NoError(t, err)
	admin, _ := none.Authenticate(nil)
	u := &store.User{ID: "01USER", Email: "u@example.com", Name: "U", CreatedAt: now, LastLoginAt: now}
	require.NoError(t, db.Users().Create(ctx, u))

	svc := &Service{
		Store: db, Blob: g, Uploader: &Uploader{Blob: g, Concurrency: 2, SpoolDir: t.TempDir()},
		Limits: lim, MaxZipBytes: 1 << 20, MaxConcurrent: maxConcurrent, LeaseTTL: 2 * time.Minute,
		Retention: retention.Rules{Default: 7, MaxCustom: 365, AllowPinned: true},
		Slugs:     slug.NewChecker([]string{"admin"}), MaxSitesPerUser: 2, SpoolDir: t.TempDir(),
		Now: func() time.Time { return now }, Log: slog.Default(),
	}
	svc.Init()
	return &env{svc: svc, st: db, blob: g, admin: *admin, user: auth.Principal{UserID: u.ID, Email: u.Email, Kind: auth.KindSession}, now: now}
}

func zipBody(t *testing.T, files ...zfile) (io.Reader, int64) {
	var buf bytes.Buffer
	zw := zipWriterInto(&buf)
	for _, f := range files {
		w, err := zw.Create(f.name)
		require.NoError(t, err)
		_, _ = w.Write([]byte(f.body))
	}
	require.NoError(t, zw.Close())
	return bytes.NewReader(buf.Bytes()), int64(buf.Len())
}

func (e *env) create(t *testing.T, p auth.Principal, slugName, ret string, files ...zfile) (*Result, error) {
	body, n := zipBody(t, files...)
	return e.svc.Create(context.Background(), Request{Principal: p, Slug: slugName, Retention: ret, Body: body, ContentLength: n, Source: "api"})
}

func TestCreateHappyPath(t *testing.T) {
	e := newEnv(t, 4)
	res, err := e.create(t, e.user, "hello", "", zfile{name: "index.html", body: "<h1>"})
	require.NoError(t, err)
	require.Equal(t, "hello", res.Site.Slug)
	require.Equal(t, store.DeployPending, res.Deploy.Status)
	require.NotNil(t, res.Deploy.LeaseUntil)
	e.svc.Wait()

	ctx := context.Background()
	site, err := e.st.Sites().GetBySlug(ctx, "hello")
	require.NoError(t, err)
	require.Equal(t, res.Deploy.ID, *site.CurrentDeployID)
	require.Equal(t, 7, *site.RetentionDays)
	require.True(t, site.ExpiresAt.Equal(e.now.Add(7*24*time.Hour)))

	d, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, d.Status)
	require.Equal(t, 1, d.FileCount)
	require.NotNil(t, d.FinishedAt)
	require.Nil(t, d.LeaseUntil)

	_, err = e.blob.Head(ctx, ManifestKey(site.ID, d.ID))
	require.NoError(t, err)
}

func TestCreateGeneratesSlugAndParsesRetention(t *testing.T) {
	e := newEnv(t, 4)
	res, err := e.create(t, e.user, "", "pinned", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	require.NoError(t, slug.Validate(res.Site.Slug))
	require.Nil(t, res.Site.RetentionDays)
	require.Nil(t, res.Site.ExpiresAt)
	e.svc.Wait()

	_, err = e.create(t, e.user, "", "9999d", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, retention.ErrInvalid)
	_, err = e.create(t, e.user, "Bad Slug", "", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, slug.ErrInvalid)
	_, err = e.create(t, e.user, "admin", "", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, slug.ErrReserved)
}

func TestRedeployFlipsPointerAndSupersedes(t *testing.T) {
	e := newEnv(t, 4)
	first, err := e.create(t, e.user, "re", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	ctx := context.Background()
	site, _ := e.st.Sites().GetBySlug(ctx, "re")

	later := e.now.Add(48 * time.Hour)
	e.svc.Now = func() time.Time { return later }
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	e.svc.Wait()

	site, _ = e.st.Sites().GetBySlug(ctx, "re")
	require.Equal(t, second.Deploy.ID, *site.CurrentDeployID)
	require.True(t, site.ExpiresAt.Equal(later.Add(30*24*time.Hour)), "clock resets under the same policy")
	old, _ := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.Equal(t, store.DeploySuperseded, old.Status)
	require.NotNil(t, old.SupersededAt)
	require.Nil(t, old.PurgedAt, "objects stay until the reaper's grace period")

	other := auth.Principal{UserID: "someone-else", Kind: auth.KindSession}
	body, n = zipBody(t, zfile{name: "index.html", body: "v3"})
	_, err = e.svc.Redeploy(ctx, site, Request{Principal: other, Body: body, ContentLength: n})
	require.ErrorIs(t, err, ErrForbidden)
	body, n = zipBody(t, zfile{name: "index.html", body: "v3"})
	_, err = e.svc.Redeploy(ctx, site, Request{Principal: e.admin, Body: body, ContentLength: n})
	require.NoError(t, err, "admins may redeploy anything")
	e.svc.Wait()
}

// TestRedeployRefusesADeletedSite pins the pre-flight that closes the other half of the purge race.
// The caller hands in a site row it read a moment ago, and the site host resolves through a five
// second slug cache, so a site deleted inside that window would otherwise be accepted: the redeploy
// would answer 202, write objects under a prefix the reaper is already clearing, and leave them with
// no row to claim them by. The row is re-read here rather than trusted.
func TestRedeployRefusesADeletedSite(t *testing.T) {
	e := newEnv(t, 4)
	first, err := e.create(t, e.user, "doomed", "", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	ctx := context.Background()
	// stale is the copy a caller holds; it says nothing about the delete that lands next.
	stale, err := e.st.Sites().GetBySlug(ctx, "doomed")
	require.NoError(t, err)
	require.Nil(t, stale.DeletedAt)
	require.NoError(t, e.st.Sites().SoftDelete(ctx, stale.ID, store.ReasonDeleted, e.now))

	keys := func() []string {
		var out []string
		require.NoError(t, e.blob.List(ctx, SitePrefix(stale.ID), func(i blob.Info) error {
			out = append(out, i.Key)
			return nil
		}))
		sort.Strings(out)
		return out
	}
	before := keys()
	require.NotEmpty(t, before, "the live deploy's objects are still there")

	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	_, err = e.svc.Redeploy(ctx, stale, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.ErrorIs(t, err, ErrSiteDeleted)
	require.ErrorIs(t, err, store.ErrNotFound, "the slug resolves to nothing now, so the API answers 404")
	e.svc.Wait()

	deps, err := e.st.Deploys().ListBySite(ctx, stale.ID)
	require.NoError(t, err)
	require.Len(t, deps, 1, "the rejected redeploy left no row behind")
	require.Equal(t, first.Deploy.ID, deps[0].ID)
	require.Equal(t, before, keys(), "and wrote no object")

	// A row the reaper has already hard-deleted is the same answer, not a 500.
	require.NoError(t, e.st.Deploys().DeleteBySite(ctx, stale.ID))
	require.NoError(t, e.st.Sites().HardDelete(ctx, stale.ID))
	body, n = zipBody(t, zfile{name: "index.html", body: "v3"})
	_, err = e.svc.Redeploy(ctx, stale, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.ErrorIs(t, err, ErrSiteDeleted)
}

func TestConflictsAndLimits(t *testing.T) {
	e := newEnv(t, 4)
	_, err := e.create(t, e.user, "taken", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	e.svc.Wait()
	_, err = e.create(t, e.user, "taken", "", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, ErrSlugTaken)

	_, err = e.create(t, e.user, "second", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	e.svc.Wait()
	_, err = e.create(t, e.user, "third", "", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, ErrSiteLimit, "MaxSitesPerUser is 2")
	_, err = e.create(t, e.admin, "admin-third", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err, "admins are exempt")
	e.svc.Wait()

	big := bytes.NewReader(make([]byte, 2<<20))
	_, err = e.svc.Create(context.Background(), Request{Principal: e.admin, Slug: "big", Body: big, ContentLength: 2 << 20})
	require.ErrorIs(t, err, ErrTooLarge)
	_, err = e.svc.Create(context.Background(), Request{Principal: e.admin, Slug: "big2", Body: bytes.NewReader(make([]byte, 2<<20)), ContentLength: -1})
	require.ErrorIs(t, err, ErrTooLarge, "unknown length is caught while spooling")

	_, err = e.create(t, e.admin, "bad", "", zfile{name: "../x", body: "x"})
	var ve *ValidationError
	require.ErrorAs(t, err, &ve)
	_, err = e.st.Sites().GetBySlug(context.Background(), "bad")
	require.ErrorIs(t, err, store.ErrNotFound, "no row left behind by a 422")
}

func TestPendingAndBusy(t *testing.T) {
	e := newEnv(t, 1)
	e.blob.hold = make(chan struct{})
	res, err := e.create(t, e.admin, "slow", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)

	_, err = e.create(t, e.admin, "other", "", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, ErrBusy, "MaxConcurrent is 1")

	e.svc.MaxConcurrent = 2 // not re-Init'ed on purpose; the semaphore keeps size 1, so widen it by hand:
	e.svc.sem = make(chan struct{}, 2)
	e.svc.sem <- struct{}{}
	site, _ := e.st.Sites().Get(context.Background(), res.Site.ID)
	body, n := zipBody(t, zfile{name: "index.html", body: "y"})
	_, err = e.svc.Redeploy(context.Background(), site, Request{Principal: e.admin, Body: body, ContentLength: n})
	require.ErrorIs(t, err, ErrPending)

	close(e.blob.hold)
	e.svc.Wait()
	d, _ := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.Equal(t, store.DeployLive, d.Status)
}

// The directory pre-check runs on the spooled file, so an archive past the record ceiling is refused
// before zip.NewReader is given it and no row is written.
func TestCreateRejectsAnOversizedDirectoryBeforeReadingTheZip(t *testing.T) {
	e := newEnv(t, 1)
	_, err := e.create(t, e.admin, "big", "", manyFiles(directoryRecordBudget(lim.MaxFiles)+50)...)
	var ve *ValidationError
	require.ErrorAs(t, err, &ve, "expected a ValidationError so the API answers 422")
	require.Contains(t, ve.Msg, "declares 450 records")
	_, err = e.st.Sites().GetBySlug(context.Background(), "big")
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestUploadFailureCleansUp(t *testing.T) {
	e := newEnv(t, 4)
	e.blob.fail = errors.New("bucket on fire")
	res, err := e.create(t, e.admin, "boom", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	e.svc.Wait()
	ctx := context.Background()
	d, _ := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.Equal(t, store.DeployFailed, d.Status)
	require.Contains(t, d.Error, "bucket on fire")
	require.NotNil(t, d.FinishedAt)
	site, err := e.st.Sites().Get(ctx, res.Site.ID)
	require.NoError(t, err)
	require.Equal(t, store.ReasonFailedFirstDeploy, site.DeletedReason)
	_, err = e.st.Sites().GetBySlug(ctx, "boom")
	require.ErrorIs(t, err, store.ErrNotFound, "slug is free again")
}

func TestDeleteDuringDeployFailsTheDeploy(t *testing.T) {
	e := newEnv(t, 4)
	e.blob.hold = make(chan struct{})
	res, err := e.create(t, e.admin, "race", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	require.NoError(t, e.st.Sites().SoftDelete(context.Background(), res.Site.ID, store.ReasonDeleted, e.now))
	close(e.blob.hold)
	e.svc.Wait()
	d, _ := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.Equal(t, store.DeployFailed, d.Status)
	require.Contains(t, d.Error, "deleted")
}

// A pending deploy whose lease lapses is the reaper's to fail. If this process wakes up afterwards it
// must not repoint the site at a deploy whose objects are already being removed.
func TestFlipSkippedWhenTheDeployLostItsLease(t *testing.T) {
	e := newEnv(t, 4)
	e.blob.hold = make(chan struct{})
	res, err := e.create(t, e.admin, "lapsed", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)

	ctx := context.Background()
	d, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	finished := e.now
	d.Status = store.DeployFailed
	d.Error = "lease lapsed"
	d.FinishedAt = &finished
	d.LeaseUntil = nil
	require.NoError(t, e.st.Deploys().Update(ctx, d))

	close(e.blob.hold)
	e.svc.Wait()

	site, err := e.st.Sites().Get(ctx, res.Site.ID)
	require.NoError(t, err)
	require.Nil(t, site.CurrentDeployID, "a deploy that lost its lease never becomes visible")
	d, err = e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, d.Status)
}

// Cleanup after a failed redeploy stays inside that deploy's own prefix: the live deploy keeps both
// its objects and the site pointer.
func TestFailedRedeployLeavesTheLiveDeployAlone(t *testing.T) {
	e := newEnv(t, 4)
	first, err := e.create(t, e.admin, "keep", "", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	ctx := context.Background()
	site, err := e.st.Sites().GetBySlug(ctx, "keep")
	require.NoError(t, err)

	e.blob.fail = errors.New("bucket on fire")
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.admin, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	e.svc.Wait()

	site, err = e.st.Sites().GetBySlug(ctx, "keep")
	require.NoError(t, err, "a failed redeploy never deletes the site")
	require.Equal(t, first.Deploy.ID, *site.CurrentDeployID)
	_, err = e.blob.Head(ctx, ObjectKey(site.ID, first.Deploy.ID, "index.html"))
	require.NoError(t, err, "cleanup stays inside the failed deploy's prefix")
	_, err = e.blob.Head(ctx, ManifestKey(site.ID, first.Deploy.ID))
	require.NoError(t, err)

	live, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, live.Status)
	failed, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, failed.Status)
	require.Nil(t, failed.LeaseUntil)
}

// A flip that commits and then reports an error leaves a live deploy behind a failing run. The
// cleanup path re-reads the row before it touches anything, so the site keeps both its pointer and
// the objects that pointer names.
func TestFailureLeavesADeployThatWentLiveAlone(t *testing.T) {
	e := newEnv(t, 4)
	first, err := e.create(t, e.admin, "acked", "", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	ctx := context.Background()
	site, err := e.st.Sites().GetBySlug(ctx, "acked")
	require.NoError(t, err)

	e.svc.Store = &lostAck{Store: e.st, err: errors.New("commit ack lost")}
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.admin, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	e.svc.Wait()

	d, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, d.Status, "the flip did commit, so the row is not the run's to overwrite")
	site, err = e.st.Sites().GetBySlug(ctx, "acked")
	require.NoError(t, err)
	require.Equal(t, second.Deploy.ID, *site.CurrentDeployID)
	_, err = e.blob.Head(ctx, ObjectKey(site.ID, second.Deploy.ID, "index.html"))
	require.NoError(t, err, "the objects the site points at are never cleaned up")
	_, err = e.blob.Head(ctx, ManifestKey(site.ID, second.Deploy.ID))
	require.NoError(t, err)

	superseded, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeploySuperseded, superseded.Status)
}

// A run whose renewals keep failing has lost its lease, and a lapsed lease is the janitor's to claim.
// The run must stop and fail rather than upload on and flip the site onto a deploy it no longer owns.
func TestRunAbandonsWhenItCannotRenewItsLease(t *testing.T) {
	e := newEnv(t, 4)
	ls := &leaseStore{Store: e.st, fail: errors.New("db unreachable")}
	e.svc.Store = ls
	e.svc.LeaseTTL = 40 * time.Millisecond // four renewal intervals of 10ms
	e.blob.hold = make(chan struct{})

	res, err := e.create(t, e.admin, "abandoned", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return ls.renews.Load() >= 4 }, 5*time.Second, 2*time.Millisecond,
		"the heartbeat keeps trying until the failures span a whole lease")
	close(e.blob.hold)
	e.svc.Wait()

	ctx := context.Background()
	d, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, d.Status)
	require.Contains(t, d.Error, "lease expired", "the recorded cause is the lease, not what the upload happened to report")
	require.Nil(t, d.LeaseUntil)

	site, err := e.st.Sites().Get(ctx, res.Site.ID)
	require.NoError(t, err)
	require.Nil(t, site.CurrentDeployID, "a run that lost its lease never flips the site")
	require.Equal(t, store.ReasonFailedFirstDeploy, site.DeletedReason)
}

// The lease is what tells the janitor this deploy is still somebody's work, so an upload that outlives
// a renewal interval has to renew it. The clock here is fixed, so every renewal writes the same
// lease_until: counting the calls is the only way to tell a live heartbeat from a dead one.
func TestHeartbeatRenewsTheLeaseWhileTheUploadRuns(t *testing.T) {
	e := newEnv(t, 4)
	ls := &leaseStore{Store: e.st}
	e.svc.Store = ls
	e.svc.LeaseTTL = 40 * time.Millisecond // renewals every 10ms
	e.blob.hold = make(chan struct{})

	res, err := e.create(t, e.admin, "long", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return ls.renews.Load() >= 1 }, 5*time.Second, 2*time.Millisecond,
		"a deploy still uploading past a renewal interval must renew its lease")
	close(e.blob.hold)
	e.svc.Wait()

	d, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, d.Status)
	require.Nil(t, d.LeaseUntil, "the lease is dropped once the deploy has landed")
}

// A deploy that fails after some of its entries are already in the store leaves objects nothing will
// ever serve. The failure path removes them, so the prefix is empty when the run is over.
func TestFailedDeployRemovesTheObjectsItAlreadyUploaded(t *testing.T) {
	e := newEnv(t, 4)
	// Only the manifest write fails, so every entry lands first: this is the failure that leaves the
	// most behind, and the one a cleanup has to actually do something about.
	e.blob.fail = errors.New("bucket on fire")
	e.blob.failSuffix = "manifest.json"

	res, err := e.create(t, e.admin, "halfway", "", zfile{name: "index.html", body: "x"}, zfile{name: "a.txt", body: "y"})
	require.NoError(t, err)
	e.svc.Wait()

	ctx := context.Background()
	d, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, d.Status)
	require.Contains(t, d.Error, "write manifest", "the entries themselves were uploaded")

	_, err = e.blob.Head(ctx, ObjectKey(res.Site.ID, res.Deploy.ID, "index.html"))
	require.ErrorIs(t, err, blob.ErrNotFound, "an object no manifest describes is not left behind")
	var n int
	require.NoError(t, e.blob.List(ctx, DeployPrefix(res.Site.ID, res.Deploy.ID), func(blob.Info) error { n++; return nil }))
	require.Equal(t, 0, n, "the failed deploy's prefix is empty")
}

// A cleanup only ever runs on a deploy this replica still owns, and the row is what says so. When the
// row cannot be read the ownership is a guess, and the one shape that puts a live deploy on this path
// is a commit whose acknowledgement was lost, so guessing wrong empties the prefix a site is serving.
// Nothing is touched: the row keeps its lease, the janitor claims it once that lapses, and its purge
// pass removes the objects.
func TestFailureTouchesNothingWhenTheDeployRowCannotBeRead(t *testing.T) {
	e := newEnv(t, 4)
	// Only the manifest write fails, so every entry is in the store when the failure path starts.
	e.blob.fail = errors.New("bucket on fire")
	e.blob.failSuffix = "manifest.json"
	unreadable := &unreadableDeploys{Store: e.st, err: errors.New("store unreachable")}
	e.svc.Store = unreadable

	res, err := e.create(t, e.admin, "unreadable", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	unreadable.on.Store(true)
	e.svc.Wait()

	ctx := context.Background()
	_, err = e.blob.Head(ctx, ObjectKey(res.Site.ID, res.Deploy.ID, "index.html"))
	require.NoError(t, err, "objects are not deleted on a guess about who owns them")

	d, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployPending, d.Status, "the row is left exactly as the janitor expects to find it")
	require.NotNil(t, d.LeaseUntil, "the lease is what the janitor waits out")

	site, err := e.st.Sites().GetBySlug(ctx, "unreadable")
	require.NoError(t, err, "the site is not soft-deleted either; failAbandoned does that when it claims the deploy")
	require.Nil(t, site.DeletedAt)
}

// The janitor gets to a deploy whose lease lapsed first, and its row then carries the cause and, once
// the purge pass has run, a purged_at. Rewriting them would replace the explanation with this run's
// and queue the objects for a second purge, so a row that is already failed is left alone.
func TestFailureLeavesAnAlreadyFailedDeployRowAlone(t *testing.T) {
	e := newEnv(t, 4)
	res, err := e.create(t, e.admin, "claimed", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	e.svc.Wait()

	ctx := context.Background()
	purged := e.now.Add(-time.Minute)
	first := &store.Deploy{ID: res.Deploy.ID, SiteID: res.Site.ID, Status: store.DeployFailed,
		Error: "deploy: lease expired while the deploy was running", FinishedAt: &purged, PurgedAt: &purged}
	claimed := &janitorFirst{Store: e.st, row: first}
	e.svc.Store = claimed

	e.svc.fail(ctx, res.Site.ID, res.Deploy.ID, false, errors.New("upload: bucket on fire"))
	require.Equal(t, int32(0), claimed.updates.Load(), "the janitor's row is not rewritten")

	// The object cleanup still runs: a purge that never got to this prefix is the case that needs it.
	var n int
	require.NoError(t, e.blob.List(ctx, DeployPrefix(res.Site.ID, res.Deploy.ID), func(blob.Info) error { n++; return nil }))
	require.Equal(t, 0, n)
}

// A deploy still uploading at shutdown is cancelled and recorded as failed, its site soft-deleted when
// it was the first deploy, and its objects removed. Nothing is left for the janitor to discover later.
//
// The hold is on the manifest rather than on every Put, so both entries reach the store before the
// run stalls: a deploy that never wrote an object would satisfy the empty-prefix assertion below
// without cleaning anything up.
func TestShutdownCancelsRunningDeploys(t *testing.T) {
	e := newEnv(t, 4)
	e.blob.hold = make(chan struct{})
	e.blob.holdSuffix = "manifest.json"
	res, err := e.create(t, e.user, "slow", "", zfile{name: "index.html", body: "x"}, zfile{name: "a.txt", body: "y"})
	require.NoError(t, err)
	uploaded := func() int {
		n := 0
		require.NoError(t, e.blob.List(context.Background(), DeployPrefix(res.Site.ID, res.Deploy.ID), func(blob.Info) error { n++; return nil }))
		return n
	}
	require.Eventually(t, func() bool { return uploaded() == 2 }, 5*time.Second, 2*time.Millisecond,
		"the entries land before the manifest, which is what the hold stops")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	e.svc.Shutdown(ctx)
	require.Less(t, time.Since(start), 5*time.Second, "Shutdown returns once the runs are cancelled")

	d, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, d.Status)
	require.Contains(t, d.Error, "shutting down")
	_, err = e.st.Sites().GetBySlug(context.Background(), "slow")
	require.ErrorIs(t, err, store.ErrNotFound, "a failed first deploy frees its slug")
	require.Zero(t, uploaded(), "the objects a cancelled deploy had already uploaded are removed")
	close(e.blob.hold)
}

func TestShutdownWaitsForDeploysThatFinishInTime(t *testing.T) {
	e := newEnv(t, 4)
	res, err := e.create(t, e.user, "quick", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e.svc.Shutdown(ctx)
	d, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, d.Status)
}

// drainingNow reads the service's admission state under the mutex that guards it. The test file can
// reach the field, but not without the lock the race detector expects.
func drainingNow(s *Service) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.draining
}

// A deploy that arrives while a drain is completing is refused rather than admitted. This is the
// concurrency rule the drain rests on: Shutdown waits on the WaitGroup while the listeners are still
// draining, so an upload request can still reach Create, and sync.WaitGroup panics when an Add takes
// the counter off zero as a Wait is releasing its waiters. Admission and registration happen together
// under the mutex Shutdown closes admission with, so the Add cannot happen at all once the drain has
// begun. Nothing here depends on hitting that window: the refusal is a state, not a race.
func TestCreateIsRefusedWhileTheDrainIsCompleting(t *testing.T) {
	e := newEnv(t, 4)
	e.blob.hold = make(chan struct{})
	res, err := e.create(t, e.user, "admitted", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)

	// A drain with a budget it will not need: it closes admission, then waits for the run above.
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		e.svc.Shutdown(ctx)
	}()
	require.Eventually(t, func() bool { return drainingNow(e.svc) }, 5*time.Second, time.Millisecond,
		"Shutdown must close admission before it waits, or the wait it does can be raced by a registration")

	_, err = e.create(t, e.user, "refused", "", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, ErrDraining, "a deploy registering while the drain completes must be refused")
	_, err = e.st.Sites().GetBySlug(context.Background(), "refused")
	require.ErrorIs(t, err, store.ErrNotFound, "and it leaves no row behind")

	close(e.blob.hold)
	select {
	case <-drained:
	case <-time.After(10 * time.Second):
		t.Fatal("Shutdown did not return once the run it was waiting for had finished")
	}
	d, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, d.Status, "the deploy admitted before the drain still finished")
}

// Once the drain is over the refusal stands for the rest of the process's life, on both entry points.
// A replica that has drained must not start work its own Wait has already returned from.
func TestCreateAndRedeployAreRefusedOnceTheDrainIsOver(t *testing.T) {
	e := newEnv(t, 4)
	_, err := e.create(t, e.user, "existing", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)
	e.svc.Wait()
	ctx := context.Background()
	site, err := e.st.Sites().GetBySlug(ctx, "existing")
	require.NoError(t, err)

	e.svc.Shutdown(ctx) // nothing is in flight, so this returns as soon as it has closed admission

	_, err = e.create(t, e.user, "late", "", zfile{name: "index.html", body: "x"})
	require.ErrorIs(t, err, ErrDraining)
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	_, err = e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.ErrorIs(t, err, ErrDraining)
	deps, err := e.st.Deploys().ListBySite(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, deps, 1, "a refused deploy writes no row")
}

// A run admitted before the drain began can still reach track after the sweep has cancelled the runs
// it found, because admit registers the run and the goroutine that registers its cancel starts a
// moment later. track cancels it there, so it gives up on its first blocking call instead of
// uploading into a process that is leaving.
//
// One run is held in flight for the whole of Shutdown. With nothing in flight the WaitGroup is
// already at zero when Shutdown reaches its select, both of its cases are then ready, and Go picks
// between them uniformly: the clean path returns without setting the cancelled flag and this test
// fails for no reason. The hold keeps the WaitGroup off zero, so the expired budget is the only case
// that can be ready and the sweep is reached by construction rather than by timing.
func TestTrackCancelsARunThatRegistersAfterTheSweep(t *testing.T) {
	e := newEnv(t, 4)
	e.blob.hold = make(chan struct{})
	defer close(e.blob.hold)
	held, err := e.create(t, e.user, "held", "", zfile{name: "index.html", body: "x"})
	require.NoError(t, err)

	expired, cancel := context.WithCancel(context.Background())
	cancel()
	e.svc.Shutdown(expired)

	// The held run was cancelled and recorded as failed, which is what proves the sweep ran rather
	// than the clean path: only the sweep cancels a run, and only a cancelled run fails this way.
	d, err := e.st.Deploys().Get(context.Background(), held.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployFailed, d.Status)
	require.Contains(t, d.Error, "shutting down")

	runCtx, runCancel := context.WithCancel(context.Background())
	defer runCancel()
	e.svc.track("01LATE", runCancel)
	require.ErrorIs(t, runCtx.Err(), context.Canceled, "a run registering after the sweep must be cancelled as it registers")
	e.svc.untrack("01LATE")
}
