package deploy

import (
	"context"
	"errors"
	"strings"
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
// written as a reproduction of its defect and now passes because the defect is gone. Each test says
// which fix it is measuring.
//
// Two rules run through all of them.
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
// Which driver each finding needs is decided per finding and not for symmetry. F1b is a fault in
// the order of two reads and a write, so it needs nothing Postgres-specific, only the order of the
// calls. The other three are the transactional class: they need a re-read that takes no row lock,
// or a failed insert that aborts the transaction around it, and both of those are Postgres facts
// driven with two real transactions.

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

// TestALateFirstDeployFailureLeavesADropPublishedByALaterDeploy is finding F1b, the second Critical,
// and it is driver-independent: nothing in it needs a lock that Postgres omits, only two reads and a
// write in the wrong order, so it needs nothing Postgres-specific, only the order of the calls.
//
// The sequence, all of it through the deploy service. A first deploy's flip commits and its
// acknowledgement is lost, so the run treats a published deploy as a failure. Before its failure
// handler reads the deploy row, a second replica publishes a redeploy, which makes the first deploy
// superseded and points the drop at the second. The handler protects only the live status, so it
// writes failed over the superseded row, and then soft-deletes the drop unconditionally because this
// was a first deploy: a drop somebody has successfully published becomes unavailable, and eligible
// for whole-drop purging.
//
// The fix: the handler treats superseded as the publication it is, exactly as it already treated
// live, and its first-deploy cleanup asks the statement that writes whether the drop has published
// rather than deciding from a status that says nothing about a later deploy. The one-line switch
// change is what makes this test pass; the conditional delete is what closes the case no test
// covers, where the first deploy really did fail and a redeploy published between the two writes.
func TestALateFirstDeployFailureLeavesADropPublishedByALaterDeploy(t *testing.T) {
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
	var atFailure *store.Drop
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
		drop, err := e.st.Drops().GetBySlug(ctx, "late")
		if err != nil {
			secondErr = err
			return
		}
		second, secondErr = other.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		other.Wait()
		atFailure, _ = e.st.Drops().Get(ctx, drop.ID)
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
		// the drop was serving the later deploy before the handler had read anything at all.
		require.NotNil(t, atFailure)
		require.NotNil(t, atFailure.CurrentDeployID)
		require.Equal(t, second.Deploy.ID, *atFailure.CurrentDeployID,
			"before the failure handler read anything, the drop was serving the later deploy")
		require.Nil(t, atFailure.DeletedAt, "and the drop was live at that moment")
	}

	firstAtFailure, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	drop, err := e.st.Drops().GetBySlugIncludingDeleted(ctx, "late")
	require.NoError(t, err)
	// A soft-deleted row is what the reaper's whole-drop purge claims, and that pass empties the drop
	// prefix and removes every row, so this is a lost drop and not a lost field.
	graced := e.now.Add(time.Hour)
	claimed, err := e.st.Drops().ClaimForPurge(ctx, graced, graced, graced.Add(time.Minute), 10)
	require.NoError(t, err)

	assert.Nil(t, drop.DeletedAt, "the drop the later deploy published is soft-deleted")
	assert.NotEqual(t, store.ReasonFailedFirstDeploy, drop.DeletedReason)
	assert.Empty(t, claimed, "and it is on the reaper's whole-drop purge list")
	assert.Equal(t, store.DeploySuperseded, firstAtFailure.Status,
		"the first deploy was superseded, which is a publication and not a failure, and the handler wrote failed over it")
}

