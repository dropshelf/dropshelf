package deploy

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// This file holds the branch-final review's findings F1b, F3b, F4b and F5b, one test each. Each was
// written as a reproduction, reported through lifecycletest.KnownFailing while nobody had fixed the
// defect, and now passes because the defect is gone: the markers came off with the fixes, in the
// commit that made each one pass. Each test says which fix it is measuring.
//
// Two rules run through all of them, and both outlive the markers.
//
// The two kinds of assertion are still split, and it is still what keeps them honest. The
// arrangement and the witness that the interleaving happened come first and say so in their
// messages, so a test that stopped driving its interleaving fails on the witness rather than passing
// on invariants it never put under pressure. The invariants the finding is about come last.
//
// Each has to pass on the correct fix as well as fail without it, so the other operation is
// scheduled independently and waited for with a bound, through lifecycletest.Gap. A fix that
// serialises the two operations completes rather than deadlocking against the test, and the
// assertions are written about the outcome rather than about which writer won. That is what lets a
// later, different fix be judged by these tests rather than against them.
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
// The fix is an owner lock taken inside the transaction before the count, and this is the test that
// had to be rebuilt for it. An earlier version ran the second request to completion inside the
// first one's transaction, and under that fix the second request would have waited for the first,
// whose hook was waiting for the second, both on unbounded background contexts: the next dispatch
// would have debugged the test instead of the code. So the two requests are scheduled independently
// and the first one's wait is bounded. The second request blocks on the lock, the first stops waiting
// and commits, and the second then counts one site and is refused, so one request is admitted and
// one gets ErrSiteLimit. Nothing here asks the second request to be the one that loses, which a
// serialising implementation need not arrange: what is asserted is that exactly one of them took the
// slot. That is also why this test takes as long as the bound, which is the fix working rather than
// anything stalling.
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
	// insert it admits. The owner lock is taken before the count and leaves both firing; a fix that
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

	assert.Equal(t, 1, admitted,
		"both requests were admitted, so the count one of them ran inside its transaction excluded the other")
	assert.Equal(t, 1, live, "and the owner is over the site limit that check exists to enforce")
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
// The fix is a savepoint around the site insert, so the failed statement rolls back to a boundary
// instead of taking the transaction with it. Nothing here can deadlock on it: there is no
// interleaving to serialise, and the rival's insert takes no lock the transaction under test holds,
// because the slug it takes is one that transaction has not inserted. The retry finds the free name
// and the deploy goes live.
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

	// The retry's outcome, and every read of it is loud. That is the point the recorder could not
	// make: while this was a known failure its first assertion accepted any error from Create, so a
	// store fault inside the operation would have been recorded as the defect reproducing and counted
	// by the strict gate as its expected skip. Against *testing.T an error names itself and fails.
	require.NoError(t, err, "the retry has to survive the failed insert rather than run inside a transaction it aborted")
	require.NotNil(t, res)
	assert.NotEqual(t, collidedOn, res.Site.Slug, "a retry finds a free name rather than the taken one")
	live, gerr := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, gerr, "the deploy the retry created has to be readable")
	assert.Equal(t, store.DeployLive, live.Status)
}

// TestConcurrentPublishesOnPostgresLeaveOneLiveVersion is the SQLite race test's twin on the driver
// where the race is real. It is a separate test rather than a parameter of that one because the two
// establish different things, and only this one establishes the claim that matters.
//
// SQLite opens every transaction BEGIN IMMEDIATE, so two publishes there cannot overlap at all and
// the invariants hold whatever the code does inside them. Postgres is READ COMMITTED: each publish
// reads the site row and the version list without taking a row lock, so two of them really are
// inside each other's window and what separates them is the conditional write swap makes and the
// row lock the pointer write takes. Two replicas, because one service's own transactions would still
// be two connections but the arrangement would say less about what a deployment looks like.
//
// It asserts the outcome and not the winner: either publish winning is correct, and the failures
// this is for are two live deploys, a pointer at a version that is not live, and a pointer back to
// null, none of which any interleaving may produce.
func TestConcurrentPublishesOnPostgresLeaveOneLiveVersion(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	first, err := e.create(t, e.user, "pgracy", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "pgracy")
	require.NoError(t, err)
	for _, v := range []string{"v2", "v3"} {
		body, n := zipBody(t, zfile{name: "index.html", body: v})
		_, err = e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		require.NoError(t, err)
		e.svc.Wait()
	}
	rows, err := e.st.Deploys().ListBySite(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3, "three versions, so both publishes have a kept target of their own")

	// The two both read the site as it is now, before either has written, which is what puts each
	// inside the other's window rather than after it.
	svcs := []*Service{e.svc, other}
	targets := []string{first.Deploy.ID, rows[1].ID}
	errs := make([]error, len(targets))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = svcs[i].Publish(ctx, site, targets[i])
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err == nil {
			continue
		}
		require.True(t, errors.Is(err, ErrMoved) || errors.Is(err, ErrAlreadyLive),
			"publish %d failed for a reason this arrangement did not arrange: %v", i, err)
	}
	after, err := e.st.Sites().Get(ctx, site.ID)
	require.NoError(t, err)
	require.NotNil(t, after.CurrentDeployID, "the pointer never goes back to null")
	rows, err = e.st.Deploys().ListBySite(ctx, site.ID)
	require.NoError(t, err)
	var liveIDs []string
	for _, d := range rows {
		if d.Status == store.DeployLive {
			liveIDs = append(liveIDs, d.ID)
		}
	}
	require.Len(t, liveIDs, 1, "exactly one deploy per site may be live")
	assert.Equal(t, liveIDs[0], *after.CurrentDeployID, "the pointer names the live one")
}

