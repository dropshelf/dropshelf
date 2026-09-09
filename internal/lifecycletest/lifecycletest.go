// Package lifecycletest is the instrument for the lifecycle races this repository's transactional
// premises rest on. It puts one operation's commit inside another operation's read-write gap,
// deterministically, so that a defect of that class is a failing test rather than an argument about
// a window nobody can reach. Every defect of this class found on this branch was found by reading
// code, and the reason is that the only concurrency the suites exercised was SQLite's, which
// serialises writers at BEGIN.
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
// KnownFailing is how a test that reproduces a defect nobody has fixed yet stays in the suite
// without blocking it. Read its comment before adding another.
package lifecycletest

import (
	"context"
	"sync"
	"sync/atomic"
)

// Barrier is the one-shot rendezvous every hold in this package is built from, and it is a barrier
// rather than a sleep: nothing here is timing, so a loaded machine changes how long a test takes
// and never what it observes.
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
func (b *Barrier) Wait(ctx context.Context) error {
	b.reached.Store(true)
	b.arrivedOnce.Do(func() { close(b.arrived) })
	select {
	case <-b.open:
		return nil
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