// TestAPublishNeverRevertsARetentionChange is finding F3b, and it overturns a triage decision this
// branch had already made: the revert was parked as harmless on the reasoning that it cannot affect
// what a drop serves and that a user can send the change again. What this demonstrates is that the
// user is told the forever write succeeded, the forever write is then reverted, and the drop
// carries an expiry it was told it would not have. A remedy nobody knows they need is not a remedy.
//
// Postgres, and this is why: the flip re-reads the drop row inside its transaction, and under READ
// COMMITTED that read takes no row lock, so the forever write commits inside the gap between it and
// the whole-row write the flip makes from what it read. The test holds that gap open with a Gap and
// commits the forever write inside it, two real transactions rather than a posed read.
//
// The fix, and why it is the second of the two shapes the review offered. A locked re-read in the
// store would have the forever write block on the flip's transaction rather than landing in the
// gap; a field-scoped pointer write lets the forever write land in the gap as it does here and
// survive anyway, because the flip's writes no longer carry the retention columns and it recomputes
// the window from a read taken after the pointer write, under the row lock that write takes. What
// landed is the second, for two reasons beyond this test: the locked re-read would have the flip
// take the drop row before the deploy row while the janitor takes them the other way round, which
// is a lock order inversion this branch does not need, and the field-scoped write leaves the
// whole-row drop write with no production caller at all.
//
// Either way this test passes, and the arrangement is what earns that: the forever write runs on
// its own goroutine and the gap is bounded, so the locked re-read would end with the flip giving up
// its wait, committing, and the forever write applying on top. Both end with the forever write in
// the row, which is what is asserted. Measured on the field-scoped write.
func TestAPublishNeverRevertsARetentionChange(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()

	_, err := e.create(t, e.user, "keepme", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	drop, err := e.st.Drops().GetBySlug(ctx, "keepme")
	require.NoError(t, err)
	require.NotNil(t, drop.ExpiresAt, "the drop starts on a 30 day policy")
	require.NotNil(t, drop.RetentionDays)

	// The forever write is the field-scoped write the retention endpoint answers 200 from, and it
	// runs on a schedule of its own: a fix that locks the flip's re-read makes it wait for the
	// flip, and this is what keeps that from being a deadlock.
	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var orderErr, keepErr error
	var kept *store.Drop
	keepDone := make(chan struct{})
	go func() {
		defer close(keepDone)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		keepErr = db.Drops().SetRetention(ctx, drop.ID, nil, nil, e.now)
		kept, _ = db.Drops().Get(ctx, drop.ID)
	}()

	// One hook at both ends of the flip's read-write gap on the drop row, so a fix that replaces
	// the re-read still leaves the write firing it, and the forever write still lands inside the
	// gap it is about. The write end is the field-scoped pointer write the fix moved the flip onto,
	// and it fires before the statement, so the row lock that statement takes is not held while the
	// forever write runs.
	atGap := lifecycletest.Once(func() { gap.Reach() })
	atDrop := func(s *store.Drop) {
		if s != nil && s.ID == drop.ID {
			atGap()
		}
	}
	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true, AfterDropGet: atDrop,
		BeforeDropSetCurrentDeploy: func(id, _ string) {
			if id == drop.ID {
				atGap()
			}
		}})

	release := e.blob.Hold("")
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	release()
	e.svc.Wait()
	<-keepDone

	require.True(t, e.blob.Held(), "the redeploy has to have parked before its flip")
	require.True(t, gap.Reached(),
		"the flip has to have reached its read-write gap on the drop row; if a fix replaced both the re-read and the write, move this hook to the calls it makes instead")
	require.NoError(t, orderErr, "the forever write must not be sent before the flip is inside that gap")
	require.NoError(t, keepErr, "the forever write was acknowledged: this is the success the user was given")
	require.NotNil(t, kept)
	live, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, live.Status, "the flip this test is about did commit")
	if gap.Interleaved() {
		// The forever write got in, which it does whenever the flip's re-read is unlocked: it was
		// in the row while the flip was still mid-transaction, so whatever the flip goes on to
		// write, it writes over an acknowledged change.
		require.Nil(t, kept.RetentionDays, "the forever write had landed in the row while the flip was mid-transaction")
		require.Nil(t, kept.ExpiresAt)
	}

	after, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	// Which would be a lost drop and not a lost setting: the expiry the flip restored is a date the
	// reaper acts on, and the user had removed it.
	var claimed []store.Drop
	if after.ExpiresAt != nil {
		claimed, err = e.st.Drops().ClaimExpired(ctx, after.ExpiresAt.Add(time.Second), 10)
		require.NoError(t, err)
	}

	assert.Nil(t, after.RetentionDays, "the flip wrote its own older retention days back over the forever write")
	assert.Nil(t, after.ExpiresAt, "so the drop carries an expiry the user was told it would not have")
	assert.Empty(t, claimed, "and the drop kept forever expires and is purged on the schedule the user removed")
}

// TestTwoRequestsCannotBothTakeTheLastDropSlot is finding F4b. The comment on the check claims that
// counting and inserting in one transaction stops two concurrent requests taking the last slot. A
// plain COUNT under READ COMMITTED excludes nothing, so both requests see room and both commit.
//
// Postgres, for that reason: the count takes no lock, so both transactions see room.
//
// The fix is an owner lock taken inside the transaction before the count, and this is the test that
// had to be rebuilt for it. An earlier version ran the second request to completion inside the
// first one's transaction, and under that fix the second request would have waited for the first,
// whose hook was waiting for the second, both on unbounded background contexts: the next dispatch
// would have debugged the test instead of the code. So the two requests are scheduled independently
// and the first one's wait is bounded. The second request blocks on the lock, the first stops waiting
// and commits, and the second then counts one drop and is refused, so one request is admitted and
// one gets ErrDropLimit. Nothing here asks the second request to be the one that loses, which a
// serialising implementation need not arrange: what is asserted is that exactly one of them took the
// slot. That is also why this test takes as long as the bound, which is the fix working rather than
// anything stalling.
func TestTwoRequestsCannotBothTakeTheLastDropSlot(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()
	e.svc.MaxDropsPerUser = 1

	// The second replica, with the same limit. Its request is a whole Create through production code,
	// on a goroutine of its own rather than inside the first one's transaction.
	other := newService(t, db, e.blob, 4, func() time.Time { return e.now })
	other.MaxDropsPerUser = 1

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
		secondResult, secondErr = other.Create(ctx, Request{Type: store.TypeSite, Principal: e.user, Slug: "second", Retention: "30d",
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
		AfterDropCountLiveByOwner: atGap,
		BeforeDropCreate:          func(*store.Drop) { atGap() }})

	body, n := zipBody(t, zfile{name: "index.html", body: "a"})
	firstResult, firstErr := e.svc.Create(ctx, Request{Type: store.TypeSite, Principal: e.user, Slug: "first", Retention: "30d",
		Body: body, ContentLength: n, Source: "api"})
	e.svc.Wait()
	<-secondDone

	// The two requests met: the first counted inside its transaction and stopped there, and the second
	// began only after it did.
	require.True(t, gap.Reached(),
		"the first request has to have reached its drop-limit check inside its transaction; if a fix replaced both the count and the insert, move this hook to the calls it makes instead")
	require.NoError(t, orderErr, "the second request must not begin before the first has counted")
	admitted := 0
	for _, err := range []error{firstErr, secondErr} {
		if err == nil {
			admitted++
			continue
		}
		require.ErrorIs(t, err, ErrDropLimit,
			"a request that failed for any other reason says nothing about the drop limit")
	}
	require.NotZero(t, admitted,
		"one of the two requests has to be admitted: a limit that refuses both is a different defect from this one")
	if secondResult != nil {
		taken, err := e.st.Drops().GetBySlug(ctx, "second")
		require.NoError(t, err)
		require.Equal(t, secondResult.Drop.ID, taken.ID)
	}
	if firstResult != nil {
		taken, err := e.st.Drops().GetBySlug(ctx, "first")
		require.NoError(t, err)
		require.Equal(t, firstResult.Drop.ID, taken.ID)
	}
	live, err := e.st.Drops().CountLiveByOwner(ctx, e.user.UserID)
	require.NoError(t, err)

	assert.Equal(t, 1, admitted,
		"both requests were admitted, so the count one of them ran inside its transaction excluded the other")
	assert.Equal(t, 1, live, "and the owner is over the drop limit that check exists to enforce")
}

