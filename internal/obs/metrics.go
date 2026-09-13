package obs

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/dropshelf/dropshelf/internal/version"
)

// Metrics holds every collector. One instance per process.
type Metrics struct {
	reg       *prometheus.Registry
	requests  *prometheus.CounterVec
	latency   *prometheus.HistogramVec
	cacheHits *prometheus.CounterVec
	cacheMiss *prometheus.CounterVec
	cacheBy   *prometheus.GaugeVec
	cacheObj  *prometheus.GaugeVec
	cacheErr  *prometheus.CounterVec
	blobDur   *prometheus.HistogramVec
	blobErr   *prometheus.CounterVec
	blobOps   *prometheus.CounterVec
	deploys   *prometheus.CounterVec
	deployDur prometheus.Histogram
	inFlight  prometheus.Gauge
	sitesLive prometheus.Gauge
	reaper    *prometheus.CounterVec
	reaperErr prometheus.Counter
	reaperRan prometheus.Gauge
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
		sitesLive: prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_sites_live"}),
		reaper:    prometheus.NewCounterVec(prometheus.CounterOpts{Name: "dropshelf_reaper_processed_total"}, []string{"step"}),
		reaperErr: prometheus.NewCounter(prometheus.CounterOpts{Name: "dropshelf_reaper_errors_total"}),
		reaperRan: prometheus.NewGauge(prometheus.GaugeOpts{Name: "dropshelf_reaper_last_run_timestamp"}),
	}
	build := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "dropshelf_build_info"}, []string{"version", "commit"})
	build.WithLabelValues(version.Version, version.Commit).Set(1)
	reg.MustRegister(m.requests, m.latency, m.cacheHits, m.cacheMiss, m.cacheBy, m.cacheObj, m.cacheErr, m.blobDur, m.blobErr, m.blobOps,
		m.deploys, m.deployDur, m.inFlight, m.sitesLive, m.reaper, m.reaperErr, m.reaperRan, build)
	return m
}

// Handler serves the registry.
func (m *Metrics) Handler() http.Handler { return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{}) }

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int)           { s.code = c; s.ResponseWriter.WriteHeader(c) }
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// HTTP records request counts and latency. route must return a low-cardinality label: the matched
// pattern for control-plane routes and the constant "site" for site hosts. A raw request path would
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
func (m *Metrics) SetSitesLive(n int)                 { m.sitesLive.Set(float64(n)) }
func (m *Metrics) ReaperProcessed(step string, n int) { m.reaper.WithLabelValues(step).Add(float64(n)) }
func (m *Metrics) ReaperError()                       { m.reaperErr.Inc() }
func (m *Metrics) ReaperRan(t time.Time)              { m.reaperRan.Set(float64(t.Unix())) }
