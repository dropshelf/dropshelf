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
