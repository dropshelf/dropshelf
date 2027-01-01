package httpkind

import (
	"net/http"
	"net/netip"
	"sync"
)

// apitestReq reads basic sign-in back out of a recorded request's headers.
type apitestReq struct{ h http.Header }

func (r *apitestReq) basic() (string, string, bool) {
	req := &http.Request{Header: r.h}
	return req.BasicAuth()
}

// recordingRule allows every address and keeps what it was told about each.
type recordingRule struct {
	mu     sync.Mutex
	inside []bool
}

func (r *recordingRule) Allowed(_ netip.Addr, inside bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inside = append(r.inside, inside)
	return nil
}
