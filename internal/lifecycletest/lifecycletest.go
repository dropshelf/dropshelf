// Package lifecycletest is the instrument for the lifecycle races this repository's transactional
// premises rest on. It puts one operation's commit inside another operation's read-write gap in a
// deterministic order, on timing that is not, so that a defect of that class is a failing test
// rather than an argument about a window nobody can reach. NewGap says what that distinction costs
// a test and what a test has to assert for its pass to mean anything.
//
// Every defect of this class found on this branch was found by reading code, and the reason is that
// the only concurrency the suites exercised was SQLite's, which serialises writers at BEGIN.
//
// Nothing here is new. It generalises the technique internal/api/retention_test.go used to
// demonstrate the lost update that SiteRepo.SetRetention now exists to prevent, which is the one
// that worked, and it is the one home for the near-copies three packages had grown of its halves:
//
//   - HeldBlob parks a deploy where a real one spends its time, between the pending row a request
//     answers 202 with and the flip that points the site at it.
//   - Wrap fires a callback at a named store call, which is how a test commits the other operation
//     at the exact point the operation under test has read a row and not yet written it.
//
// Determinism is the requirement, and it has two halves. The interleaving has to happen, which is
// why a hook fires inside a call the code under test makes rather than after a delay a loaded
// machine can outrun, and why every test built on this asserts the state that proves it happened.
// And the interleaving has to be the one the finding describes, which is what Hooks.InTx is for: a
// read-write gap on Postgres is inside a transaction, so a hook that fired outside one would
// demonstrate something else.
//
// Passing on the correct fix is the second requirement, and it is as much the point as the first: a
// test that hangs on the fix its own finding recommends costs the next dispatch its time and teaches
// it to distrust the instrument. Gap is what that takes. It runs the second operation on a schedule
// of its own and bounds the wait, so a fix that serialises the two completes instead of deadlocking,
// and a test's assertions are written about the outcome rather than about which writer won.
//
// KnownFailing is how a test that reproduces a defect nobody has fixed yet stays in the suite
// without blocking it. Read its comment before adding another.
package lifecycletest

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Barrier is the one-shot rendezvous every hold in this package is built from, and it is a barrier
// rather than a sleep: a rendezvous is not timing, so a loaded machine changes how long a test
// takes and never what it observes. Gap's bound is the one place this package does depend on a
// duration, and NewGap says what that dependence is and what it cannot be told apart from.
//
// Wait parks whoever reaches it. Release lets them all through. Arrived is the other direction, for
// the side that has to know the first operation is genuinely stopped before it drives the second.
//
// A Release that lands before any Wait is not a lost wakeup: the barrier opens for good, so a Wait
// arriving afterwards returns at once. That is what makes it safe to release a hold whose Put the
// deploy goroutine may not have reached yet.
type Barrier struct {
	arrived     chan struct{}
	open        chan struct{}
	arrivedOnce sync.Once
	openOnce    sync.Once
	reached     atomic.Bool
}

func NewBarrier() *Barrier {
	return &Barrier{arrived: make(chan struct{}), open: make(chan struct{})}
}

