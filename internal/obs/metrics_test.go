package obs

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
)

// labelsOf gathers the registry and returns metric family name to label names, so a rename or a
// changed label set fails here rather than in a dashboard. It reads the server's own families only:
// the go_ and process_ families belong to the client library's collectors, which name them, and
// which ones exist depends on the Go version and the operating system.
func labelsOf(t *testing.T, m *Metrics) map[string][]string {
	t.Helper()
	families, err := m.reg.Gather()
	require.NoError(t, err)
	out := make(map[string][]string, len(families))
	for _, f := range families {
		if !strings.HasPrefix(f.GetName(), "dropshelf_") {
			continue
		}
		var names []string
		for _, l := range f.GetMetric()[0].GetLabel() {
			names = append(names, l.GetName())
		}
		out[f.GetName()] = names
	}
	return out
}

func TestMetricsNamesAndLabels(t *testing.T) {
	m := NewMetrics(nil)

	h := m.HTTP("drop", func(r *http.Request) string { return "drop" })(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/missing", nil))
	require.Equal(t, 404, rr.Code)

	m.ObserveBlob("get", 3*time.Millisecond, errors.New("timeout"))
	m.CacheHit("object")
	m.CacheMiss("object")
	m.CacheError("object", "fill")
	m.SetCacheSize("manifest", 1024, 7)
	m.DeployStarted()
	m.DeployFinished("live", "web", 2*time.Second)
	m.SetDropsLive(map[string]int{"site": 3})
	m.ReaperProcessed("expire", 2)
	m.ReaperError()
	m.ReaperRan(time.Unix(1757030400, 0))
	m.PlatformSubscribers(2)
	m.PlatformEvent("change")
	m.PlatformReplayBytes(512)
	m.PlatformEviction()
	m.PlatformOverflow()
	m.PlatformListenerUp(true)
	m.PlatformReconnect()
	m.PlatformLag(20 * time.Millisecond)
	m.PlatformNotifyQueue(0.01)
	m.PlatformWrite("create", "ok")
	m.PlatformRefusal(507)
	m.ConnectorRun("sales", "ok", 120*time.Millisecond)
	m.ConnectorCacheHit("sales")
	m.ConnectorInFlight("sales", 1)

	got := labelsOf(t, m)
	want := map[string][]string{
		"dropshelf_blob_op_duration_seconds":           {"op"},
		"dropshelf_blob_op_errors_total":               {"op"},
		"dropshelf_blob_ops_total":                     {"op"},
		"dropshelf_build_info":                         {"commit", "version"},
		"dropshelf_cache_bytes":                        {"cache"},
		"dropshelf_cache_errors_total":                 {"cache", "op"},
		"dropshelf_cache_hits_total":                   {"cache"},
		"dropshelf_cache_misses_total":                 {"cache"},
		"dropshelf_cache_objects":                      {"cache"},
		"dropshelf_deploy_duration_seconds":            nil,
		"dropshelf_deploys_in_flight":                  nil,
		"dropshelf_deploys_total":                      {"source", "status"},
		"dropshelf_http_request_duration_seconds":      {"host_class", "route"},
		"dropshelf_http_requests_total":                {"code", "host_class", "method"},
		"dropshelf_platform_db_refusals_total":         {"status"},
		"dropshelf_platform_db_writes_total":           {"op", "result"},
		"dropshelf_platform_asset_bytes_total":         nil,
		"dropshelf_platform_event_lag_seconds":         nil,
		"dropshelf_platform_events_total":              {"type"},
		"dropshelf_platform_listener_reconnects_total": nil,
		"dropshelf_platform_listener_up":               nil,
		"dropshelf_platform_notify_queue_usage":        nil,
		"dropshelf_platform_replay_bytes":              nil,
		"dropshelf_platform_replay_evictions_total":    nil,
		"dropshelf_platform_subscriber_overflow_total": nil,
		"dropshelf_platform_subscribers":               nil,
		"dropshelf_reaper_errors_total":                nil,
		"dropshelf_reaper_last_run_timestamp":          nil,
		"dropshelf_reaper_processed_total":             {"step"},
		"dropshelf_drops_live":                         {"type"},
		"dropshelf_connector_runs_total":               {"result", "source"},
		"dropshelf_connector_run_duration_seconds":     {"source"},
		"dropshelf_connector_cache_hits_total":         {"source"},
		"dropshelf_connector_runs_in_flight":           {"source"},
	}
	require.Equal(t, want, got)
}

func TestMetricsCacheErrorCountsByCacheAndOperation(t *testing.T) {
	m := NewMetrics(nil)
	m.CacheError("object", "fill")
	m.CacheError("object", "fill")
	m.CacheError("object", "open")
	m.CacheError("object", "evict")
	m.CacheError("manifest", "fill")

	body := scrape(t, m)
	require.Contains(t, body, "# TYPE dropshelf_cache_errors_total counter\n")
	require.Contains(t, body, "dropshelf_cache_errors_total{cache=\"object\",op=\"fill\"} 2\n")
	require.Contains(t, body, "dropshelf_cache_errors_total{cache=\"object\",op=\"open\"} 1\n")
	require.Contains(t, body, "dropshelf_cache_errors_total{cache=\"object\",op=\"evict\"} 1\n")
	require.Contains(t, body, "dropshelf_cache_errors_total{cache=\"manifest\",op=\"fill\"} 1\n")
}

func TestMetricsHTTPRecordsCodeAndRoute(t *testing.T) {
	m := NewMetrics(prometheus.NewRegistry())
	mw := m.HTTP("control", func(r *http.Request) string { return r.Pattern })

	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/drops/{slug}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	h := mw(mux)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/drops/foo", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/drops/bar", nil))

	odd := httptest.NewRequest("GET", "/api/v1/drops/foo", nil)
	odd.Method = "FROBNICATE"
	h.ServeHTTP(httptest.NewRecorder(), odd)

	body := scrape(t, m)
	require.Contains(t, body, `dropshelf_http_requests_total{code="200",host_class="control",method="GET"} 2`)
	require.Contains(t, body, `dropshelf_http_requests_total{code="405",host_class="control",method="other"} 1`,
		"an arbitrary method token is folded into one label value")
	require.NotContains(t, body, "FROBNICATE")
	require.Contains(t, body,
		`dropshelf_http_request_duration_seconds_count{host_class="control",route="GET /api/v1/drops/{slug}"} 2`,
		"the route label is the pattern, never the raw path")
	require.NotContains(t, body, "/api/v1/drops/foo")
}

