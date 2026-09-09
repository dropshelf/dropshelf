package deploy

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// This file holds the branch-final review's findings F1b, F3b, F4b and F5b, one test each. They are
// reproductions and not fixes: each drives the interleaving the finding describes and asserts the
// invariant it breaks, and each reports through lifecycletest.KnownFailing, so the failure is on the
// record without a red suite. Read KnownFailing's comment for what its three outcomes mean.
//
// Inside a KnownFailing body the reads a test needs to get to its assertions use require, so the
// body stops rather than dereferencing something that is not there, and the assertions about the
// defect itself use assert, so the report carries every invariant that is broken rather than only
// the first one.
//
// Which driver each finding needs is decided per finding and not for symmetry. F1b is a fault in the
// order of two reads and a write, so it reproduces on SQLite and stays hermetic. The other three are
// the transactional class: they need a re-read that takes no row lock, or a failed insert that
// aborts the transaction around it, and both of those are Postgres facts. Those three skip without
// DROPSHELF_TEST_POSTGRES_URL and run under make test-integration.

// flipAck is a store whose transactions commit and then report an error, from the moment it is
// armed. It is the one shape that puts a published deploy on the failure path: the flip landed, the
// acknowledgement never came back, and the run has no way to tell that from a flip that never
// happened.
//
// It is armed rather than always on because Create's own insert goes through a transaction too, and
// a Create that reported a lost acknowledgement would never launch the run this is about. The arming
// is ordered before the release of the blob hold, so the run cannot reach its flip before it.
type flipAck struct {
	store.Store
	armed atomic.Bool
	err   error
}

func (f *flipAck) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	if err := f.Store.Tx(ctx, fn); err != nil {
		return err
	}
	if f.armed.Load() {
		return f.err
	}
	return nil
}

// TestALateFirstDeployFailureLeavesASitePublishedByALaterDeploy is finding F1b, the second Critical,
// and it is driver-independent: nothing in it needs a lock that Postgres omits, only two reads and a
// write in the wrong order, so it is hermetic and runs under make test.
//
// The sequence, all of it through the deploy service. A first deploy's flip commits and its
// acknowledgement is lost, so the run treats a published deploy as a failure. Before its failure
// handler reads the deploy row, a second replica publishes a redeploy, which makes the first deploy
// superseded and points the site at the second. The handler protects only the live status, so it
// writes failed over the superseded row, and then soft-deletes the site unconditionally because this
// was a first deploy: a site somebody has successfully published becomes unavailable, and eligible
// for whole-site purging.
func TestALateFirstDeployFailureLeavesASitePublishedByALaterDeploy(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	// The second replica: the same store and object store, its own service, its own request.
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })

	// What the second replica published, read at the moment the failure handler is about to read the
	// deploy row. Captured rather than asserted here, because this hook runs on the run's goroutine.
	var second *Result
	var secondErr error
	var atFailure *store.Site
	var firstAtFailure *store.Deploy
	hooked := lifecycletest.Wrap(e.st, lifecycletest.Hooks{BeforeDeployGet: lifecycletest.Once(func() {
		site, err := e.st.Sites().GetBySlug(ctx, "late")
		if err != nil {
			secondErr = err
			return
		}
		body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
		second, secondErr = other.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		other.Wait()
		atFailure, _ = e.st.Sites().Get(ctx, site.ID)
	})})
	ack := &flipAck{Store: hooked, err: errors.New("commit ack lost")}
	e.svc.Store = ack

	release := e.blob.Hold("")
	first, err := e.create(t, e.user, "late", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	// The deploy is parked between its pending row and its flip, which is where the arming has to
	// happen: from here the flip's commit is the one whose acknowledgement is lost.
	ack.armed.Store(true)
	release()
	e.svc.Wait()
	firstAtFailure, _ = e.st.Deploys().Get(ctx, first.Deploy.ID)

	// The interleaving happened, and these assertions say so. They are on *testing.T rather than on
	// the recorder, so a test that stopped reproducing because its hook stopped firing fails here
	// instead of announcing a fix.
	require.True(t, e.blob.Held(), "the first deploy has to have parked between its pending row and its flip")
	require.NoError(t, secondErr, "the second replica's redeploy is the successful publication this is about")
	require.NotNil(t, second)
	require.NotNil(t, atFailure)
	require.NotNil(t, atFailure.CurrentDeployID)
	require.Equal(t, second.Deploy.ID, *atFailure.CurrentDeployID,
		"before the failure handler read anything, the site was serving the later deploy")
	require.Nil(t, atFailure.DeletedAt, "and the site was live at that moment")
	require.NotNil(t, firstAtFailure)

	lifecycletest.KnownFailing(t, "F1b", "a late first-deploy failure deletes a site a later deploy published",
		func(k *lifecycletest.Known) {
			site, err := e.st.Sites().GetBySlugIncludingDeleted(ctx, "late")
			require.NoError(k, err)
			// A soft-deleted row is what the reaper's whole-site purge claims, and that pass empties
			// the site prefix and removes every row, so this is a lost site and not a lost field.
			graced := e.now.Add(time.Hour)
			claimed, err := e.st.Sites().ClaimForPurge(ctx, graced, graced, graced.Add(time.Minute), 10)
			require.NoError(k, err)

			assert.Nil(k, site.DeletedAt, "the site the later deploy published is soft-deleted")
			assert.NotEqual(k, store.ReasonFailedFirstDeploy, site.DeletedReason)
			assert.Empty(k, claimed, "and it is on the reaper's whole-site purge list")
			assert.Equal(k, store.DeploySuperseded, firstAtFailure.Status,
				"the first deploy was superseded, which is a publication and not a failure, and the handler wrote failed over it")
		})
}

