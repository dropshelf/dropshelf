// Package server routes by path first (ops), then by host (control plane or site), per spec section 5.1.
package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/serve"
)

type Class string

const (
	ClassControl Class = "control"
	ClassSite    Class = "site"
	ClassNone    Class = ""
)

// Classify strips any port and decides whether host is the control plane, a site (returning its slug), or neither.
func Classify(host, baseDomain string) (Class, string) {
	h := strings.ToLower(host)
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	// A name may arrive fully qualified with the root label spelled out.
	h = strings.TrimSuffix(h, ".")
	base := strings.TrimSuffix(strings.ToLower(baseDomain), ".")
	// An unset base domain must not turn every host into the control plane.
	if h == "" || base == "" {
		return ClassNone, ""
	}
	if h == base {
		return ClassControl, ""
	}
	if strings.HasSuffix(h, "."+base) {
		label := strings.TrimSuffix(h, "."+base)
		if label != "" && !strings.Contains(label, ".") {
			return ClassSite, label
		}
	}
	return ClassNone, ""
}

// Router is the top-level http.Handler.
type Router struct {
	baseDomain string
	ops        http.Handler
	control    http.Handler
	site       http.Handler
}

func NewRouter(baseDomain string, ops, control, site http.Handler) *Router {
	return &Router{baseDomain: baseDomain, ops: ops, control: control, site: site}
}

func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Path first: kubelet probes carry the pod IP as the host, so they match on no host at all.
	if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
		rt.ops.ServeHTTP(w, r)
		return
	}
	switch cls, slug := Classify(r.Host, rt.baseDomain); cls {
	case ClassControl:
		rt.control.ServeHTTP(w, r)
	case ClassSite:
		rt.site.ServeHTTP(w, r.WithContext(serve.WithSlug(r.Context(), slug)))
	default:
		unknownHost(w, r)
	}
}

// unknownHost writes the RFC 9457 body for a host that is neither the control plane nor a site.
// internal/api owns the shared problem helpers, but it sits above the router, so this one document
// is spelled out here.
func unknownHost(w http.ResponseWriter, r *http.Request) {
	body, _ := json.Marshal(struct {
		Type     string `json:"type"`
		Title    string `json:"title"`
		Status   int    `json:"status"`
		Detail   string `json:"detail"`
		Instance string `json:"instance,omitempty"`
	}{
		Type:     "about:blank",
		Title:    "Not Found",
		Status:   http.StatusNotFound,
		Detail:   "no site is served on this host",
		Instance: r.URL.Path,
	})
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(body)
}

// NewHTTPServer applies the process-wide timeouts. Per-request deadlines are set by handlers via
// http.ResponseController, so ReadTimeout and WriteTimeout stay zero.
//
// base is the parent of every request context the server creates. Cancelling it is how a drain that
// has run out of time tells the handlers still running to stop: http.Server.Shutdown reports its
// deadline and leaves them alone, so without this there is nothing to tell them anything.
func NewHTTPServer(base context.Context, addr string, h http.Handler, readHeader, idle time.Duration) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		BaseContext:       func(net.Listener) context.Context { return base },
		ReadHeaderTimeout: readHeader,
		IdleTimeout:       idle,
		MaxHeaderBytes:    64 << 10,
	}
}