// TestAGeneratedSlugCollisionRetryFindsAFreeName is finding F5b, and it is the one of the five that
// is not a race: no interleaving is needed and none is used here, only a collision. The service
// catches ErrConflict from the insert and tries another generated name inside the same transaction.
// On Postgres a failed statement aborts the transaction, so every retry fails with "current
// transaction is aborted" rather than finding the free name that is sitting there.
//
// Postgres, for that reason, and the collision is forced rather than waited for: the hook takes the
// slug the first attempt is about to insert and gives it to somebody else's drop first, on another
// connection, so the insert that follows fails exactly as a real collision does. What a correct
// implementation does from there is generate another name and succeed, which is what this asserts.
//
// The fix is a savepoint around the drop insert, so the failed statement rolls back to a boundary
// instead of taking the transaction with it. Nothing here can deadlock on it: there is no
// interleaving to serialise, and the rival's insert takes no lock the transaction under test holds,
// because the slug it takes is one that transaction has not inserted. The retry finds the free name
// and the deploy goes live.
func TestAGeneratedSlugCollisionRetryFindsAFreeName(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()

	// Another owner takes the slug, so neither the drop limit nor the ownership checks are what this
	// test runs into.
	rival := &store.User{ID: "01RIVAL", Email: "rival@example.com", Name: "Rival", CreatedAt: e.now, LastLoginAt: e.now}
	require.NoError(t, db.Users().Create(ctx, rival))

	var collidedOn string
	var takeErr error
	days := 7
	e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true,
		BeforeDropCreate: lifecycletest.OnceWith(func(s *store.Drop) {
			collidedOn = s.Slug
			takeErr = db.Drops().Create(ctx, &store.Drop{Type: store.TypeSite, ID: "01RIVALSITE", Slug: s.Slug, OwnerID: rival.ID,
				RetentionDays: &days, CreatedAt: e.now, UpdatedAt: e.now})
		})})

	res, err := e.create(t, e.user, "", "30d", zfile{name: "index.html", body: "x"})
	e.svc.Wait()

	// The collision was forced, so the retry this test is about really did have to run.
	require.NoError(t, takeErr, "the rival drop has to exist for the first attempt to collide")
	require.NotEmpty(t, collidedOn, "the hook has to have seen the slug the first attempt tried")
	rivalDrop, gerr := e.st.Drops().GetBySlug(ctx, collidedOn)
	require.NoError(t, gerr)
	require.Equal(t, rival.ID, rivalDrop.OwnerID, "the name the first attempt tried belongs to somebody else")

	// The retry's outcome, and every read of it is loud. That is the point the recorder could not
	// make: while this was a known failure its first assertion accepted any error from Create, so a
	// store fault inside the operation would have been recorded as the defect reproducing and counted
	// by the strict gate as its expected skip. Against *testing.T an error names itself and fails.
	require.NoError(t, err, "the retry has to survive the failed insert rather than run inside a transaction it aborted")
	require.NotNil(t, res)
	assert.NotEqual(t, collidedOn, res.Drop.Slug, "a retry finds a free name rather than the taken one")
	live, gerr := e.st.Deploys().Get(ctx, res.Deploy.ID)
	require.NoError(t, gerr, "the deploy the retry created has to be readable")
	assert.Equal(t, store.DeployLive, live.Status)
}

// TestConcurrentPublishesOnPostgresLeaveOneLiveVersion is
// TestConcurrentPublishesLeaveExactlyOneLiveVersion on two replicas rather than one service. It is
// a separate test rather than a parameter of that one because the arrangements differ, and this one
// is the arrangement a deployment has.
//
// Postgres is READ COMMITTED: each publish reads the drop row and the version list without taking a
// row lock, so two of them really are inside each other's window and what separates them is the
// conditional write swap makes and the row lock the pointer write takes. Two replicas, because one
// service's own transactions would still be two connections but the arrangement would say less
// about what a deployment looks like.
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
	drop, err := e.st.Drops().GetBySlug(ctx, "pgracy")
	require.NoError(t, err)
	for _, v := range []string{"v2", "v3"} {
		body, n := zipBody(t, zfile{name: "index.html", body: v})
		_, err = e.svc.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		require.NoError(t, err)
		e.svc.Wait()
	}
	rows, err := e.st.Deploys().ListByDrop(ctx, drop.ID)
	require.NoError(t, err)
	require.Len(t, rows, 3, "three versions, so both publishes have a kept target of their own")

	// The two both read the drop as it is now, before either has written, which is what puts each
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
			errs[i] = svcs[i].Publish(ctx, e.user, drop, targets[i], false)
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
	after, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	require.NotNil(t, after.CurrentDeployID, "the pointer never goes back to null")
	rows, err = e.st.Deploys().ListByDrop(ctx, drop.ID)
	require.NoError(t, err)
	var liveIDs []string
	for _, d := range rows {
		if d.Status == store.DeployLive {
			liveIDs = append(liveIDs, d.ID)
		}
	}
	require.Len(t, liveIDs, 1, "exactly one deploy per drop may be live")
	assert.Equal(t, liveIDs[0], *after.CurrentDeployID, "the pointer names the live one")
}