// TestAPublishNeverRevertsASuccessfulPin is finding F3b, and it overturns a triage decision this
// branch had already made: the revert was parked as harmless on the reasoning that it cannot affect
// what a site serves and that a user can send the change again. What this demonstrates is that the
// user is told the pin succeeded, the pin is then reverted, and the site carries an expiry it was
// told it would not have. A remedy nobody knows they need is not a remedy.
//
// Postgres, and this is why: the flip re-reads the site row inside its transaction, and under READ
// COMMITTED that read takes no row lock, so the pin commits inside the gap between it and the
// whole-row write the flip makes from what it read. SQLite opens every transaction BEGIN IMMEDIATE,
// so the same test there would block its own pin behind the flip's transaction rather than
// demonstrate anything.
func TestAPublishNeverRevertsASuccessfulPin(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()

	_, err := e.create(t, e.user, "pinme", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "pinme")
	require.NoError(t, err)
	require.NotNil(t, site.ExpiresAt, "the site starts on a 30 day policy")
	require.NotNil(t, site.RetentionDays)

	// The pin lands inside the flip's read-write gap, through the field-scoped write the retention
	// endpoint uses, which is the write that answers the user 200.
	var pinErr error
	var pinned *store.Site
	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true, AfterSiteGet: lifecycletest.Once(func() {
		pinErr = db.Sites().SetRetention(ctx, site.ID, nil, nil, e.now)
		pinned, _ = db.Sites().Get(ctx, site.ID)
	})})

	release := e.blob.Hold("")
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	release()
	e.svc.Wait()

	require.True(t, e.blob.Held(), "the redeploy has to have parked before its flip")
	require.NoError(t, pinErr, "the pin was acknowledged: this is the success the user was given")
	require.NotNil(t, pinned)
	require.Nil(t, pinned.RetentionDays, "and it had landed in the row while the flip was mid-transaction")
	require.Nil(t, pinned.ExpiresAt)
	live, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, live.Status, "the flip this test is about did commit")

	lifecycletest.KnownFailing(t, "F3b", "a publish reverts a successful pin",
		func(k *lifecycletest.Known) {
			after, err := e.st.Sites().Get(ctx, site.ID)
			require.NoError(k, err)
			assert.Nil(k, after.RetentionDays, "the flip wrote its own older retention days back over the pin")
			assert.Nil(k, after.ExpiresAt, "so the site carries an expiry the user was told it would not have")

			// Which is a lost site and not a lost setting: the expiry the flip restored is a date the
			// reaper acts on, and the user had removed it.
			if after.ExpiresAt != nil {
				claimed, err := e.st.Sites().ClaimExpired(ctx, after.ExpiresAt.Add(time.Second), 10)
				require.NoError(k, err)
				assert.Empty(k, claimed, "the pinned site expires and is purged on the schedule the user removed")
			}
		})
}

