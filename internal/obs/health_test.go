package obs

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadyzCachesResult(t *testing.T) {
	calls := 0
	var fail error
	h := NewHealth(func(ctx context.Context) error { calls++; return fail }, 50*time.Millisecond)

	rr := httptest.NewRecorder()
	h.Readyz(rr, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 200, rr.Code)
	h.Readyz(httptest.NewRecorder(), httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 1, calls, "second call within ttl is served from cache")

	time.Sleep(60 * time.Millisecond)
	fail = errors.New("blob: unreachable")
	rr = httptest.NewRecorder()
	h.Readyz(rr, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 503, rr.Code)
	require.Contains(t, rr.Body.String(), "blob: unreachable")
	require.Equal(t, 2, calls)

	rr = httptest.NewRecorder()
	h.Healthz(rr, httptest.NewRequest("GET", "/healthz", nil))
	require.Equal(t, 200, rr.Code)
}

func TestReadyzRecoversAfterTTL(t *testing.T) {
	fail := errors.New("store: unreachable")
	h := NewHealth(func(ctx context.Context) error { return fail }, 20*time.Millisecond)

	rr := httptest.NewRecorder()
	h.Readyz(rr, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 503, rr.Code, "the first probe is never served from an empty cache")

	fail = nil
	time.Sleep(30 * time.Millisecond)
	rr = httptest.NewRecorder()
	h.Readyz(rr, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 200, rr.Code, "a failure must not stick past the ttl")
}

func TestReadyzIgnoresClientDisconnect(t *testing.T) {
	calls := 0
	// A probe that a live dependency would satisfy: it only fails if its own context is done.
	h := NewHealth(func(ctx context.Context) error { calls++; return ctx.Err() }, 50*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "/readyz", nil).WithContext(ctx)

	rr := httptest.NewRecorder()
	h.Readyz(rr, req)
	require.Equal(t, 200, rr.Code, "a client hanging up must not cancel the probe")
	require.Equal(t, 1, calls)

	rr = httptest.NewRecorder()
	h.Readyz(rr, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 200, rr.Code, "the next caller must not be served a poisoned cache")
	require.Equal(t, 1, calls, "the cached result still stands for the ttl")
}

func TestReadyzDuringShutdown(t *testing.T) {
	probes := 0
	h := NewHealth(func(context.Context) error { probes++; return nil }, time.Minute)
	rr := httptest.NewRecorder()
	h.Readyz(rr, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 200, rr.Code)
	h.SetShuttingDown()
	rr = httptest.NewRecorder()
	h.Readyz(rr, httptest.NewRequest("GET", "/readyz", nil))
	require.Equal(t, 503, rr.Code)
	require.Contains(t, rr.Body.String(), "shutting down")
	require.Equal(t, 1, probes, "no probe while shutting down")
	rr = httptest.NewRecorder()
	h.Healthz(rr, httptest.NewRequest("GET", "/healthz", nil))
	require.Equal(t, 200, rr.Code, "liveness stays green: the process is alive and draining")
}