// Wait parks until Release, or until ctx is done, which it reports rather than swallows. The
// production code a barrier is planted in has a context for a reason: a held deploy that a shutdown
// cancels has to give up here, exactly as it would against a blob store that honours its context.
//
// Cancellation wins over an open barrier, and that is not a preference between two ready cases: it
// is the whole of what Gap.Stop is for. Stop cancels and then releases both barriers, so after it
// both channels are ready and a select would pick between them at random. A waiter arriving then
// would succeed half the time, and what it would go on to do is run the second operation against a
// store whose cleanup is dropping the schema. So the open case reports ctx.Err(), which is nil on
// every path where nothing was cancelled and is the reason Stop's order means anything.
func (b *Barrier) Wait(ctx context.Context) error {
	b.reached.Store(true)
	b.arrivedOnce.Do(func() { close(b.arrived) })
	select {
	case <-b.open:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Arrived blocks until something has parked at the barrier, so the test driving the second operation
// knows the first one is stopped rather than merely started.
func (b *Barrier) Arrived(ctx context.Context) error {
	select {
	case <-b.arrived:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Release opens the barrier, for everyone parked at it and everyone who reaches it later. Calling it
// more than once is harmless, which is what lets a test defer it and release it by hand as well.
func (b *Barrier) Release() { b.openOnce.Do(func() { close(b.open) }) }

// Reached reports whether anything ever parked here. It is the witness a test asserts on so that it
// cannot pass because the interleaving it is about never happened.
func (b *Barrier) Reached() bool { return b.reached.Load() }

// Gap is a read-write gap held open for another operation to commit inside, and it is what a test
// for a race needs in order to do both of the things such a test has to do: fail on the defect, and
// pass on the correct fix.
//
// One operation runs to its gap and stops there. The other is scheduled independently and commits
// inside it. The ordering is a rendezvous rather than a sleep, so the defect reproduces on a loaded
// machine exactly as it does on an idle one, and the second operation cannot start early.
//
// The bound is the other half, and it is what a fix needs. A correct fix may be one that stops the
// second operation from getting in at all, by taking a lock the first operation holds, and two
// operations each waiting for the other would then hang for ever: the test would have to be debugged
// before the code could be. So the side inside the gap gives up after the bound and finishes. The
// fix serialises the two, which is what it is for, and the test completes and reports on the outcome
// instead of hanging.
//
// What the bound is and is not a guarantee of is in NewGap's comment, and it is worth reading before
// writing a test on this: the ordering here is a rendezvous, and the bound is the one duration the
// package depends on.
type Gap struct {
	open        *Barrier
	filled      *Barrier
	ctx         context.Context
	cancel      context.CancelFunc
	entered     atomic.Bool
	interleaved atomic.Bool
}

// NewGap returns a gap whose held side waits at most bound for the other operation. Stop it when the
// test ends, so nothing is left parked if it returns early.
//
// The bound is this package's one dependence on a duration, and it is worth being precise about what
// it can and cannot distinguish. Reaching it means the other operation did not get into the gap
// within bound, and there are two reasons for that: a fix serialised the two, which is the fix
// working, or the other operation stalled on something unrelated, which is a fault. The bound cannot
// tell those apart, and a test that reaches it reports on the outcome either way, so the fault would
// show up as whichever assertion the stalled operation failed to satisfy rather than as a timeout.
//
// What keeps that from mattering is the size of it relative to the work inside a gap, which is a
// handful of indexed row writes on a local backend: a caller passes seconds where the work is
// milliseconds. Raising it further trades one improbable misreport for slower runs on every fix that
// does serialise, since those spend the whole bound by design, and two of the tests in this
// repository now do. So it stays generous rather than long, and this comment rather than the number
// is the correction.
//
// What it is not is a guarantee, and this comment has twice said otherwise. On a head that has the
// defect the other operation only has to commit a handful of indexed row writes, so reaching the
// bound there takes an unrelated scheduling or backend delay, and that is possible rather than
// impossible: what it produces is the two operations serialised instead of interleaved, which is a
// defective head passing its own reproduction. So the ordering here is deterministic and the timing
// is not. The witness against a pass of that kind is Interleaved, which a test that has to establish
// the defect is reachable asserts rather than branches on, and Reached, which says the hook fired at
// all. A test that only branches on Interleaved is choosing to pass either way, and on a defective
// head that is a residual risk it is accepting.
func NewGap(bound time.Duration) *Gap {
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	return &Gap{open: NewBarrier(), filled: NewBarrier(), ctx: ctx, cancel: cancel}
}

// Reach is what a hook inside the operation under test calls. It announces that the operation is in
// its gap, waits there for the other one, and reports whether the other one got in.
func (g *Gap) Reach() bool {
	g.entered.Store(true)
	g.open.Release()
	in := g.filled.Wait(g.ctx) == nil
	g.interleaved.Store(in)
	return in
}

// Await blocks until the operation under test is inside its gap, and reports an error when it never
// arrived within the bound. The other operation calls it so that it cannot run early: an error here
// means the test established nothing, not that the fix works.
func (g *Gap) Await() error { return g.open.Wait(g.ctx) }

// Done says the other operation is finished with the gap, and lets the held side out. It is safe to
// call more than once, so a test can defer it and call it at the exact point it means as well.
func (g *Gap) Done() { g.filled.Release() }

// Reached reports whether the operation under test ever announced its gap, which is to say whether
// the hook fired at all. It is the witness a test asserts on *testing.T: a hook that stopped firing
// has to be a red test rather than a pass.
func (g *Gap) Reached() bool { return g.entered.Load() }

// Interleaved reports whether the other operation committed inside the gap. That is what a head
// carrying the defect does. A fix that serialises the two makes it false, and that is the fix
// working rather than a failure, so what a test asserts then is the outcome and not this.
func (g *Gap) Interleaved() bool { return g.interleaved.Load() }

// Stop drops the bound and then releases both sides, and the order is the point. A test that
// returns early is a test that has already failed, and its cleanup runs next: that cleanup drops the
// schema the operations are working against. Cancelling first makes Await report an error, so a
// second operation that had not started does not start at all. Releasing first would let it run
// against a store being torn down and report that instead of the failure the test came with.
//
// The order alone is not enough, and this is the second attempt at it: both channels are ready once
// this has returned, so it takes Barrier.Wait preferring cancellation for a late waiter to see the
// cancellation rather than the release. The two halves are one mechanism, and the test for it is
// TestALateAwaitAfterStopIsRefused.
func (g *Gap) Stop() {
	g.cancel()
	g.filled.Release()
	g.open.Release()
}

// Once wraps fn so that it runs at most once, however many times the call it hangs off is made. A
// hook fires at a call site production reaches more than once, and what a test wants is the first
// one.
func Once(fn func()) func() {
	var o sync.Once
	return func() { o.Do(fn) }
}

// OnceWith is Once for a hook that carries the value the call was made with.
func OnceWith[T any](fn func(T)) func(T) {
	var o sync.Once
	return func(v T) { o.Do(func() { fn(v) }) }
}