func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	rr := httptest.NewRecorder()
	m.Handler().ServeHTTP(rr, httptest.NewRequest("GET", "/metrics", nil))
	require.Equal(t, 200, rr.Code)
	return rr.Body.String()
}

func TestDropsLiveHasASeriesPerTypeEvenAtZero(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)
	live := func() map[string]float64 {
		t.Helper()
		families, err := reg.Gather()
		require.NoError(t, err)
		out := map[string]float64{}
		for _, f := range families {
			if f.GetName() != "dropshelf_drops_live" {
				continue
			}
			for _, metric := range f.GetMetric() {
				out[metric.GetLabel()[0].GetValue()] = metric.GetGauge().GetValue()
			}
		}
		return out
	}
	m.SetDropsLive(map[string]int{"site": 0})
	require.Equal(t, map[string]float64{"site": 0}, live(), "the zero is a present series, not an absent one")
	m.SetDropsLive(map[string]int{"site": 3})
	require.Equal(t, map[string]float64{"site": 3}, live())
	m.SetDropsLive(map[string]int{"site": 1})
	require.Equal(t, map[string]float64{"site": 1}, live(), "a count replaces the last one, it does not add to it")
}

func TestRuntimeCollectors(t *testing.T) {
	body := scrape(t, NewMetrics(nil))
	require.Contains(t, body, "\ngo_goroutines ")
	require.Contains(t, body, "\ngo_memstats_heap_inuse_bytes ")
	// The process collector reports on Linux, where the image runs, and on macOS, where it is
	// developed; on any other system it registers and reports nothing.
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		require.Contains(t, body, "\nprocess_cpu_seconds_total ")
		require.Contains(t, body, "\nprocess_resident_memory_bytes ")
	}
}

// stubConnector opens no connection: the pool collector reads sql.DB's own counters, which exist
// before anything connects.
type stubConnector struct{}

func (stubConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("no database in this test")
}
func (stubConnector) Driver() driver.Driver { return nil }

func TestDBStatsCollector(t *testing.T) {
	m := NewMetrics(nil)
	require.NotContains(t, scrape(t, m), "go_sql_")

	db := sql.OpenDB(stubConnector{})
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(16)
	m.RegisterDBStats(db)

	body := scrape(t, m)
	require.Contains(t, body, `go_sql_max_open_connections{db_name="dropshelf"} 16`)
	require.Contains(t, body, `go_sql_wait_count_total{db_name="dropshelf"} 0`)
}