// TestTwoPublishesInEachOthersWindow drives the race the test above only hopes to hit, in a
// deterministic order: one publish is stopped inside its transaction right after it has read the
// drop row, the other publish runs to completion from another replica, and then the first one goes
// on.
//
// What it demonstrates is recovery, not refusal. The held publish is stopped before it reads the
// deploy rows, so every read it then makes is fresh: it finds the live deploy the other publish
// left, supersedes that, and expects that same id as the pointer, which is what the row now holds.
// So it succeeds, and the drop ends on its target with one live deploy.
//
// That the drop row it read at the top is stale by then is exactly the case the expectation must not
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
	drop, err := e.st.Drops().GetBySlug(ctx, "window")
	require.NoError(t, err)
	for _, v := range []string{"v2", "v3"} {
		body, n := zipBody(t, zfile{name: "index.html", body: v})
		_, err = e.svc.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		require.NoError(t, err)
		e.svc.Wait()
	}
	rows, err := e.st.Deploys().ListByDrop(ctx, drop.ID)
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
		otherErr = other.Publish(ctx, e.user, drop, v1, false)
	}()
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx:         true,
		AfterDropGet: func(*store.Drop) { once.Do(func() { gap.Reach() }) },
	})
	heldErr := e.svc.Publish(ctx, e.user, drop, v2, false)
	<-otherDone

	require.NoError(t, orderErr, "the second publish has to have run inside the first one's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two publishes have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the publish that ran inside the window is an ordinary one and has to succeed")

	after, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	rows, err = e.st.Deploys().ListByDrop(ctx, drop.ID)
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
	require.Equal(t, []string{v2}, live, "and the drop ends on the held publish's own target")
	require.NotNil(t, after.CurrentDeployID)
	require.Len(t, live, 1, "exactly one deploy per drop may be live")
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
	drop, err := e.st.Drops().GetBySlug(ctx, "moved")
	require.NoError(t, err)
	for _, v := range []string{"v2", "v3"} {
		body, n := zipBody(t, zfile{name: "index.html", body: v})
		_, err = e.svc.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
		require.NoError(t, err)
		e.svc.Wait()
	}
	rows, err := e.st.Deploys().ListByDrop(ctx, drop.ID)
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
		// An admin's publish, because by the time the held one parks it holds its owner's lock: a
		// member's publishes and uploads serialise on it, and an admin's take no owner lock, so it is
		// an admin's write that can still land in this window.
		otherErr = other.Publish(ctx, e.admin, drop, v1, false)
	}()
	// The second deploy list, which is swap's own: the first is Publish's, which finds the target and
	// checks for a deploy in flight, and parking at that one would only reproduce the test above. The
	// other publish commits in the gap between swap's read and the write it feeds.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListByDrop: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, e.user, drop, v2, false)
	<-otherDone

	require.NoError(t, orderErr, "the second publish has to have run inside the first one's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two publishes have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the publish that ran inside the window is an ordinary one and has to succeed")

	require.ErrorIs(t, heldErr, ErrMoved, "a publish whose live version moved under it is refused, not applied on top")
	after, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	require.Equal(t, v1, *after.CurrentDeployID, "the publish that won is the one the drop points at")
	rows, err = e.st.Deploys().ListByDrop(ctx, drop.ID)
	require.NoError(t, err)
	byID := map[string]store.Deploy{}
	for _, d := range rows {
		byID[d.ID] = d
	}
	assert.Equal(t, store.DeployLive, byID[v1].Status)
	assert.Equal(t, store.DeploySuperseded, byID[v2].Status, "the refused publish rolled back and left its target where it was")
	assert.Equal(t, store.DeploySuperseded, byID[v3].Status)
}

// TestTwoDraftsPublishedAtOnceOnANeverPublishedDrop is the window swap's deploy-row exclusion does
// not reach, and the pointer write closes. swap supersedes the live deploy conditionally, and two
// publishes inside each other's window are separated by that write because both aim at the same row.
// A drop that has never published has no live row: two drafts, two publishes, two different targets,
// and nothing either of them writes is a row the other one also writes. What separates them there is
// SetCurrentDeploy's own condition, the pointer the caller read, which is null for both of them and
// is not null any more once the winner has committed.
//
// This was a parked known failure for one dispatch, with the pointer write unconditional. It is an
// ordinary test now, and reverting expectPrev turns it red.
func TestTwoDraftsPublishedAtOnceOnANeverPublishedDrop(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	body, n := zipBody(t, zfile{name: "index.html", body: "d1"})
	first, err := e.svc.Create(ctx, Request{Type: store.TypeSite, Principal: e.user, Slug: "twodrafts", Retention: "30d",
		Body: body, ContentLength: n, Source: "api", Draft: true})
	require.NoError(t, err)
	e.svc.Wait()
	drop, err := e.st.Drops().GetBySlug(ctx, "twodrafts")
	require.NoError(t, err)
	body, n = zipBody(t, zfile{name: "index.html", body: "d2"})
	second, err := e.svc.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api", Draft: true})
	require.NoError(t, err)
	e.svc.Wait()
	drop, err = e.st.Drops().GetBySlug(ctx, "twodrafts")
	require.NoError(t, err)
	require.Nil(t, drop.CurrentDeployID, "the drop has to be one that has never published")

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
		// An admin's, for the reason the test above gives: the held publish holds the owner lock.
		otherErr = other.Publish(ctx, e.admin, drop, first.Deploy.ID, false)
	}()
	// Swap's own deploy list, the second of the two: that is the read whose answer, on a drop with no
	// live deploy, is the empty set both publishes act on. Parking any earlier lets the held publish
	// re-read after the other one has committed, find its live row and supersede it, which is the
	// deploy-row exclusion working and a different test.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListByDrop: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, e.user, drop, second.Deploy.ID, false)
	<-otherDone

	require.NoError(t, orderErr, "the second publish has to have run inside the first one's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two publishes have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the publish that ran inside the window is an ordinary one and has to succeed")

	require.ErrorIs(t, heldErr, ErrMoved, "the loser is refused rather than applied on top")
	assertOneLive(t, e, drop.ID, first.Deploy.ID)
	d2, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeployReady, d2.Status, "and the refused publish left its target where it was")
}

