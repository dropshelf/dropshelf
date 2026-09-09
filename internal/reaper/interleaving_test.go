package reaper

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob/fs"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
)

// pgEnv is one janitor and one deploy service over one live Postgres schema and one object store,
// which is what finding F1 needs: the two writers whose interleaving it is about are a reaper
// replica and a deploy run, and posing either of them in the store would demonstrate something
// weaker than the two of them meeting.
type pgEnv struct {
	st   store.Store
	held *lifecycletest.HeldBlob
	svc  *deploy.Service
	r    *Reaper
	user auth.Principal
	now  time.Time
}

func newPGEnv(t *testing.T) *pgEnv {
	db := lifecycletest.Postgres(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 5, 10, 0, 0, 0, time.UTC)
	objects, err := fs.New(t.TempDir())
	require.NoError(t, err)
	held := lifecycletest.NewHeldBlob(objects)
	u := &store.User{ID: "01USER", Email: "u@example.com", Name: "U", CreatedAt: now, LastLoginAt: now}
	require.NoError(t, db.Users().Create(ctx, u))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	svc := &deploy.Service{Store: db, Blob: held,
		Uploader:  &deploy.Uploader{Blob: held, Concurrency: 2, SpoolDir: t.TempDir()},
		Limits:    deploy.Limits{MaxFiles: 100, MaxFileBytes: 1 << 20, MaxTotalBytes: 4 << 20},
		Retention: retention.Rules{Default: 7, MaxCustom: 365, AllowPinned: true},
		Slugs:     slug.NewChecker(nil), MaxSitesPerUser: 10, MaxZipBytes: 1 << 20, MaxConcurrent: 2,
		LeaseTTL: 2 * time.Minute, SpoolDir: t.TempDir(),
		Now: func() time.Time { return now }, Log: log}
	svc.Init()

	// The janitor's clock is an hour ahead of the deploy's, which is the finding's precondition: the
	// deploy's lease looks lapsed to this replica while the run that owns it is still going. Clock
	// skew past three quarters of the lease TTL does this, and so does a resumed process.
	r := &Reaper{Store: db, Blob: held, Interval: time.Minute, GracePeriod: time.Minute,
		PurgeGrace: time.Minute, LeaseTTL: 5 * time.Minute, Batch: 10,
		Now: func() time.Time { return now.Add(time.Hour) }, Log: log}

	return &pgEnv{st: db, held: held, svc: svc, r: r,
		user: auth.Principal{UserID: u.ID, Email: u.Email, Kind: auth.KindSession}, now: now}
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

// TestTheJanitorNeverFailsADeployThatIsGoingLive is finding F1, the Critical both review seats
// reached independently and neither reached from a test. It needs Postgres, and the comment the
// defect lives under says why: failAbandoned rests on the store opening its transactions BEGIN
// IMMEDIATE, which is SQLite's guarantee alone. internal/store/postgres opens READ COMMITTED, and
// the janitor's re-read takes no row lock there, so the claimed copy of the row it writes back can
// be stale by the time it writes it.
//
// The interleaving, driven rather than posed. A deploy is parked between its pending row and its
// flip, where a real one spends its time. The janitor claims its lapsed lease, opens its
// transaction, and re-reads the deploy: still pending. Inside that read-write gap the deploy is
// released, and its flip makes the deploy live, writes the site pointer and commits. The janitor
// then writes its whole claimed row back, and the statement re-evaluates only WHERE id, so failed
// lands on top of live. The purge pass in the same tick claims the deploy, because a failed deploy
// with purged_at null is exactly what it is for, and empties the prefix the live site is serving
// from.
func TestTheJanitorNeverFailsADeployThatIsGoingLive(t *testing.T) {
	e := newPGEnv(t)
	ctx := context.Background()

	body, n := zipOf(t, map[string]string{"index.html": "<h1>served</h1>"})
	release := e.held.Hold("")
	res, err := e.svc.Create(ctx, deploy.Request{Principal: e.user, Slug: "served", Retention: "30d",
		Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	// The run has to be inside its upload before the janitor claims it, so that this is a deploy in
	// flight racing the janitor rather than one that had not begun.
	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	require.NoError(t, e.held.Arrived(actx), "the deploy has to park inside its upload")
	pending, err := e.st.Sites().Get(ctx, res.Site.ID)
	require.NoError(t, err)
	require.Nil(t, pending.CurrentDeployID, "nothing is serving yet: the deploy is still uploading")

	// What the site looked like the moment before the janitor's write, captured on the janitor's
	// goroutine and asserted below.
	var flipped *store.Deploy
	var serving *store.Site
	var hasManifest, hasIndex bool
	e.r.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{InTx: true, AfterDeployGet: lifecycletest.Once(func() {
		release()
		e.svc.Wait()
		flipped, _ = e.st.Deploys().Get(ctx, res.Deploy.ID)
		serving, _ = e.st.Sites().Get(ctx, res.Site.ID)
		_, merr := e.held.Head(ctx, deploy.ManifestKey(res.Site.ID, res.Deploy.ID))
		_, ierr := e.held.Head(ctx, deploy.ObjectKey(res.Site.ID, res.Deploy.ID, "index.html"))
		hasManifest, hasIndex = merr == nil, ierr == nil
	})})

	require.NoError(t, e.r.RunOnce(ctx))

	// The interleaving happened. On *testing.T, so that a test which stopped reproducing because its
	// hook stopped firing fails here rather than announcing a fix.
	require.True(t, e.held.Held(), "the deploy has to have parked between its pending row and its flip")
	require.NotNil(t, flipped)
	require.Equal(t, store.DeployLive, flipped.Status, "the flip committed inside the janitor's read-write gap")
	require.NotNil(t, serving)
	require.NotNil(t, serving.CurrentDeployID)
	require.Equal(t, res.Deploy.ID, *serving.CurrentDeployID, "and the site was pointed at it")
	require.True(t, hasManifest, "the site answered for its files: the manifest was there")
	require.True(t, hasIndex, "and so was index.html")

	// The site row is untouched, which is what makes the rest a loss rather than a tidy failure: a
	// nonempty pointer stops the site being deleted and does nothing about the deploy behind it.
	after, err := e.st.Sites().Get(ctx, res.Site.ID)
	require.NoError(t, err)
	require.Nil(t, after.DeletedAt, "the site is live")
	require.NotNil(t, after.CurrentDeployID)
	require.Equal(t, res.Deploy.ID, *after.CurrentDeployID, "and still points at this deploy")

	lifecycletest.KnownFailing(t, "F1", "the janitor marks a live deploy failed and then purges the objects the site is serving",
		func(k *lifecycletest.Known) {
			got, err := e.st.Deploys().Get(ctx, res.Deploy.ID)
			require.NoError(k, err)
			_, merr := e.held.Head(ctx, deploy.ManifestKey(res.Site.ID, res.Deploy.ID))
			_, ierr := e.held.Head(ctx, deploy.ObjectKey(res.Site.ID, res.Deploy.ID, "index.html"))

			assert.Equal(k, store.DeployLive, got.Status, "the janitor wrote failed over a deploy that had gone live")
			assert.Empty(k, got.Error)
			assert.Nil(k, got.PurgedAt, "and the purge pass in the same tick claimed it")
			assert.NoError(k, merr, "the manifest of the deploy the live site points at is gone, so every request is a 503")
			assert.NoError(k, ierr, "and so is index.html")
		})
}
