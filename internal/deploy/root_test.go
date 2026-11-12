package deploy

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The publish check of design 2026-11-11 section 6.6: a draft goes live only if the published
// version under it is still the live one.

// on makes a version of drop built on base and waits for it to finish. draft false asks it to go
// live.
func (e *env) on(t *testing.T, drop *store.Drop, base string, draft bool, files ...zfile) *store.Deploy {
	t.Helper()
	body, n := zipBody(t, files...)
	res, err := e.svc.Redeploy(context.Background(), drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n,
		Source: "api", Draft: draft, Base: base})
	require.NoError(t, err)
	e.svc.Wait()
	d, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	return d
}

// liveDrop makes a drop whose first version is live with files, and answers the drop and that version.
func (e *env) liveDrop(t *testing.T, slug string, files ...zfile) (*store.Drop, *store.Deploy) {
	t.Helper()
	res, err := e.create(t, e.user, slug, "", files...)
	require.NoError(t, err)
	e.svc.Wait()
	drop, err := e.st.Drops().Get(context.Background(), res.Drop.ID)
	require.NoError(t, err)
	v1, err := e.st.Deploys().Get(context.Background(), res.Deploy.ID)
	require.NoError(t, err)
	return drop, v1
}

func (e *env) publishErr(t *testing.T, drop *store.Drop, id string, force bool) error {
	t.Helper()
	cur, err := e.st.Drops().Get(context.Background(), drop.ID)
	require.NoError(t, err)
	return e.svc.Publish(context.Background(), e.user, cur, id, force)
}

var site = []zfile{{name: "index.html", body: "page"}, {name: "data.js", body: "d1"}, {name: "old.css", body: "o"}, {name: "chart.js", body: "c1"}}

func TestADraftPublishesWhenItsRootIsLive(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "rootlive", site...)
	d := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "page 2"})
	require.NoError(t, e.publishErr(t, drop, d.ID, false))
}

func TestADraftIsRefusedWhenSomethingWasPublishedSince(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "moved", site...)
	mine := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "page"}, zfile{name: "data.js", body: "d1"},
		zfile{name: "old.css", body: "o"}, zfile{name: "chart.js", body: "c2"})
	theirs := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "page"}, zfile{name: "data.js", body: "d2"},
		zfile{name: "new.css", body: "n"}, zfile{name: "chart.js", body: "c1"})
	require.NoError(t, e.publishErr(t, drop, theirs.ID, false))

	err := e.publishErr(t, drop, mine.ID, false)
	require.ErrorIs(t, err, ErrLiveMoved)
	var lm *LiveMovedError
	require.ErrorAs(t, err, &lm)
	require.Equal(t, theirs.ID, lm.Live.ID)
	require.Equal(t, v1.ID, lm.RootID)
	require.Equal(t, []Change{{"data.js", "modified"}, {"new.css", "added"}, {"old.css", "removed"}}, lm.Changed)
	require.Equal(t, []string{"chart.js"}, lm.Yours)
	require.False(t, lm.RootGone)
	cur, _ := e.st.Drops().Get(context.Background(), drop.ID)
	require.Equal(t, theirs.ID, *cur.CurrentDeployID, "nothing was written")
}

func TestADraftPassesWhenLiveHoldsTheSameFilesAsItsRoot(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "same", site...)
	mine := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "mine"})
	again := e.on(t, drop, v1.ID, true, site...)
	require.NoError(t, e.publishErr(t, drop, again.ID, false))
	require.NoError(t, e.publishErr(t, drop, mine.ID, false), "a change of nothing does not hold a draft back")
}

func TestRootGoneIsReportedWhenTheRootIsPruned(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "gone", site...)
	mine := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "mine"})
	theirs := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "theirs"})
	require.NoError(t, e.publishErr(t, drop, theirs.ID, false))
	require.NoError(t, DeleteDeployObjects(context.Background(), e.blob, drop.ID, v1.ID))

	var lm *LiveMovedError
	require.ErrorAs(t, e.publishErr(t, drop, mine.ID, false), &lm)
	require.True(t, lm.RootGone)
	require.Empty(t, lm.Changed)
	require.Empty(t, lm.Yours)
}

