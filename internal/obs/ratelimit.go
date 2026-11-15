package obs

import (
	"sync"
	"time"
)

// logLimiterMaxKeys is the pruning threshold for open-ended keys, such as a digest mismatch keyed
// by its own message. At or above it, an event for a new key first prunes keys whose window has
// lapsed, keeping the map near the number of distinct keys seen within an interval, not a hard cap.
const logLimiterMaxKeys = 1024

// LogLimiter passes at most one event per key per interval, and tells the caller how many events for
// that key it dropped since the last one it passed, so a fault that fires on every request becomes
// one line carrying a count rather than a line per request. Safe for concurrent use.
type LogLimiter struct {
	mu       sync.Mutex
	interval time.Duration
	now      func() time.Time
	last     map[string]time.Time
	dropped  map[string]int
}

// NewLogLimiter returns a limiter that passes one event per key per interval.
func NewLogLimiter(interval time.Duration) *LogLimiter {
	return newLogLimiter(interval, time.Now)
}

func newLogLimiter(interval time.Duration, now func() time.Time) *LogLimiter {
	return &LogLimiter{interval: interval, now: now, last: make(map[string]time.Time), dropped: make(map[string]int)}
}

// Allow reports whether an event for key may be written now and, when it may, how many events for key
// were dropped since the previous one that was written. The first event for a key always passes.
func (l *LogLimiter) Allow(key string) (ok bool, suppressed int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if last, seen := l.last[key]; seen && now.Sub(last) < l.interval {
		l.dropped[key]++
		return false, 0
	}
	if len(l.last) >= logLimiterMaxKeys {
		l.prune(now)
	}
	l.last[key] = now
	suppressed = l.dropped[key]
	delete(l.dropped, key)
	return true, suppressed
}

// prune forgets every key whose window has lapsed. A key that is forgotten passes its next event as a
// first event, which is the same answer the window would have given.
func (l *LogLimiter) prune(now time.Time) {
	for k, last := range l.last {
		if now.Sub(last) >= l.interval {
			delete(l.last, k)
			delete(l.dropped, k)
		}
	}
}
