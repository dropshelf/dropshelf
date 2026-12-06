package obs

import (
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/dropshelf/dropshelf/internal/version"
)

// Metrics holds every collector. One instance per process.
type Metrics struct {
	reg            *prometheus.Registry
	requests       *prometheus.CounterVec
	latency        *prometheus.HistogramVec
	cacheHits      *prometheus.CounterVec
	cacheMiss      *prometheus.CounterVec
	cacheBy        *prometheus.GaugeVec
	cacheObj       *prometheus.GaugeVec
	cacheErr       *prometheus.CounterVec
	blobDur        *prometheus.HistogramVec
	blobErr        *prometheus.CounterVec
	blobOps        *prometheus.CounterVec
	deploys        *prometheus.CounterVec
	deployDur      prometheus.Histogram
	inFlight       prometheus.Gauge
	dropsLive      *prometheus.GaugeVec
	reaper         *prometheus.CounterVec
	reaperErr      prometheus.Counter
	reaperRan      prometheus.Gauge
	platSubs       prometheus.Gauge
	platEvents     *prometheus.CounterVec
	platReplay     prometheus.Gauge
	platEvictions  prometheus.Counter
	platOverflow   prometheus.Counter
	platListener   prometheus.Gauge
	platReconnects prometheus.Counter
	platLag        prometheus.Histogram
	platNotifyQ    prometheus.Gauge
	platWrites     *prometheus.CounterVec
	platRefusals   *prometheus.CounterVec
	platAssetBytes prometheus.Counter
	// Connectors (design 2026-10-26 section 13), labelled by source name, which an admin chooses
	// and so stays a small set.
	connRuns      *prometheus.CounterVec
	connDur       *prometheus.HistogramVec
	connHits      *prometheus.CounterVec
	connInFlight  *prometheus.GaugeVec
	oauthRequests *prometheus.CounterVec
	oauthFetches  *prometheus.CounterVec
}

