package api

import (
	"net"
	"net/http"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/obs"
)

// clientSource says where a request came from for the event line and for deploys.source: web for a
// session, api for a bearer token. The MCP plan adds mcp for a bearer request carrying
// X-Dropshelf-Client, which is why the request is an argument this version does not read yet.
func clientSource(_ *http.Request, p auth.Principal) string {
	if p.Kind == auth.KindToken {
		return obs.SourceAPI
	}
	return obs.SourceWeb
}

// clientIP is the peer address as the server saw it. server.trustedProxies is validated by the
// configuration and reserved for the access log this build does not have; until a proxy-aware
// reader exists, the honest value is the connection's, which behind an Ingress is the Ingress.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// event emits one event line for a write this handler made, with the actor read from the
// principal and the request context. The details map is the caller's and may be nil.
func (h *handlers) event(r *http.Request, name, targetKind, target string, details map[string]any) {
	p := principal(r)
	obs.LogEvent(h.logger(), obs.Event{
		Name: name, ActorKind: obs.ActorUser, ActorID: p.UserID, Source: clientSource(r, p),
		TargetKind: targetKind, Target: target, RequestID: obs.RequestIDFrom(r.Context()),
		IP: clientIP(r), UserAgent: r.UserAgent(), Details: details,
	})
}
