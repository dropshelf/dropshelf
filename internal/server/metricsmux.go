package server

import (
	"net/http"
	"net/http/pprof"
)

// metricsMux is what the metrics listener serves: /metrics always, and Go's runtime profiles under
// /debug/pprof/ when pprofOn. The profiles are opt-in because a heap profile holds whatever the
// process holds, secrets included, and a metrics port is commonly open to every scraper in a
// cluster. They are mounted here by hand and never through net/http/pprof's init, which registers
// on http.DefaultServeMux: nothing in this server serves that mux, and nothing should start to.
func metricsMux(metrics http.Handler, pprofOn bool) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics)
	if pprofOn {
		// Index also serves every named profile: heap, goroutine, allocs, block, mutex and
		// threadcreate are paths below it.
		mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	}
	return mux
}
