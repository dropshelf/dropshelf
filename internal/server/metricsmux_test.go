package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func getOn(h http.Handler, path string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
	return rr
}

var stubMetrics = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("metrics")) })

func TestMetricsMuxPprofOff(t *testing.T) {
	mux := metricsMux(stubMetrics, false)
	require.Equal(t, 200, getOn(mux, "/metrics").Code)
	for _, path := range []string{"/debug/pprof/", "/debug/pprof/heap", "/debug/pprof/profile", "/debug/pprof/cmdline"} {
		require.Equal(t, 404, getOn(mux, path).Code, path)
	}
}

func TestMetricsMuxPprofOn(t *testing.T) {
	mux := metricsMux(stubMetrics, true)
	require.Equal(t, 200, getOn(mux, "/metrics").Code)

	index := getOn(mux, "/debug/pprof/")
	require.Equal(t, 200, index.Code)
	require.Contains(t, index.Body.String(), "Types of profiles available")

	heap := getOn(mux, "/debug/pprof/heap")
	require.Equal(t, 200, heap.Code)
	require.NotZero(t, heap.Body.Len(), "a heap profile is a non-empty body")

	require.Equal(t, 200, getOn(mux, "/debug/pprof/cmdline").Code)
}

// TestPprofFollowsTheConfiguration pins the wiring: the key decides what the metrics listener
// serves, and the main listener, which the ingress reaches, serves no profile under either value.
func TestPprofFollowsTheConfiguration(t *testing.T) {
	off := buildApp(t, devConfig(t))
	require.Equal(t, 404, getOn(off.MetricsHandler(), "/debug/pprof/").Code)

	cfg := devConfig(t)
	cfg.Server.Pprof = true
	on := buildApp(t, cfg)
	require.Equal(t, 200, getOn(on.MetricsHandler(), "/debug/pprof/").Code)
	for _, app := range []*App{off, on} {
		for _, host := range []string{"drop.localhost:8080", "anything.drop.localhost:8080"} {
			rr := do(app.Handler(), "GET", host, "/debug/pprof/", nil, nil)
			require.NotContains(t, rr.Body.String(), "Types of profiles available", host)
			heap := do(app.Handler(), "GET", host, "/debug/pprof/heap", nil, nil)
			require.NotEqual(t, "application/octet-stream", heap.Header().Get("Content-Type"), host)
		}
	}
}