// assertOneLive is the invariant three of these tests end on: the drop points somewhere, exactly one
// of its deploys is live, and it is the one the pointer names.
func assertOneLive(t *testing.T, e *env, dropID, want string) {
	t.Helper()
	ctx := context.Background()
	after, err := e.st.Drops().Get(ctx, dropID)
	require.NoError(t, err)
	require.NotNil(t, after.CurrentDeployID, "the pointer never goes back to null")
	rows, err := e.st.Deploys().ListByDrop(ctx, dropID)
	require.NoError(t, err)
	var live []string
	for _, d := range rows {
		if d.Status == store.DeployLive {
			live = append(live, d.ID)
		}
	}
	require.Len(t, live, 1, "exactly one deploy per drop may be live")
	assert.Equal(t, live[0], *after.CurrentDeployID, "the pointer names the live one")
	if want != "" {
		assert.Equal(t, want, live[0])
	}
}

// TestAPublishRacingTheDropsFirstFlip is the same window with the other writer being an upload. A
// publish of a draft and the drop's own first publishing deploy are two swaps on a drop that points
// nowhere, so they meet nothing in the deploy rows either: different targets, and no live row to
// exclude on. It is the variant the pending check cannot cover, because that check is a read like
// any other and a pending row created after it is invisible to it.
func TestAPublishRacingTheDropsFirstFlip(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	body, n := zipBody(t, zfile{name: "index.html", body: "d1"})
	draft, err := e.svc.Create(ctx, Request{Type: store.TypeSite, Principal: e.user, Slug: "firstflip", Retention: "30d",
		Body: body, ContentLength: n, Source: "api", Draft: true})
	require.NoError(t, err)
	e.svc.Wait()
	drop, err := e.st.Drops().GetBySlug(ctx, "firstflip")
	require.NoError(t, err)
	require.Nil(t, drop.CurrentDeployID)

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
		// An admin's upload, because the held publish holds the owner lock a member's upload would
		// wait on to insert its pending row. The flip itself takes no owner lock whoever uploaded.
		published, otherErr = other.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.admin, Body: upload, ContentLength: uploadN, Source: "api"})
		other.Wait()
	}()
	// The whole redeploy runs inside the gap, its pending row included, which is why the hook is on
	// swap's list rather than on Publish's own: the pending check has already passed by then, and a
	// pending row that appears afterwards is exactly what it cannot see.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListByDrop: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, e.user, drop, draft.Deploy.ID, false)
	<-otherDone

	require.NoError(t, orderErr, "the redeploy has to have run inside the publish's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the two writers have to have overlapped for this to establish anything")
	require.NoError(t, otherErr, "the redeploy that ran inside the window is an ordinary one and has to succeed")
	require.NotNil(t, published)

	require.ErrorIs(t, heldErr, ErrMoved, "the publish that lost the pointer is refused, not applied on top")
	assertOneLive(t, e, drop.ID, published.Deploy.ID)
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
	drop, err := e.st.Drops().GetBySlug(ctx, "claimrace")
	require.NoError(t, err)
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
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
			if err := DeleteDeployObjects(ctx, e.blob, d.DropID, d.ID); err != nil {
				claimErr = err
				return
			}
		}
	}()
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListByDrop: func() {
			if lists.Add(1) == 2 {
				gap.Reach()
			}
		},
	})
	heldErr := e.svc.Publish(ctx, e.user, drop, first.Deploy.ID, false)
	<-reaperDone

	require.NoError(t, orderErr, "the claim has to have run inside the publish's window")
	require.True(t, gap.Reached(), "the hook has to have fired: move it if the read it hangs off has gone")
	require.True(t, gap.Interleaved(), "the claim has to have landed inside the window")
	require.NoError(t, claimErr)
	require.Len(t, claimed, 1, "the reaper has to have claimed v1 for this to be about anything")
	require.Equal(t, first.Deploy.ID, claimed[0].ID)

	require.ErrorIs(t, heldErr, ErrMoved, "a publish of a version claimed under it is refused by the statement")
	assertOneLive(t, e, drop.ID, second.Deploy.ID)
	v1, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeploySuperseded, v1.Status)
	assert.NotNil(t, v1.LeaseUntil, "and the reaper still holds it")
}