// TestTwoRequestsCannotBothTakeTheLastSiteSlot is finding F4b. The comment on the check claims that
// counting and inserting in one transaction stops two concurrent requests taking the last slot. A
// plain COUNT under READ COMMITTED excludes nothing, so both requests see room and both commit.
//
// Postgres, for that reason. On SQLite the two transactions are serialised at BEGIN, which is what
// made the claim true there and what hid it here.
func TestTwoRequestsCannotBothTakeTheLastSiteSlot(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()
	e.svc.MaxSitesPerUser = 1

	// The second replica, with the same limit. Its request is a whole Create through production code,
	// committed inside the first one's transaction rather than posed in the store.
	other := newService(t, db, e.blob, 4, func() time.Time { return e.now })
	other.MaxSitesPerUser = 1

	var otherErr error
	var otherResult *Result
	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true, AfterSiteCountLiveByOwner: lifecycletest.Once(func() {
		body, n := zipBody(t, zfile{name: "index.html", body: "b"})
		otherResult, otherErr = other.Create(ctx, Request{Principal: e.user, Slug: "second", Retention: "30d",
			Body: body, ContentLength: n, Source: "api"})
		other.Wait()
	})})

	body, n := zipBody(t, zfile{name: "index.html", body: "a"})
	firstResult, firstErr := e.svc.Create(ctx, Request{Principal: e.user, Slug: "first", Retention: "30d",
		Body: body, ContentLength: n, Source: "api"})
	e.svc.Wait()

	// The interleaving happened: the other request took the one slot and committed while this one
	// held its transaction open on a count that said the slot was free.
	require.NoError(t, otherErr, "the second request is the one that legitimately takes the last slot")
	require.NotNil(t, otherResult)
	taken, err := e.st.Sites().GetBySlug(ctx, "second")
	require.NoError(t, err)
	require.Equal(t, otherResult.Site.ID, taken.ID)

	lifecycletest.KnownFailing(t, "F4b", "two requests both take the last site slot",
		func(k *lifecycletest.Known) {
			n, err := e.st.Sites().CountLiveByOwner(ctx, e.user.UserID)
			require.NoError(k, err)
			assert.Equal(k, 1, n, "the owner is over the site limit the shared transaction was supposed to enforce")
			assert.ErrorIs(k, firstErr, ErrSiteLimit,
				"the request whose count ran before the other one committed was admitted anyway")
			if firstResult != nil {
				_, err = e.st.Sites().GetBySlug(ctx, "first")
				assert.ErrorIs(k, err, store.ErrNotFound, "and its site is live")
			}
		})
}

// TestAGeneratedSlugCollisionRetryFindsAFreeName is finding F5b, and it is the one of the five that
// is not a race: no interleaving is needed and none is used here, only a collision. The service
// catches ErrConflict from the insert and tries another generated name inside the same transaction.
// On Postgres a failed statement aborts the transaction, so every retry fails with "current
// transaction is aborted" rather than finding the free name that is sitting there.
//
// Postgres, for that reason, and the collision is forced rather than waited for: the hook takes the
// slug the first attempt is about to insert and gives it to somebody else's site first, on another
// connection, so the insert that follows fails exactly as a real collision does. What a correct
// implementation does from there is generate another name and succeed, which is what this asserts.
func TestAGeneratedSlugCollisionRetryFindsAFreeName(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()

	// Another owner takes the slug, so neither the site limit nor the ownership checks are what this
	// test runs into.
	rival := &store.User{ID: "01RIVAL", Email: "rival@example.com", Name: "Rival", CreatedAt: e.now, LastLoginAt: e.now}
	require.NoError(t, db.Users().Create(ctx, rival))

	var collidedOn string
	var takeErr error
	days := 7
	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true,
		BeforeSiteCreate: lifecycletest.OnceWith(func(s *store.Site) {
			collidedOn = s.Slug
			takeErr = db.Sites().Create(ctx, &store.Site{ID: "01RIVALSITE", Slug: s.Slug, OwnerID: rival.ID,
				RetentionDays: &days, CreatedAt: e.now, UpdatedAt: e.now})
		})})

	res, err := e.create(t, e.user, "", "30d", zfile{name: "index.html", body: "x"})
	e.svc.Wait()

	// The collision was forced, so the retry this test is about really did have to run.
	require.NoError(t, takeErr, "the rival site has to exist for the first attempt to collide")
	require.NotEmpty(t, collidedOn, "the hook has to have seen the slug the first attempt tried")
	rivalSite, gerr := e.st.Sites().GetBySlug(ctx, collidedOn)
	require.NoError(t, gerr)
	require.Equal(t, rival.ID, rivalSite.OwnerID, "the name the first attempt tried belongs to somebody else")

	lifecycletest.KnownFailing(t, "F5b", "a generated-slug collision retry cannot succeed",
		func(k *lifecycletest.Known) {
			// require, not assert: everything below reads through res.
			require.NoError(k, err, "the retry runs inside a transaction the failed insert has aborted")
			require.NotNil(k, res)
			assert.NotEqual(k, collidedOn, res.Site.Slug, "a retry finds a free name rather than the taken one")
			live, gerr := e.st.Deploys().Get(ctx, res.Deploy.ID)
			require.NoError(k, gerr)
			assert.Equal(k, store.DeployLive, live.Status)
		})
}