// NewMetrics registers collectors on a fresh registry (callers may pass nil to get one).
func NewMetrics(reg *prometheus.Registry) *Metrics {
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	m := &Metrics{
		reg:      reg,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_http_requests_total"}, []string{"host_class", "method", "code"}),
		latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "dropshelf_http_request_duration_seconds",
			Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10}}, []string{"host_class", "route"}),
		cacheHits: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_cache_hits_total"}, []string{"cache"}),
		cacheMiss: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_cache_misses_total"}, []string{"cache"}),
		cacheBy:   prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "dropshelf_cache_bytes"}, []string{"cache"}),
		cacheObj:  prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "dropshelf_cache_objects"}, []string{"cache"}),
		cacheErr:  prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_cache_errors_total"}, []string{"cache", "op"}),
		blobDur: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "dropshelf_blob_op_duration_seconds",
			Buckets: prometheus.DefBuckets}, []string{"op"}),
		blobErr:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_blob_op_errors_total"}, []string{"op"}),
		blobOps:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_blob_ops_total"}, []string{"op"}),
		deploys:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_deploys_total"}, []string{"status", "source"}),
		deployDur: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "dropshelf_deploy_duration_seconds", Buckets: []float64{.5, 1, 2, 5, 10, 15, 30, 60, 120}}),
		inFlight:  prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_deploys_in_flight"}),
		dropsLive: prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "dropshelf_drops_live"}, []string{"type"}),
		reaper:    prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_reaper_processed_total"}, []string{"step"}),
		reaperErr: prometheus.NewCounter(prometheus.CounterOpts{Name: "dropshelf_reaper_errors_total"}),
		reaperRan: prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_reaper_last_run_timestamp"}),

		// The drop database's realtime and write path (site database design, section 8.2).
		platSubs:       prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_platform_subscribers"}),
		platEvents:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_platform_events_total"}, []string{"type"}),
		platReplay:     prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_platform_replay_bytes"}),
		platEvictions:  prometheus.NewCounter(prometheus.CounterOpts{Name: "dropshelf_platform_replay_evictions_total"}),
		platOverflow:   prometheus.NewCounter(prometheus.CounterOpts{Name: "dropshelf_platform_subscriber_overflow_total"}),
		platListener:   prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_platform_listener_up"}),
		platReconnects: prometheus.NewCounter(prometheus.CounterOpts{Name: "dropshelf_platform_listener_reconnects_total"}),
		platLag: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "dropshelf_platform_event_lag_seconds",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5}}),
		platNotifyQ:    prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_platform_notify_queue_usage"}),
		platWrites:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_platform_db_writes_total"}, []string{"op", "result"}),
		platRefusals:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_platform_db_refusals_total"}, []string{"status"}),
		platAssetBytes: prometheus.NewCounter(prometheus.CounterOpts{Name: "dropshelf_platform_asset_bytes_total"}),
		connRuns:       prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_connector_runs_total"}, []string{"source", "result"}),
		connDur: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "dropshelf_connector_run_duration_seconds",
			Buckets: []float64{.01, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60}}, []string{"source"}),
		connHits:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_connector_cache_hits_total"}, []string{"source"}),
		connInFlight: prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "dropshelf_connector_runs_in_flight"}, []string{"source"}),
		// endpoint is authorize, consent, token, token_code or token_refresh; outcome is ok, login or
		// an OAuth error code, so the label set is bounded by the server's own vocabulary.
		oauthRequests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_oauth_requests_total"}, []string{"endpoint", "outcome"}),
		oauthFetches:  prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_oauth_client_fetch_total"}, []string{"outcome"}),
	}
	build := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "dropshelf_build_info"}, []string{"version", "commit"})
	build.WithLabelValues(version.Version, version.Commit).Set(1)
	reg.MustRegister(m.requests, m.latency, m.cacheHits, m.cacheMiss, m.cacheBy, m.cacheObj, m.cacheErr, m.blobDur, m.blobErr, m.blobOps,
		m.deploys, m.deployDur, m.inFlight, m.dropsLive, m.reaper, m.reaperErr, m.reaperRan, build,
		m.platSubs, m.platEvents, m.platReplay, m.platEvictions, m.platOverflow, m.platListener, m.platReconnects,
		m.platLag, m.platNotifyQ, m.platWrites, m.platRefusals, m.platAssetBytes, m.oauthRequests, m.oauthFetches,
		m.connRuns, m.connDur, m.connHits, m.connInFlight,
		// The process itself: heap, goroutines and garbage collection from the Go runtime, and CPU
		// time, resident memory and open files from the operating system. Without them a slow
		// replica cannot be told from a starved one.
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

func (m *Metrics) PlatformSubscribers(n int)   { m.platSubs.Set(float64(n)) }
func (m *Metrics) PlatformEvent(typ string)    { m.platEvents.WithLabelValues(typ).Inc() }
func (m *Metrics) PlatformReplayBytes(n int64) { m.platReplay.Set(float64(n)) }
func (m *Metrics) PlatformEviction()           { m.platEvictions.Inc() }
func (m *Metrics) PlatformOverflow()           { m.platOverflow.Inc() }
func (m *Metrics) PlatformListenerUp(up bool) {
	v := 0.0
	if up {
		v = 1
	}
	m.platListener.Set(v)
}
func (m *Metrics) PlatformReconnect()              { m.platReconnects.Inc() }
func (m *Metrics) PlatformLag(d time.Duration)     { m.platLag.Observe(d.Seconds()) }
func (m *Metrics) PlatformNotifyQueue(f float64)   { m.platNotifyQ.Set(f) }
func (m *Metrics) PlatformWrite(op, result string) { m.platWrites.WithLabelValues(op, result).Inc() }

// ConnectorRun counts a run against a source and its duration; result is ok, timeout, too_large
// or error.
func (m *Metrics) ConnectorRun(source, result string, d time.Duration) {
	m.connRuns.WithLabelValues(source, result).Inc()
	m.connDur.WithLabelValues(source).Observe(d.Seconds())
}

func (m *Metrics) ConnectorCacheHit(source string) { m.connHits.WithLabelValues(source).Inc() }
func (m *Metrics) ConnectorInFlight(source string, delta int) {
	m.connInFlight.WithLabelValues(source).Add(float64(delta))
}

// PlatformAssetBytes counts the bytes of an accepted asset upload (design 2026-10-04 section 19).
func (m *Metrics) PlatformAssetBytes(n int64) { m.platAssetBytes.Add(float64(n)) }
func (m *Metrics) PlatformRefusal(status int) {
	m.platRefusals.WithLabelValues(strconv.Itoa(status)).Inc()
}

// Handler serves the registry.
// OAuthRequest counts one answer of the OAuth server (design 2026-10-03 section 11).
func (m *Metrics) OAuthRequest(endpoint, outcome string) {
	m.oauthRequests.WithLabelValues(endpoint, outcome).Inc()
}

// OAuthClientFetch counts one client metadata document lookup that went past the cache: ok, stale
// (the refetch failed and a cached copy was used) or error.
func (m *Metrics) OAuthClientFetch(outcome string) { m.oauthFetches.WithLabelValues(outcome).Inc() }

// RegisterDBStats adds the metadata database's connection pool to the registry: how many
// connections are open and in use, and how often and for how long a request had to wait for one.
// The waits are what tells a pool that is too small from a database that is slow.
func (m *Metrics) RegisterDBStats(db *sql.DB) {
	m.reg.MustRegister(collectors.NewDBStatsCollector(db, "dropshelf"))
}

func (m *Metrics) Handler() http.Handler { return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{}) }

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int)           { s.code = c; s.ResponseWriter.WriteHeader(c) }
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// HTTP records request counts and latency. route must return a low-cardinality label: the matched
// pattern for control-plane routes and the constant "drop" for drop hosts. A raw request path would
// grow one histogram per URL and never shrink.
func (m *Metrics) HTTP(hostClass string, route func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w, code: 200}
			next.ServeHTTP(sw, r)
			m.requests.WithLabelValues(hostClass, sanitizeMethod(r.Method), strconv.Itoa(sw.code)).Inc()
			m.latency.WithLabelValues(hostClass, route(r)).Observe(time.Since(start).Seconds())
		})
	}
}

