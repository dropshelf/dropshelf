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
// record without a red suite. Read KnownFailing's comment for what its four outcomes mean.
//
// Two rules run through all of them.
//
// The two kinds of assertion are split. Everything a test needs in order to assert anything at all
// goes against *testing.T and fails loudly: the arrangement, the witness that the interleaving
// happened, and every read of a row or an object. Only the invariants that define the defect go
// against the recorder. A prerequisite that went to the recorder would turn a database error during
// setup into a marked skip, which is the very shape these tests exist to catch.
//
// Each has to pass on the correct fix as well as fail on this head, so the other operation is
// scheduled independently and waited for with a bound, through lifecycletest.Gap. A fix that
// serialises the two operations then completes rather than deadlocking against the test, and the
// assertions are written about the outcome rather than about which writer won. Each test says what
// the fix its finding points at does to it.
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
//
// The fix: the handler treats superseded as the publication it is, exactly as it already treated
// live, and its first-deploy cleanup asks the statement that writes whether the site has published
// rather than deciding from a status that says nothing about a later deploy. The one-line switch
// change is what makes this test pass; the conditional delete is what closes the case no test
// covers, where the first deploy really did fail and a redeploy published between the two writes.
func TestALateFirstDeployFailureLeavesASitePublishedByALaterDeploy(t *testing.T) {
	e := newEnv(t, 4)
	ctx := context.Background()
	// The second replica: the same store and object store, its own service, its own request.
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })

	// The second replica's redeploy, published while the failure handler is stopped at its re-read of
	// the deploy row. It runs on a schedule of its own like the other three, and unlike the other
	// three nothing here can block: the hook is planted with InTx unset, so it fires on the handler's
	// own call rather than inside a transaction, and the handler holds no lock while it waits. So
	// this could have been inline. It is a goroutine and a bounded wait anyway, for what comes next
	// rather than for what is here: a fix that moved the handler's read and write into a transaction
	// under a row lock would have the redeploy's flip waiting on that lock, and such a fix would
	// plant this hook with InTx set and want exactly this arrangement. The witness assertion below
	// is what says so out loud if the hook ever stops firing.
	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var orderErr, secondErr error
	var second *Result
	var atFailure *store.Site
	redeployDone := make(chan struct{})
	// The body is built here rather than on the goroutine, because zipBody asserts on t and only the
	// test's own goroutine may do that.
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	go func() {
		defer close(redeployDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		site, err := e.st.Sites().GetBySlug(ctx, "late")
		if err != nil {
			secondErr = err
			return
		}
		second, secondErr = other.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		other.Wait()
		atFailure, _ = e.st.Sites().Get(ctx, site.ID)
	}()
	hooked := lifecycletest.Wrap(e.st, lifecycletest.Hooks{BeforeDeployGet: lifecycletest.Once(func() { gap.Reach() })})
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
	<-redeployDone

	// The interleaving happened, and these assertions say so. They are separate from the invariant
	// assertions at the end for a reason that outlives the fix: a test that stopped driving the
	// interleaving would otherwise pass while establishing nothing.
	require.True(t, e.blob.Held(), "the first deploy has to have parked between its pending row and its flip")
	require.True(t, gap.Reached(),
		"the failure handler has to have reached its re-read of the deploy row; if a fix replaced that read, move this hook to the call it makes instead")
	require.NoError(t, orderErr, "the redeploy must not be sent before the handler is at that read")
	require.NoError(t, secondErr, "the second replica's redeploy is the successful publication this is about")
	require.NotNil(t, second)
	if gap.Interleaved() {
		// The redeploy got in, which it does whenever the handler's read is outside a transaction:
		// the site was serving the later deploy before the handler had read anything at all.
		require.NotNil(t, atFailure)
		require.NotNil(t, atFailure.CurrentDeployID)
		require.Equal(t, second.Deploy.ID, *atFailure.CurrentDeployID,
			"before the failure handler read anything, the site was serving the later deploy")
		require.Nil(t, atFailure.DeletedAt, "and the site was live at that moment")
	}

	firstAtFailure, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	site, err := e.st.Sites().GetBySlugIncludingDeleted(ctx, "late")
	require.NoError(t, err)
	// A soft-deleted row is what the reaper's whole-site purge claims, and that pass empties the site
	// prefix and removes every row, so this is a lost site and not a lost field.
	graced := e.now.Add(time.Hour)
	claimed, err := e.st.Sites().ClaimForPurge(ctx, graced, graced, graced.Add(time.Minute), 10)
	require.NoError(t, err)

	assert.Nil(t, site.DeletedAt, "the site the later deploy published is soft-deleted")
	assert.NotEqual(t, store.ReasonFailedFirstDeploy, site.DeletedReason)
	assert.Empty(t, claimed, "and it is on the reaper's whole-site purge list")
	assert.Equal(t, store.DeploySuperseded, firstAtFailure.Status,
		"the first deploy was superseded, which is a publication and not a failure, and the handler wrote failed over it")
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
//
// The fix, and why it is the second of the two shapes the review offered. A locked re-read in the
// store would have the pin block on the flip's transaction rather than landing in the gap; a
// field-scoped pointer write lets the pin land in the gap as it does here and survive anyway,
// because the flip's writes no longer carry the retention columns and it recomputes the window from
// a read taken after the pointer write, under the row lock that write takes. What landed is the
// second, for two reasons beyond this test: the locked re-read would have the flip take the site
// row before the deploy row while the janitor takes them the other way round, which is a lock order
// inversion this branch does not need, and the field-scoped write leaves the whole-row site write
// with no production caller at all.
//
// Either way this test passes, and the arrangement is what earns that: the pin runs on its own
// goroutine and the gap is bounded, so the locked re-read would end with the flip giving up its wait,
// committing, and the pin applying on top. Both end with the pin in the row, which is what is
// asserted. Measured on the field-scoped write.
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

	// The pin is the field-scoped write the retention endpoint answers 200 from, and it runs on a
	// schedule of its own: a fix that locks the flip's re-read makes it wait for the flip, and this is
	// what keeps that from being a deadlock.
	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var orderErr, pinErr error
	var pinned *store.Site
	pinDone := make(chan struct{})
	go func() {
		defer close(pinDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		pinErr = db.Sites().SetRetention(ctx, site.ID, nil, nil, e.now)
		pinned, _ = db.Sites().Get(ctx, site.ID)
	}()

	// One hook at both ends of the flip's read-write gap on the site row, so a fix that replaces the
	// re-read still leaves the write firing it, and the pin still lands inside the gap it is about.
	// The write end is the field-scoped pointer write the fix moved the flip onto, and it fires
	// before the statement, so the row lock that statement takes is not held while the pin runs.
	atGap := lifecycletest.Once(func() { gap.Reach() })
	atSite := func(s *store.Site) {
		if s != nil && s.ID == site.ID {
			atGap()
		}
	}
	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true, AfterSiteGet: atSite,
		BeforeSiteSetCurrentDeploy: func(id, _ string) {
			if id == site.ID {
				atGap()
			}
		}})

	release := e.blob.Hold("")
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	release()
	e.svc.Wait()
	<-pinDone

	require.True(t, e.blob.Held(), "the redeploy has to have parked before its flip")
	require.True(t, gap.Reached(),
		"the flip has to have reached its read-write gap on the site row; if a fix replaced both the re-read and the write, move this hook to the calls it makes instead")
	require.NoError(t, orderErr, "the pin must not be sent before the flip is inside that gap")
	require.NoError(t, pinErr, "the pin was acknowledged: this is the success the user was given")
	require.NotNil(t, pinned)
	live, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, live.Status, "the flip this test is about did commit")
	if gap.Interleaved() {
		// The pin got in, which it does whenever the flip's re-read is unlocked: it was in the row
		// while the flip was still mid-transaction, so whatever the flip goes on to write, it writes
		// over an acknowledged change.
		require.Nil(t, pinned.RetentionDays, "the pin had landed in the row while the flip was mid-transaction")
		require.Nil(t, pinned.ExpiresAt)
	}

	after, err := e.st.Sites().Get(ctx, site.ID)
	require.NoError(t, err)
	// Which would be a lost site and not a lost setting: the expiry the flip restored is a date the
	// reaper acts on, and the user had removed it.
	var claimed []store.Site
	if after.ExpiresAt != nil {
		claimed, err = e.st.Sites().ClaimExpired(ctx, after.ExpiresAt.Add(time.Second), 10)
		require.NoError(t, err)
	}

	assert.Nil(t, after.RetentionDays, "the flip wrote its own older retention days back over the pin")
	assert.Nil(t, after.ExpiresAt, "so the site carries an expiry the user was told it would not have")
	assert.Empty(t, claimed, "and the pinned site expires and is purged on the schedule the user removed")
}