func TestForcePublishesAnyway(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "force", site...)
	mine := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "mine"})
	theirs := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "theirs"})
	require.NoError(t, e.publishErr(t, drop, theirs.ID, false))
	require.NoError(t, e.publishErr(t, drop, mine.ID, true))
	cur, _ := e.st.Drops().Get(context.Background(), drop.ID)
	require.Equal(t, mine.ID, *cur.CurrentDeployID)
}

func TestAVersionThatWasLiveAlwaysPublishes(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "rollback", site...)
	v2 := e.on(t, drop, v1.ID, false, zfile{name: "index.html", body: "two"})
	require.Equal(t, store.DeployLive, v2.Status)
	require.NoError(t, e.publishErr(t, drop, v1.ID, false), "a rollback needs no flag")
}

func TestAfterARollbackADraftOnTheRolledBackVersionIsRefused(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "rolledback", site...)
	v2 := e.on(t, drop, v1.ID, false, zfile{name: "index.html", body: "two"})
	mine := e.on(t, drop, v2.ID, true, zfile{name: "index.html", body: "three"})
	require.NoError(t, e.publishErr(t, drop, v1.ID, false))
	require.ErrorIs(t, e.publishErr(t, drop, mine.ID, false), ErrLiveMoved)
}

func TestADraftOnADraftPublishesOnceTheFirstIsLive(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "chain", site...)
	d1 := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "one"})
	d2 := e.on(t, drop, d1.ID, true, zfile{name: "index.html", body: "two"})
	require.NoError(t, e.publishErr(t, drop, d1.ID, false))
	require.NoError(t, e.publishErr(t, drop, d2.ID, false))
}

func TestAFirstDraftPublishesOnADropWithNoLiveVersion(t *testing.T) {
	e := newEnv(t, 4)
	res, err := e.draft(t, e.user, "firstdraft", zfile{name: "index.html", body: "a"})
	require.NoError(t, err)
	e.svc.Wait()
	require.NoError(t, e.publishErr(t, res.Drop, res.Deploy.ID, false))
}

func TestAPublishingUploadIsKeptAsADraftWhenLiveMoved(t *testing.T) {
	e := newEnv(t, 4)
	drop, v1 := e.liveDrop(t, "held", site...)
	theirs := e.on(t, drop, v1.ID, false, zfile{name: "index.html", body: "theirs"})
	require.Equal(t, store.DeployLive, theirs.Status)
	mine := e.on(t, drop, v1.ID, false, zfile{name: "index.html", body: "mine"})
	require.Equal(t, store.DeployReady, mine.Status, "kept as a draft, not failed")
	require.NotNil(t, mine.HeldBy)
	require.Equal(t, theirs.ID, *mine.HeldBy)
	_, err := e.blob.Head(context.Background(), ManifestKey(drop.ID, mine.ID))
	require.NoError(t, err, "its files are kept")
	cur, _ := e.st.Drops().Get(context.Background(), drop.ID)
	require.Equal(t, theirs.ID, *cur.CurrentDeployID)
}

// TestTwoPublishesOfSiblingDraftsLetOneThrough parks one publish after its first deploy list while
// the other publishes and commits: the parked one must then be refused, because what it was started
// from is no longer live (design 2026-11-11 section 6.6).
func TestTwoPublishesOfSiblingDraftsLetOneThrough(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	drop, v1 := e.liveDrop(t, "race", site...)
	a := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "a"})
	b := e.on(t, drop, v1.ID, true, zfile{name: "index.html", body: "b"})

	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var otherErr, orderErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		cur, _ := e.st.Drops().Get(context.Background(), drop.ID)
		otherErr = other.Publish(context.Background(), e.admin, cur, b.ID, false)
	}()
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListByDrop: func() {
			if lists.Add(1) == 1 {
				gap.Reach()
			}
		},
	})
	cur, _ := e.st.Drops().Get(context.Background(), drop.ID)
	heldErr := e.svc.Publish(context.Background(), e.user, cur, a.ID, false)
	<-done
	require.NoError(t, orderErr)
	require.True(t, gap.Interleaved(), "the two publishes have to have overlapped")
	require.NoError(t, otherErr)
	require.True(t, errors.Is(heldErr, ErrLiveMoved) || errors.Is(heldErr, ErrMoved), "the parked publish is refused: %v", heldErr)
	got, _ := e.st.Drops().Get(context.Background(), drop.ID)
	require.Equal(t, b.ID, *got.CurrentDeployID)
}
