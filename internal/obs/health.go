package obs

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// probeTimeout bounds one readiness probe, so a hung dependency cannot hold the endpoint open.
const probeTimeout = 5 * time.Second

// Health serves liveness and cached readiness.
type Health struct {
	ready func(ctx context.Context) error
	ttl   time.Duration
	mu    sync.Mutex
	at    time.Time
	err   error
}

// NewHealth wraps a readiness probe and caches its result for ttl.
func NewHealth(ready func(ctx context.Context) error, ttl time.Duration) *Health {
	return &Health{ready: ready, ttl: ttl}
}

func (h *Health) Healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(200)
	_, _ = w.Write([]byte("ok\n"))
}

func (h *Health) Readyz(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	// The zero at is older than any ttl, so the first request always probes. Holding the lock
	// across the probe collapses a burst into one call and keeps at and err consistent.
	if time.Since(h.at) > h.ttl {
		// The probe result is cached and served to every caller, so it must not depend on this
		// one client staying connected: a caller who hangs up mid-probe would otherwise cache
		// context canceled as "not ready" for the whole ttl. probeTimeout still bounds the call.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), probeTimeout)
		h.err = h.ready(ctx)
		cancel()
		h.at = time.Now()
	}
	err := h.err
	h.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready: " + err.Error() + "\n"))
		return
	}
	w.WriteHeader(200)
	_, _ = w.Write([]byte("ready\n"))
}