// TestTwoPublishesInEachOthersWindow drives the race the test above only hopes to hit, in a
// deterministic order: one publish is stopped inside its transaction right after it has read the
// site row, the other publish runs to completion from another replica, and then the first one goes
// on.
//
// What it demonstrates is recovery, not refusal. The held publish is stopped before it reads the
// deploy rows, so every read it then makes is fresh: it finds the live deploy the other publish
// left, supersedes that, and expects that same id as the pointer, which is what the row now holds.
// So it succeeds, and the site ends on its target with one live deploy.
//
// That the site row it read at the top is stale by then is exactly the case the expectation must not
// come from: swap takes it from the deploy list instead, because a flip refused here would not be a
// retry but a failed upload with its objects deleted. TestAPublishWhoseLiveVersionMovedUnderItIsRefused
// is the window one read later, where the copy really has gone stale and the refusal is right.
func TestTwoPublishesInEachOthersWindow(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	first, err := e.create(t, e.user, "window", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "window")
	require.NoError(t, err)
	for _, v := range []string{"v2", "v3"} {
		body, n := zipBody(t, zfile{name: "index.html", body: v})
		_, err = e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		require.NoError(t, err)
		e.svc.Wait()
	}
	rows, err := e.st.Deploys().ListBySite(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	v3, v2, v1 := rows[0].ID, rows[1].ID, rows[2].ID
	require.Equal(t, first.Deploy.ID, v1)

	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var once sync.Once
	var otherErr, orderErr error
	otherDone := make(chan struct{})
	go func() {
		defer close(otherDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		otherErr = other.Publish(ctx, site, v1)
	}()
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx:         true,
		AfterSiteGet: func(*store.Site) { once.Do(func() { gap.Reach() }) },
	})
	heldErr := e.svc.Publish(ctx, site, v2)
	<-otherDone

	require.NoError(t, orderErr, "the second publish has to have run inside the first one's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two publishes have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the publish that ran inside the window is an ordinary one and has to succeed")

	after, err := e.st.Sites().Get(ctx, site.ID)
	require.NoError(t, err)
	rows, err = e.st.Deploys().ListBySite(ctx, site.ID)
	require.NoError(t, err)
	var live []string
	for _, d := range rows {
		if d.Status == store.DeployLive {
			live = append(live, d.ID)
		}
	}
	t.Logf("held publish returned %v; live=%v pointer=%v (v1=%s v2=%s v3=%s)", heldErr, live, after.CurrentDeployID, v1, v2, v3)
	require.NoError(t, heldErr,
		"the held publish reads everything it decides from after the other one committed, so it recovers rather than being refused")
	require.Equal(t, []string{v2}, live, "and the site ends on the held publish's own target")
	require.NotNil(t, after.CurrentDeployID)
	require.Len(t, live, 1, "exactly one deploy per site may be live")
	require.Equal(t, live[0], *after.CurrentDeployID)
}

