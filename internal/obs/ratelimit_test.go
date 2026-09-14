package obs

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLogLimiterPassesOnePerKeyPerIntervalAndCountsTheRest(t *testing.T) {
	now := time.Unix(1_757_030_400, 0)
	l := newLogLimiter(5*time.Second, func() time.Time { return now })

	ok, suppressed := l.Allow("open")
	require.True(t, ok, "the first event for a key always passes")
	require.Zero(t, suppressed)

	now = now.Add(time.Second)
	ok, _ = l.Allow("open")
	require.False(t, ok)
	now = now.Add(time.Second)
	ok, _ = l.Allow("open")
	require.False(t, ok)

	// Another key is its own window.
	ok, suppressed = l.Allow("fill")
	require.True(t, ok)
	require.Zero(t, suppressed)

	now = now.Add(3 * time.Second) // five seconds after the first open
	ok, suppressed = l.Allow("open")
	require.True(t, ok, "the window has lapsed")
	require.Equal(t, 2, suppressed, "the line that passes carries the count of what was dropped")

	now = now.Add(time.Second)
	ok, suppressed = l.Allow("open")
	require.False(t, ok)
	require.Zero(t, suppressed, "a dropped event reports nothing; the count travels with the next line that passes")
}

func TestLogLimiterBoundsItsMemoryAcrossDistinctKeys(t *testing.T) {
	now := time.Unix(1_757_030_400, 0)
	l := newLogLimiter(5*time.Second, func() time.Time { return now })
	for i := 0; i < logLimiterMaxKeys; i++ {
		ok, _ := l.Allow("key-" + strconv.Itoa(i))
		require.True(t, ok)
	}
	require.Len(t, l.last, logLimiterMaxKeys)

	// Inside the window nothing can be pruned, so one more key grows the map by one.
	ok, _ := l.Allow("late")
	require.True(t, ok)
	require.Len(t, l.last, logLimiterMaxKeys+1)

	// Once the window lapses, the next key over the cap prunes every lapsed one.
	now = now.Add(5 * time.Second)
	ok, _ = l.Allow("later")
	require.True(t, ok)
	require.Len(t, l.last, 1, "everything whose window lapsed was forgotten")
	_, has := l.last["later"]
	require.True(t, has)
}