// TestAFlipRecoversFromAPublishThatCommittedInsideIt is the driven proof that swap's pointer
// expectation has to come from its own deploy list. A flip reads the drop row, then the deploy rows,
// and a publish committing between the two leaves it holding a pointer that names a deploy which is
// superseded by then. Expecting that copy refuses the write, and a refused flip is not a retry: run
// treats any error from flip as the deploy failing, so the row is marked failed and the failure path
// deletes the objects the upload has just written.
//
// The arrangement turns on where the publish is parked. Publish refuses a drop with a deploy in
// flight, and the flip's own deploy is in flight for the whole of its run, so a publish started
// after the redeploy is refused before it can reach anything. Started before it and parked at its
// own pending check, which is its first deploy list, it has already read the deploy rows as they
// were: the redeploy's pending row appears after that read and is invisible to it, which is the
// same staleness this whole finding is about, one read earlier.
//
// So: park the publish at its pending check, start the redeploy, park its flip at the drop read,
// release the publish and let it commit, then release the flip. The flip's drop copy is stale by
// then and its deploy list is not.
func TestAFlipRecoversFromAPublishThatCommittedInsideIt(t *testing.T) {
	e := newEnvOn(t, lifecycletest.Postgres(t), 4)
	other := newService(t, e.st, e.blob, 4, func() time.Time { return e.now })
	ctx := context.Background()

	first, err := e.create(t, e.user, "flipwins", "30d", zfile{name: "index.html", body: "v1"})
	require.NoError(t, err)
	e.svc.Wait()
	drop, err := e.st.Drops().GetBySlug(ctx, "flipwins")
	require.NoError(t, err)
	body, n := zipBody(t, zfile{name: "index.html", body: "v2"})
	second, err := e.svc.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	e.svc.Wait()
	live, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	require.Equal(t, second.Deploy.ID, *live.CurrentDeployID, "the drop starts on v2")

	gapPublish := lifecycletest.NewGap(15 * time.Second)
	defer gapPublish.Stop()
	gapFlip := lifecycletest.NewGap(15 * time.Second)
	defer gapFlip.Stop()

	// The publish parks at its own first deploy list, which is the pending check.
	var lists atomic.Int32
	e.svc.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx: true,
		AfterDeployListByDrop: func() {
			if lists.Add(1) == 1 {
				gapPublish.Reach()
			}
		},
	})
	var publishErr error
	publishDone := make(chan struct{})
	go func() {
		defer close(publishDone)
		publishErr = e.svc.Publish(ctx, e.user, drop, first.Deploy.ID, false)
	}()
	require.NoError(t, gapPublish.Await(), "the publish has to reach its pending check and park there")

	// Now the redeploy, whose pending row the publish has already read past, parking its flip at the
	// drop read.
	var once sync.Once
	other.Store = lifecycletest.Wrap(e.st, lifecycletest.Hooks{
		InTx:         true,
		AfterDropGet: func(*store.Drop) { once.Do(func() { gapFlip.Reach() }) },
	})
	body, n = zipBody(t, zfile{name: "index.html", body: "v3"})
	third, err := other.Redeploy(ctx, drop, Request{Type: store.TypeSite, Principal: e.user, Body: body, ContentLength: n, Source: "api"})
	require.NoError(t, err)
	require.NoError(t, gapFlip.Await(), "the flip has to reach its drop read and park there")

	// The publish commits while the flip holds a drop row read before it.
	gapPublish.Done()
	<-publishDone
	require.NoError(t, publishErr, "the publish is an ordinary one and has to succeed")
	moved, err := e.st.Drops().Get(ctx, drop.ID)
	require.NoError(t, err)
	require.Equal(t, first.Deploy.ID, *moved.CurrentDeployID,
		"the publish has to have moved the pointer while the flip was parked, which is the whole arrangement")

	gapFlip.Done()
	other.Wait()

	require.True(t, gapPublish.Reached() && gapFlip.Reached(),
		"both hooks have to have fired: move them if the reads they hang off have gone")

	// The upload survived. It was started on v2 and v1 was published while it ran, so it is kept as
	// a draft that says what held it rather than put live over a version its writer never saw
	// (design 2026-11-11 section 6.3).
	done, err := e.st.Deploys().Get(ctx, third.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployReady, done.Status,
		"an upload does not fail because somebody published the same drop a moment earlier")
	require.Empty(t, done.Error)
	require.NotNil(t, done.HeldBy)
	require.Equal(t, first.Deploy.ID, *done.HeldBy)
	_, err = e.blob.Head(ctx, ManifestKey(drop.ID, third.Deploy.ID))
	require.NoError(t, err, "and nothing deleted the objects it had just written")

	// And the outcome is the right one, not merely an absence of errors: the publish's target stays
	// live, the held upload did not supersede it.
	assertOneLive(t, e, drop.ID, first.Deploy.ID)
	v2, err := e.st.Deploys().Get(ctx, second.Deploy.ID)
	require.NoError(t, err)
	assert.Equal(t, store.DeploySuperseded, v2.Status, "and the deploy the publish superseded stayed superseded")
}