// TestTwoRequestsCannotBothTakeTheLastSiteSlot is finding F4b. The comment on the check claims that
// counting and inserting in one transaction stops two concurrent requests taking the last slot. A
// plain COUNT under READ COMMITTED excludes nothing, so both requests see room and both commit.
//
// Postgres, for that reason. On SQLite the two transactions are serialised at BEGIN, which is what
// made the claim true there and what hid it here.
//
// What a correct fix does to this test: it passes, and this is the test that had to be rebuilt for
// it. The fix the review points at is an owner lock taken inside the transaction before the count.
// An earlier version of this test ran the second request to completion inside the first one's
// transaction, and under that fix the second request would have waited for the first, whose hook was
// waiting for the second, both on unbounded background contexts: the next dispatch would have
// debugged the test instead of the code. So the two requests are scheduled independently and the
// first one's wait is bounded. Under the fix the second request blocks on the lock, the first stops
// waiting and commits, and the second then counts one site and is refused, so one request is
// admitted and one gets ErrSiteLimit. Nothing here asks the second request to be the one that wins,
// which a serialising implementation need not arrange: what is asserted is that exactly one of them
// took the slot. Measured on an owner lock taken before the count.
func TestTwoRequestsCannotBothTakeTheLastSiteSlot(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()
	e.svc.MaxSitesPerUser = 1

	// The second replica, with the same limit. Its request is a whole Create through production code,
	// on a goroutine of its own rather than inside the first one's transaction.
	other := newService(t, db, e.blob, 4, func() time.Time { return e.now })
	other.MaxSitesPerUser = 1

	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var orderErr, secondErr error
	var secondResult *Result
	secondDone := make(chan struct{})
	// Built here rather than on the goroutine, because zipBody asserts on t and only the test's own
	// goroutine may do that.
	secondBody, secondLen := zipBody(t, zfile{name: "index.html", body: "b"})
	go func() {
		defer close(secondDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		secondResult, secondErr = other.Create(ctx, Request{Principal: e.user, Slug: "second", Retention: "30d",
			Body: secondBody, ContentLength: secondLen, Source: "api"})
		// The commit is what this interleaving is about, so the gap is released here rather than after
		// the run that follows it: the less this holds the first request open for, the less the bound
		// has to cover.
		gap.Done()
		other.Wait()
	}()

	// One hook at both ends of the check: after the count the limit is decided from, and before the
	// insert it admits. An owner lock is taken before the count and leaves both firing; a fix that
	// replaced the count with a conditional insert would leave the second one.
	atGap := lifecycletest.Once(func() { gap.Reach() })
	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true,
		AfterSiteCountLiveByOwner: atGap,
		BeforeSiteCreate:          func(*store.Site) { atGap() }})

	body, n := zipBody(t, zfile{name: "index.html", body: "a"})
	firstResult, firstErr := e.svc.Create(ctx, Request{Principal: e.user, Slug: "first", Retention: "30d",
		Body: body, ContentLength: n, Source: "api"})
	e.svc.Wait()
	<-secondDone

	// The two requests met: the first counted inside its transaction and stopped there, and the second
	// began only after it did.
	require.True(t, gap.Reached(),
		"the first request has to have reached its site-limit check inside its transaction; if a fix replaced both the count and the insert, move this hook to the calls it makes instead")
	require.NoError(t, orderErr, "the second request must not begin before the first has counted")
	admitted := 0
	for _, err := range []error{firstErr, secondErr} {
		if err == nil {
			admitted++
			continue
		}
		require.ErrorIs(t, err, ErrSiteLimit,
			"a request that failed for any other reason says nothing about the site limit")
	}
	require.NotZero(t, admitted,
		"one of the two requests has to be admitted: a limit that refuses both is a different defect from this one")
	if secondResult != nil {
		taken, err := e.st.Sites().GetBySlug(ctx, "second")
		require.NoError(t, err)
		require.Equal(t, secondResult.Site.ID, taken.ID)
	}
	if firstResult != nil {
		taken, err := e.st.Sites().GetBySlug(ctx, "first")
		require.NoError(t, err)
		require.Equal(t, firstResult.Site.ID, taken.ID)
	}
	live, err := e.st.Sites().CountLiveByOwner(ctx, e.user.UserID)
	require.NoError(t, err)

	lifecycletest.KnownFailing(t, "F4b", "two requests both take the last site slot",
		func(k *lifecycletest.Known) {
			assert.Equal(k, 1, admitted,
				"both requests were admitted, so the count one of them ran inside its transaction excluded the other")
			assert.Equal(k, 1, live, "and the owner is over the site limit that check exists to enforce")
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
//
// What a correct fix does to this test: it passes, and it cannot deadlock on one. There is no
// interleaving to serialise, and the rival's insert takes no lock the transaction under test holds,
// because the slug it takes is one that transaction has not inserted. A retry that survives its
// failed statement, which on this driver means a savepoint around the insert, finds the free name and
// the deploy goes live. Measured with a savepoint around the site insert.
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

	// The deploy the retry created, readable only once there is one. On this head there is not, which
	// is the defect; on a fixed head this read has to be loud, and k.Prereq() is what makes it so from
	// inside the body: a store that could not answer it is a failure and not a defect reproducing.
	lifecycletest.KnownFailing(t, "F5b", "a generated-slug collision retry cannot succeed",
		func(k *lifecycletest.Known) {
			require.NoError(k, err, "the retry runs inside a transaction the failed insert has aborted")
			require.NotNil(k, res)
			assert.NotEqual(k, collidedOn, res.Site.Slug, "a retry finds a free name rather than the taken one")
			live, gerr := e.st.Deploys().Get(ctx, res.Deploy.ID)
			require.NoError(k.Prereq(), gerr, "the deploy the retry created has to be readable")
			assert.Equal(k, store.DeployLive, live.Status)
		})
}