// TestAPublishWhoseLiveVersionMovedUnderItIsRefused is the other half of the window, and the half
// that exercises the refusal rather than the recovery. Above, the held publish is stopped before it
// reads the deploy rows, so every read it makes afterwards is fresh and it recovers. Here it is
// stopped after swap's own read, so the copy it holds says one deploy is live and the stored row
// does not by the time it writes. There is nothing left to re-read, so the conditional write is the
// only thing between this and two live deploys, and what it produces is ErrMoved and a transaction
// that wrote nothing.
func TestAPublishWhoseLiveVersionMovedUnderItIsRefused(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	_, err := e.create(t, e.user, "moved", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "moved")
	require.NoError(t, err)
	for _, v := range []string{"v2", "v3"} {
		body, n := zipBody(t, zfile{name: "index.html", body: v})
		_, err = e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		require.NoError(t, err)
		e.svc.Wait()
	}
	rows, err := e.st.Deploys().ListBySite(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	v3, v2, v1 := rows[0].ID, rows[1].ID, rows[2].ID
	require.Equal(t, store.DeployLive, rows[0].Status, "the newest is the live one this both publishes aim past")

	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var otherErr, orderErr error
	otherDone := make(chan struct{})
	go func() {
		defer close(otherDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		otherErr = other.Publish(ctx, site, v1)
	}()
	// The second deploy list, which is swap's own: the first is Publish's, which finds the target and
	// checks for a deploy in flight, and parking at that one would only reproduce the test above. The
	// other publish commits in the gap between swap's read and the write it feeds.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListBySite: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, site, v2)
	<-otherDone

	require.NoError(t, orderErr, "the second publish has to have run inside the first one's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two publishes have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the publish that ran inside the window is an ordinary one and has to succeed")

	require.ErrorIs(t, heldErr, ErrMoved, "a publish whose live version moved under it is refused, not applied on top")
	after, err := e.st.Sites().Get(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, v1, *after.CurrentDeployID, "the publish that won is the one the site points at")
	rows, err = e.st.Deploys().ListBySite(ctx, site.ID)
	require.NoError(t, err)
	byID := map[string]store.Deploy{}
	for _, d := range rows {
		byID[d.ID] = d
	}
	assert.Equal(t, store.DeployLive, byID[v1].Status)
	assert.Equal(t, store.DeploySuperseded, byID[v2].Status, "the refused publish rolled back and left its target where it was")
	assert.Equal(t, store.DeploySuperseded, byID[v3].Status)
}

// TestTwoDraftsPublishedAtOnceOnANeverPublishedSite is the window swap's deploy-row exclusion does
// not reach, and the pointer write closes. swap supersedes the live deploy conditionally, and two
// publishes inside each other's window are separated by that write because both aim at the same row.
// A site that has never published has no live row: two drafts, two publishes, two different targets,
// and nothing either of them writes is a row the other one also writes. What separates them there is
// SetCurrentDeploy's own condition, the pointer the caller read, which is null for both of them and
// is not null any more once the winner has committed.
//
// This was a parked known failure for one dispatch, with the pointer write unconditional. It is an
// ordinary test now, and reverting expectPrev turns it red.
func TestTwoDraftsPublishedAtOnceOnANeverPublishedSite(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	body, n := zipBody(t, zfile{name: "index.html", body: "d1"})
	first, err := e.svc.Create(ctx, Request{Principal: e.user, Slug: "twodrafts", Retention: "30d",
		Body: body, ContentLength: n, Source: "api", Draft: true})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "twodrafts")
	require.NoError(t, err)
	body, n = zipBody(t, zfile{name: "index.html", body: "d2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api", Draft: true})
	require.NoError(t, err)
	e.svc.Wait()
	site, err = e.st.Sites().GetBySlug(ctx, "twodrafts")
	require.NoError(t, err)
	require.Nil(t, site.CurrentDeployID, "the site has to be one that has never published")

	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var otherErr, orderErr error
	otherDone := make(chan struct{})
	go func() {
		defer close(otherDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		otherErr = other.Publish(ctx, site, first.Deploy.ID)
	}()
	// Swap's own deploy list, the second of the two: that is the read whose answer, on a site with no
	// live deploy, is the empty set both publishes act on. Parking any earlier lets the held publish
	// re-read after the other one has committed, find its live row and supersede it, which is the
	// deploy-row exclusion working and a different test.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListBySite: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, site, second.Deploy.ID)
	<-otherDone

	require.NoError(t, orderErr, "the second publish has to have run inside the first one's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two publishes have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the publish that ran inside the window is an ordinary one and has to succeed")

	require.ErrorIs(t, heldErr, ErrMoved, "the loser is refused rather than applied on top")
	assertOneLive(t, e, site.ID, first.Deploy.ID)
	d2, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeployReady, d2.Status, "and the refused publish left its target where it was")
}

// assertOneLive is the invariant three of these tests end on: the site points somewhere, exactly one
// of its deploys is live, and it is the one the pointer names.
func assertOneLive(t *testing.T, e *env, siteID, want string) {
	t.Helper()
	ctx := context.Background()
	after, err := e.st.Sites().Get(ctx, siteID)
	require.NoError(t, err)
	require.NotNil(t, after.CurrentDeployID, "the pointer never goes back to null")
	rows, err := e.st.Deploys().ListBySite(ctx, siteID)
	require.NoError(t, err)
	var live []string
	for _, d := range rows {
		if d.Status == store.DeployLive {
			live = append(live, d.ID)
		}
	}
	require.Len(t, live, 1, "exactly one deploy per site may be live")
	assert.Equal(t, live[0], *after.CurrentDeployID, "the pointer names the live one")
	if want != "" {
		assert.Equal(t, want, live[0])
	}
}

// TestAPublishRacingTheSitesFirstFlip is the same window with the other writer being an upload. A
// publish of a draft and the site's own first publishing deploy are two swaps on a site that points
// nowhere, so they meet nothing in the deploy rows either: different targets, and no live row to
// exclude on. It is the variant the pending check cannot cover, because that check is a read like
// any other and a pending row created after it is invisible to it.
func TestAPublishRacingTheSitesFirstFlip(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	body, n := zipBody(t, zfile{name: "index.html", body: "d1"})
	draft, err := e.svc.Create(ctx, Request{Principal: e.user, Slug: "firstflip", Retention: "30d",
		Body: body, ContentLength: n, Source: "api", Draft: true})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "firstflip")
	require.NoError(t, err)
	require.Nil(t, site.CurrentDeployID)

	gap := lifecycletest.NewGap(10 * time.Second)
	defer gap.Stop()
	var otherErr, orderErr error
	var published *Result
	otherDone := make(chan struct{})
	// The body is built on the test's own goroutine, because zipBody asserts on t.
	upload, uploadN := zipBody(t, zfile{name: "index.html", body: "v2"})
	go func() {
		defer close(otherDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		published, otherErr = other.Redeploy(ctx, site, Request{Principal: e.user, Body: upload, ContentLength: uploadN, Source: "api"})
		other.Wait()
	}()
	// The whole redeploy runs inside the gap, its pending row included, which is why the hook is on
	// swap's list rather than on Publish's own: the pending check has already passed by then, and a
	// pending row that appears afterwards is exactly what it cannot see.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListBySite: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, site, draft.Deploy.ID)
	<-otherDone

	require.NoError(t, orderErr, "the redeploy has to have run inside the publish's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two writers have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the redeploy that ran inside the window is an ordinary one and has to succeed")
	require.NotNil(t, published)

	require.ErrorIs(t, heldErr, ErrMoved, "the publish that lost the pointer is refused, not applied on top")
	assertOneLive(t, e, site.ID, published.Deploy.ID)
	kept, err := e.st.Deploys().Get(ctx, draft.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeployReady, kept.Status, "and the draft is still a draft")
}

// TestAPublishRacingTheReapersClaim is the lease condition where the claim really does commit in the
// gap. Publish reads its candidates, the reaper claims one of them and empties its prefix, and the
// publish then writes. The read it decided from said the version was unleased, so only the condition
// on the statement can refuse it; TestPublishRefusalOfAClaimedVersionCannotBeRaced is the same
// assertion against a posed read, and this is the one that says the interleaving is reachable.
func TestAPublishRacingTheReapersClaim(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	ctx := context.Background()
	first, err := e.create(t, e.user, "claimrace", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "claimrace")
	require.NoError(t, err)
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	e.svc.Wait()

	later := e.now.Add(48 * time.Hour)
	e.svc.Now = func() time.Time { return later }
	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var claimErr, orderErr error
	var claimed []store.Deploy
	reaperDone := make(chan struct{})
	go func() {
		defer close(reaperDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		claimed, claimErr = e.st.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeploySuperseded},
			later, later, later.Add(5*time.Minute), 0, 10)
		if claimErr != nil {
			return
		}
		// The pass empties the prefix before it stamps the row, which is the whole of why the claim
		// and not purged_at is what a publish has to refuse on.
		for _, d := range claimed {
			if err := DeleteDeployObjects(ctx, e.blob, d.SiteID, d.ID); err != nil {
				claimErr = err
				return
			}
		}
	}()
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListBySite: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, site, first.Deploy.ID)
	<-reaperDone

	require.NoError(t, orderErr, "the claim has to have run inside the publish's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the claim has to have landed inside the window")
	require.NoError(t, claimErr)
	require.Len(t, claimed, 1, "the reaper has to have claimed v1 for this to be about anything")
	require.Equal(t, first.Deploy.ID, claimed[0].ID)

	require.ErrorIs(t, heldErr, ErrMoved, "a publish of a version claimed under it is refused by the statement")
	assertOneLive(t, e, site.ID, second.Deploy.ID)
	v1, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeploySuperseded, v1.Status)
	assert.NotNil(t, v1.LeaseUntil, "and the reaper still holds it")
}