// TestTwoUploadsCannotBothPassOnTheSameFreeSpace is the storage quota's twin of the drop-slot test
// above, and the promise design 2026-09-25 section 6.3 makes: two concurrent uploads cannot both pass
// on the same free space. An upload in flight is not live, so it is its reservation, the declared
// total on its pending row, that the second upload has to see, and the owner lock that makes it see
// a reservation written by a transaction that has not committed yet.
//
// It runs three times, and the first request is a new drop, then a redeploy of an existing one, then
// a publish of a kept version, because the three write through different code: a redeploy used to
// write its pending row outside any transaction, which is outside any lock, and a publish makes
// bytes live that no upload reserved.
//
// Postgres, for the drop-slot test's reason: the used figure is read without a lock, so both
// transactions see room.
// The arrangement is that test's too. The first upload stops inside its transaction once it has read
// the used figure and before it writes its reservation; the second is a whole Create on another
// replica, scheduled independently and waited for with a bound, so a fix that serialises the two
// completes. What is asserted is that exactly one of them was admitted, not which.
func TestTwoUploadsCannotBothPassOnTheSameFreeSpace(t *testing.T) {
	for _, first := range []string{"create", "redeploy", "publish"} {
		t.Run(first, func(t *testing.T) {
			db := lifecycletest.Postgres(t)
			e := newEnvOn(t, db, 4)
			ctx := context.Background()
			e.svc.MaxLiveBytesPerUser, e.svc.MaxDropsPerUser = 300, 0
			other := newService(t, db, e.blob, 4, func() time.Time { return e.now })
			other.MaxLiveBytesPerUser, other.MaxDropsPerUser = 300, 0

			// The redeploy's and the publish's drop holds 10 live bytes, which the new version
			// replaces and the second upload has to count until it does. For the publish the new
			// version is a kept one of 200 bytes behind them.
			var base *store.Drop
			var kept string
			if first != "create" {
				v1, err := e.create(t, e.user, "base", "30d", zfile{name: "index.html", body: strings.Repeat("y", 200)})
				require.NoError(t, err)
				e.svc.Wait()
				base, kept = v1.Drop, v1.Deploy.ID
				_, err = e.redeploy(t, e.user, base, false, zfile{name: "index.html", body: strings.Repeat("z", 10)})
				require.NoError(t, err)
				e.svc.Wait()
			}

			gap := lifecycletest.NewGap(5 * time.Second)
			defer gap.Stop()
			var orderErr, secondErr error
			secondDone := make(chan struct{})
			secondBody, secondLen := zipBody(t, zfile{name: "index.html", body: strings.Repeat("b", 150)})
			go func() {
				defer close(secondDone)
				defer gap.Done()
				if orderErr = gap.Await(); orderErr != nil {
					return
				}
				_, secondErr = other.Create(ctx, Request{Type: store.TypeSite, Principal: e.user, Slug: "second", Retention: "30d",
					Body: secondBody, ContentLength: secondLen, Source: "api"})
				gap.Done()
				other.Wait()
			}()

			// The hook is after the used figure is read and before the reservation is written, which
			// is the whole of the check's read-write gap. The owner lock is taken before the read.
			atGap := lifecycletest.Once(func() { gap.Reach() })
			e.svc.Store = lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true, AfterDropSumUsedBytesByOwner: atGap})

			body, n := zipBody(t, zfile{name: "index.html", body: strings.Repeat("a", 200)})
			req := Request{Type: store.TypeSite, Principal: e.user, Slug: "first", Retention: "30d", Body: body, ContentLength: n, Source: "api"}
			var firstErr error
			switch first {
			case "create":
				_, firstErr = e.svc.Create(ctx, req)
			case "redeploy":
				_, firstErr = e.svc.Redeploy(ctx, base, req)
			case "publish":
				firstErr = e.svc.Publish(ctx, e.user, base, kept, false)
			}
			e.svc.Wait()
			<-secondDone

			require.True(t, gap.Reached(),
				"the first request has to have reached its quota check inside its transaction; if a fix replaced the read, move this hook to the call it makes instead")
			require.NoError(t, orderErr, "the second upload must not begin before the first request has read the used figure")
			admitted := 0
			for _, err := range []error{firstErr, secondErr} {
				if err == nil {
					admitted++
					continue
				}
				require.ErrorIs(t, err, ErrByteQuota, "a request that failed for any other reason says nothing about the quota")
			}
			require.NotZero(t, admitted, "one of the two has to be admitted: a quota that refuses both is a different defect")
			live, err := e.st.Drops().SumLiveBytesByOwner(ctx, e.user.UserID, "")
			require.NoError(t, err)

			assert.Equal(t, 1, admitted, "both requests were admitted on the same free space")
			assert.LessOrEqual(t, live, int64(300), "and the owner is over the quota that check exists to enforce")
		})
	}
}

// TestAnUploadFinishingInsideTheQuotaCheckIsStillCounted is the Task 3 review's carry-forward. The
// used figure is two things, the live bytes of current deploys and the reservations of pending
// ones, and an upload moves from the second to the first when its flip commits. The flip takes no
// owner lock, so on Postgres it can commit in the middle of another request's check. Read as two
// statements, one before the flip and one after, the upload is in neither: pending when the live
// bytes were summed and live when the reservations were, and the check admits on space it is using.
//
// So the flip is driven to commit inside the check's transaction, right after the check's read, and
// the check must still refuse. The check is called directly rather than through Create, because
// Create's pre-flight outside the transaction would see the pending upload first and refuse there,
// which is right and would leave the check this test is about unexercised.
//
// The hook fires after whichever sum the check makes first. Against a check that reads the live
// bytes and then the reservations in two statements, that puts the flip exactly between them, and
// this test failed there. Against the one statement the check makes now there is no between: the
// statement sees the upload as pending or as live, and either way it counts once.
func TestAnUploadFinishingInsideTheQuotaCheckIsStillCounted(t *testing.T) {
	db := lifecycletest.Postgres(t)
	e := newEnvOn(t, db, 4)
	ctx := context.Background()
	e.svc.MaxLiveBytesPerUser = 300
	other := newService(t, db, e.blob, 4, func() time.Time { return e.now })
	other.MaxLiveBytesPerUser = 300

	// The upload that finishes in the gap, parked in its upload with its 200 bytes reserved.
	release := e.blob.Hold("")
	first, err := e.create(t, e.user, "first", "30d", zfile{name: "index.html", body: strings.Repeat("a", 200)})
	require.NoError(t, err)
	require.NoError(t, e.blob.Arrived(ctx))

	gap := lifecycletest.NewGap(5 * time.Second)
	defer gap.Stop()
	var orderErr error
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer gap.Done()
		if orderErr = gap.Await(); orderErr != nil {
			return
		}
		release()
		e.svc.Wait()
	}()

	atGap := lifecycletest.Once(func() { gap.Reach() })
	hooked := lifecycletest.Wrap(db, lifecycletest.Hooks{InTx: true,
		AfterDropSumLiveBytesByOwner: atGap,
		AfterDropSumUsedBytesByOwner: atGap})
	checkErr := hooked.Tx(ctx, func(tx store.Store) error {
		_, err := other.checkLimits(ctx, tx, e.user, charge{ownerID: e.user.UserID, bytes: 150, countBytes: true}, true)
		return err
	})
	<-finished

	require.True(t, gap.Reached(), "the check has to have read the used figure; if it reads through another call, hook that one")
	require.NoError(t, orderErr, "the upload must not finish before the check has read")
	d, err := e.st.Deploys().Get(ctx, first.Deploy.ID)
	require.NoError(t, err)
	require.Equal(t, store.DeployLive, d.Status, "the upload has to have finished for its bytes to have moved")

	requireQuotaRefusal(t, checkErr, 300, 200)
}