// sanitizeMethod bounds the method label. Any token is a legal request method, so passing r.Method
// through would let a client mint one counter series per request and never free it.
func sanitizeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return method
	default:
		return "other"
	}
}

func (m *Metrics) ObserveBlob(op string, d time.Duration, err error) {
	m.blobOps.WithLabelValues(op).Inc()
	m.blobDur.WithLabelValues(op).Observe(d.Seconds())
	if err != nil {
		m.blobErr.WithLabelValues(op).Inc()
	}
}
func (m *Metrics) CacheHit(cache string)  { m.cacheHits.WithLabelValues(cache).Inc() }
func (m *Metrics) CacheMiss(cache string) { m.cacheMiss.WithLabelValues(cache).Inc() }
func (m *Metrics) SetCacheSize(cache string, bytes, objects int64) {
	m.cacheBy.WithLabelValues(cache).Set(float64(bytes))
	m.cacheObj.WithLabelValues(cache).Set(float64(objects))
}

// CacheError counts one failure of a cache's own, op being the operation that failed. The object
// cache fails open, so this is the only signal that a replica is serving every miss from the bucket.
func (m *Metrics) CacheError(cache, op string) { m.cacheErr.WithLabelValues(cache, op).Inc() }

func (m *Metrics) DeployStarted() { m.inFlight.Inc() }
func (m *Metrics) DeployFinished(status, source string, d time.Duration) {
	m.inFlight.Dec()
	m.deploys.WithLabelValues(status, source).Inc()
	m.deployDur.Observe(d.Seconds())
}

// SetDropsLive sets the live count for each type in byType. The reaper passes zeros too, so a
// dashboard never reads an absent series as no data.
func (m *Metrics) SetDropsLive(byType map[string]int) {
	for t, n := range byType {
		m.dropsLive.WithLabelValues(t).Set(float64(n))
	}
}
func (m *Metrics) ReaperProcessed(step string, n int) { m.reaper.WithLabelValues(step).Add(float64(n)) }
func (m *Metrics) ReaperError()                       { m.reaperErr.Inc() }
func (m *Metrics) ReaperRan(t time.Time)              { m.reaperRan.Set(float64(t.Unix())) }
