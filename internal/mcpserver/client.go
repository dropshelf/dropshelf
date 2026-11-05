// Package mcpserver is the Model Context Protocol server on the instance (design 2026-09-25
// section 5). It is a client of the API in the same process and nothing else: every tool builds an
// HTTP request, hands it to the API handler with the caller's bearer token, and turns the answer
// into a tool result. Authentication, visibility, the deploy pipeline and every problem detail are
// the API's, so an agent through MCP can do exactly what an agent through curl can, no more.
package mcpserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"

	"github.com/dropshelf/dropshelf/internal/api"
	"github.com/dropshelf/dropshelf/internal/obs"
)

// errAborted is what do returns when the handler abandoned a response it had already begun, which
// on the network would have closed the connection mid-body.
var errAborted = errors.New("the API abandoned its response")

// clientValue is the api.ClientHeader value the API reads to record deploys.source as mcp.
func clientValue(version string) string { return api.MCPClientPrefix + version }

// client is the in-process HTTP client. The handler is the API as mounted, authentication
// middleware included, so a request here is checked exactly as one from the network.
type client struct {
	h       http.Handler
	host    string // the control-plane host, from publicBaseURL
	scheme  string
	version string
}

// newClient wraps h in obs.Recover, because the SDK calls a tool on a goroutine of its own that
// nothing recovers: without it a panicking handler would take the replica down, where on the
// network it answers the problem+json 500 the control tree's own Recover writes.
func newClient(h http.Handler, publicBaseURL, version string, log *slog.Logger) *client {
	if log == nil {
		log = slog.Default()
	}
	u, _ := url.Parse(publicBaseURL)
	return &client{h: obs.Recover(log)(h), host: u.Host, scheme: u.Scheme, version: version}
}

// do sends one request to the API and returns its response. token is the whole Authorization
// header value. body may be nil; when it is a bytes.Reader, bytes.Buffer or strings.Reader,
// ContentLength is set, which the upload path reads before it decides to spool.
//
// outer is the agent's HTTP request's header, and may be nil. Its User-Agent and X-Request-Id are
// copied so the event line of a write made through MCP names the agent and the request it made;
// the request id the outer request's own log lines carry is preferred when ctx has it, since
// obs.RequestID replaces an unusable client id. Nothing else is copied: the token is the argument,
// and an Origin or a cookie from the agent is not the API's business on a bearer request. The
// in-process request has no RemoteAddr, because it arrived from no network peer, so its event line
// names no ip rather than a made-up one.
func (c *client) do(ctx context.Context, outer http.Header, token, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.scheme+"://"+c.host+path, body)
	if err != nil {
		return nil, err
	}
	req.Host = c.host
	if ua := outer.Get("User-Agent"); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	rid := obs.RequestIDFrom(ctx)
	if rid == "" {
		rid = outer.Get("X-Request-Id")
	}
	if rid != "" {
		req.Header.Set("X-Request-Id", rid)
	}
	req.Header.Set("Authorization", token)
	req.Header.Set(api.ClientHeader, clientValue(c.version))
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	if err := c.serve(rec, req); err != nil {
		return nil, err
	}
	return rec.Result(), nil
}

// serve runs the handler. obs.Recover answers every panic with a 500 except one after the response
// began, which it turns into http.ErrAbortHandler for the server to drop the connection on; there
// is no server here, so that one is caught and reported as errAborted instead of crashing the
// SDK's goroutine.
func (c *client) serve(w http.ResponseWriter, r *http.Request) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			if rec != http.ErrAbortHandler {
				panic(rec)
			}
			err = errAborted
		}
	}()
	c.h.ServeHTTP(w, r)
	return nil
}