// TestAQuotaLoweredDuringAdmissionIsTheOneApplied is the final review's F1. A member's stored limit
// is lowered while one of that member's uploads is being admitted, and the lower limit has to be
// the one the admission decides on. A writer of a member's stored limits writes inside a transaction
// behind the member's owner lock, the same lock the admission takes, so the two serialise only if
// the admission reads the limit after it has the lock. It used to read it before: on Postgres it
// read the old committed figure, waited for the lock, and admitted against that figure once the
// change had committed. And when the old figure was unlimited it took no lock at all, and admitted
// in the middle of the change.
//
// The change here is such a writer's transaction written out: the lock, the read and the write, and
// then the gap before the commit. The package's tests read the stored limits through the member
// resolver main_test.go registers. The
// admission is the other operation, a whole Create, Redeploy or Publish, scheduled independently and
// waited for with a bound. A fix that serialises the two spends that bound by design, since the
// admission waits at the lock for the change to commit. So the subtests run in parallel, each on a
// schema and a member of its own.
//
// Every transactional admission path is covered against the byte limit, from a finite limit and from
// unlimited, and Create against the drop limit as well, which is the one path that counts drops.
// What is asserted is that the admission was refused by the limit the change wrote.
func TestAQuotaLoweredDuringAdmissionIsTheOneApplied(t *testing.T) {
	type tc struct {
		path  string // create, redeploy or publish
		limit string // bytes or drops
		from  string // finite or unlimited
	}
	var cases []tc
	for _, from := range []string{"finite", "unlimited"} {
		for _, path := range []string{"create", "redeploy", "publish"} {
			cases = append(cases, tc{path, "bytes", from})
		}
		cases = append(cases, tc{"create", "drops", from})
	}
	for _, c := range cases {
		t.Run(c.path+"/"+c.limit+"/"+c.from, func(t *testing.T) {
			t.Parallel()
			db := lifecycletest.Postgres(t)
			e := newEnvOn(t, db, 4)
			ctx := context.Background()
			e.svc.MaxLiveBytesPerUser, e.svc.MaxDropsPerUser = 0, 0

			// The member's standing before the change: a drop with a kept 200 byte version behind a
			// live 10 byte one, which a redeploy or a publish writes to and a create counts.
			v1, err := e.create(t, e.user, "base", "30d", zfile{name: "index.html", body: strings.Repeat("y", 200)})
			require.NoError(t, err)
			e.svc.Wait()
			base, kept := v1.Drop, v1.Deploy.ID
			_, err = e.redeploy(t, e.user, base, false, zfile{name: "index.html", body: strings.Repeat("z", 10)})
			require.NoError(t, err)
			e.svc.Wait()

			// The limit before and after. Finite starts well above what the request needs; unlimited
			// is no stored limit over an instance with no limit. After is below what the request needs:
			// 100 bytes against a 200 byte version, or one drop for a member who already has one.
			before := &store.Quota{UserID: e.user.UserID}
			after := &store.Quota{UserID: e.user.UserID}
			switch c.limit {
			case "bytes":
				if c.from == "finite" {
					before.MaxLiveBytes = ptr(int64(1_000_000))
				}
				after.MaxLiveBytes = ptr(int64(100))
			case "drops":
				if c.from == "finite" {
					before.MaxDrops = ptr(5)
				}
				after.MaxDrops = ptr(1)
			}
			require.NoError(t, db.Quotas().Set(ctx, before))

			gap := lifecycletest.NewGap(5 * time.Second)
			defer gap.Stop()
			var orderErr, admitErr error
			admitted := make(chan struct{})
			body, n := zipBody(t, zfile{name: "index.html", body: strings.Repeat("a", 200)})
			go func() {
				defer close(admitted)
				defer gap.Done()
				if orderErr = gap.Await(); orderErr != nil {
					return
				}
				req := Request{Type: store.TypeSite, Principal: e.user, Slug: "second", Retention: "30d", Body: body, ContentLength: n, Source: "api"}
				switch c.path {
				case "create":
					_, admitErr = e.svc.Create(ctx, req)
				case "redeploy":
					_, admitErr = e.svc.Redeploy(ctx, base, req)
				case "publish":
					admitErr = e.svc.Publish(ctx, e.user, base, kept, false)
				}
				gap.Done()
				e.svc.Wait()
			}()

			// The writer's transaction, stopped after its write and before its commit.
			changeErr := db.Tx(ctx, func(tx store.Store) error {
				if err := tx.Drops().LockOwner(ctx, e.user.UserID); err != nil {
					return err
				}
				if _, err := tx.Quotas().Get(ctx, e.user.UserID); err != nil {
					return err
				}
				if err := tx.Quotas().Set(ctx, after); err != nil {
					return err
				}
				gap.Reach()
				return nil
			})
			<-admitted

			require.True(t, gap.Reached(), "the change has to have written the lower limit inside its transaction")
			require.NoError(t, orderErr, "the admission must not begin before the change holds the lock")
			require.NoError(t, changeErr)
			switch c.limit {
			case "bytes":
				// A new drop counts the base drop's 10 live bytes; a redeploy or a publish of the base
				// drop replaces them, so it counts nothing else.
				used := int64(0)
				if c.path == "create" {
					used = 10
				}
				requireQuotaRefusal(t, admitErr, 100, used)
			case "drops":
				require.ErrorIs(t, admitErr, ErrDropLimit)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
