package lifecycletest

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// attempts is how many times a case that would be a coin toss without its fix is repeated. A select
// with two ready cases picks uniformly, so one run of such a case catches the defect half the time
// and a suite that only ran it once would be a flake rather than a test. This many makes a miss
// impossible in any practical sense while costing nothing: every iteration is two channel closes.
const attempts = 200

// A late Await must be refused, and this is the test the correction to Stop needed and did not have.
// Stop is what a test defers so that nothing is left parked when it returns early, and a test that
// returns early has already failed: its cleanup drops the schema next, so a second operation that
// had not started must not start against a store being torn down. Cancelling before releasing is
// half of that. The other half is Barrier.Wait, which had both channels ready after Stop and picked
// between them, so the waiter this exists to refuse still got through one time in two.
func TestALateAwaitAfterStopIsRefused(t *testing.T) {
	for range attempts {
		g := NewGap(5 * time.Second)
		g.Stop()
		require.Error(t, g.Await(), "an operation reaching the gap after Stop must be told the gap is over")
	}
}

// The same for the held side, which is the other end of the same gap: a hook that reaches its gap
// after Stop reports that the other operation did not get in, rather than reporting an interleaving
// that never happened.
func TestAReachAfterStopReportsNoInterleaving(t *testing.T) {
	for range attempts {
		g := NewGap(5 * time.Second)
		g.Stop()
		require.False(t, g.Reach(), "the other operation cannot have committed inside a gap that is over")
		require.True(t, g.Reached(), "the hook still fired, and a test asserts that separately")
		require.False(t, g.Interleaved())
	}
}

// And the ordinary path is unchanged, which is what says the fix above is a preference between two
// ready cases and not a barrier that stopped opening. Both directions: a Wait that arrives first and
// one that arrives after the release.
func TestBarrierWaitSucceedsWhenNothingWasCancelled(t *testing.T) {
	ctx := context.Background()

	early := NewBarrier()
	done := make(chan error, 1)
	go func() { done <- early.Wait(ctx) }()
	require.NoError(t, early.Arrived(ctx))
	early.Release()
	require.NoError(t, <-done, "a waiter parked at the barrier is let through by Release")

	late := NewBarrier()
	late.Release()
	require.NoError(t, late.Wait(ctx), "and a barrier that is already open lets a later waiter straight through")
}

// A gap the other operation does get into still reports the interleaving, which is the case every
// reproduction in this repository is built on.
func TestAGapTheOtherOperationGetsIntoInterleaves(t *testing.T) {
	g := NewGap(5 * time.Second)
	defer g.Stop()

	in := make(chan bool, 1)
	go func() { in <- g.Reach() }()
	require.NoError(t, g.Await(), "the other operation waits for the gap rather than running early")
	g.Done()
	require.True(t, <-in)
	require.True(t, g.Interleaved())
}

// A bound that expires is a fix serialising the two operations, and what that has to do is finish
// rather than hang: the held side gives up its wait and the test reports on the outcome. This is the
// property the whole suite depends on for a test to survive its own fix.
func TestAGapWhoseBoundExpiresLetsTheHeldSideOut(t *testing.T) {
	g := NewGap(20 * time.Millisecond)
	defer g.Stop()
	require.False(t, g.Reach(), "nothing came into the gap, so there was no interleaving")
	require.True(t, g.Reached())
}
