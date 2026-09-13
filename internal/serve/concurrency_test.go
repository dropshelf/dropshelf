package serve

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// runFetchesOnceUnderConcurrency is the concurrency exercise both serving caches need to prove the
// same claim: many rounds of many callers released together on one cold key per round, each round
// checking that the key was fetched from the backing store exactly once however the callers
// interleaved. The object cache's half of this claim moved to internal/diskcache with the cache
// itself; the manifest cache is the one caller left here, and the runner stays because the exercise
// is the same. get performs one round's fetch against the cache under test and reports whether the
// result was the one expected,
// and gets reports how many times the backing store's Get has been called so far. Everything the two
// callers need to differ on, the cache under test, how a fetch is counted, and what a correct result
// looks like, lives in those two callbacks; the rounds, the caller count, the release synchronisation
// and the failure reporting are the same exercise either way and live here once.
//
// Detection here is probabilistic, not deterministic. It depends on the runtime descheduling a caller
// between its cache read and the flight it then enters, which needs more than one processor to happen
// at all: at GOMAXPROCS=1 a caller is never preempted in that narrow a window, so a build missing the
// fix still passes every single-processor run, and even at two or more processors the mutation is a
// matter of likelihood rather than certainty. A clean run of a build without the fix at GOMAXPROCS=1
// is not evidence the fix is unnecessary; see the flight report's mutation table for measured rates.
func runFetchesOnceUnderConcurrency(t *testing.T, gets func() int32, get func(round int) error) {
	t.Helper()
	const rounds, callers = 200, 24
	for r := 0; r < rounds; r++ {
		// The callers wait on one channel and are released together, which puts them all in the cache
		// read at the same moment and leaves some of them arriving at the flight after it is over.
		release := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < callers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-release
				if err := get(r); err != nil {
					t.Errorf("round %d: %v", r, err)
				}
			}()
		}
		close(release)
		wg.Wait()
	}
	require.Equal(t, int32(rounds), gets(), "one bucket Get per key, however the callers interleaved")
}