// TestAFlipRecoversFromAPublishThatCommittedInsideIt is the driven proof that swap's pointer
// expectation has to come from its own deploy list. A flip reads the site row, then the deploy rows,
// and a publish committing between the two leaves it holding a pointer that names a deploy which is
// superseded by then. Expecting that copy refuses the write, and a refused flip is not a retry: run
// treats any error from flip as the deploy failing, so the row is marked failed and the failure path
// deletes the objects the upload has just written.
//
// The arrangement turns on where the publish is parked. Publish refuses a site with a deploy in
// flight, and the flip's own deploy is in flight for the whole of its run, so a publish started
// after the redeploy is refused before it can reach anything. Started before it and parked at its
// own pending check, which is its first deploy list, it has already read the deploy rows as they
// were: the redeploy's pending row appears after that read and is invisible to it, which is the
// same staleness this whole finding is about, one read earlier.
//
// So: park the publish at its pending check, start the redeploy, park its flip at the site read,
// release the publish and let it commit, then release the flip. The flip's site copy is stale by
// then and its deploy list is not.
func TestAFlipRecoversFromAPublishThatCommittedInsideIt(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	first, err := e.create(t, e.user, "flipwins", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	site, err := e.st.Sites().GetBySlug(ctx, "flipwins")
	require.NoError(t, err)
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	e.svc.Wait()
	live, err := e.st.Sites().Get(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, second.Deploy.ID, *live.CurrentDeployID, "the site starts on v2")

	gapPublish := lifecycletest.NewGap(15 * time.Second)
	defer gapPublish.Stop()
	gapFlip := lifecycletest.NewGap(15 * time.Second)
	defer gapFlip.Stop()

	// The publish parks at its own first deploy list, which is the pending check.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListBySite: func() {
			if lists.Add(1) == 1 {
				gapPublish.Reach()
			}
		},
	})
	var publishErr error
	publishDone := make(chan struct{})
	go func() {
		defer close(publishDone)
		publishErr = e.svc.Publish(ctx, site, first.Deploy.ID)
	}()
	require.NoError(t, gapPublish.Await(), "the publish has to reach its pending check and park there")

	// Now the redeploy, whose pending row the publish has already read past, parking its flip at the
	// site read.
	var once sync.Once
	other.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx:         true,
		AfterSiteGet: func(*store.Site) { once.Do(func() { gapFlip.Reach() }) },
	})
	body, n = zipBody(t, zfile{name: "index.html", body: "v3"})
	third, err := other.Redeploy(ctx, site, Request{Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	require.NoError(t, gapFlip.Await(), "the flip has to reach its site read and park there")

	// The publish commits while the flip holds a site row read before it.
	gapPublish.Done()
	<-publishDone
	require.NoError(t, publishErr, "the publish is an ordinary one and has to succeed")
	moved, err := e.st.Sites().Get(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, first.Deploy.ID, *moved.CurrentDeployID,
		"the publish has to have moved the pointer while the flip was parked, which is the whole arrangement")

	gapFlip.Done()
	other.Wait()

	require.True(t, gapPublish.Reached() && gapFlip.Reached(),
		"both hooks have to have fired: move them if the reads they hang off have gone")

	// The upload survived, which is what the expectation coming from the deploy list buys.
	done, err := e.st.Deploys().Get(ctx, third.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, done.Status,
		"an upload does not fail because somebody published the same site a moment earlier")
	require.Empty(t, done.Error)
	_, err = e.blob.Head(ctx, ManifestKey(site.ID, third.Deploy.ID))
	require.NoError(t, err, "and nothing deleted the objects it had just written")

	// And the recovery is the right one, not merely an absence of errors: the flip superseded the
	// deploy the publish had just made live, which is the row its own list found.
	assertOneLive(t, e, site.ID, third.Deploy.ID)
	v1, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeploySuperseded, v1.Status, "the publish's target is the one the flip superseded")
	assert.NotNil(t, v1.SupersededAt)
	v2, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeploySuperseded, v2.Status, "and the deploy the publish superseded stayed superseded")
}
