package api

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/dropshelf/dropshelf/internal/admin"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

// ClientHeader names the client a bearer request comes from. The MCP server sets it on every request
// it hands the API, so the event line and deploys.source can say mcp rather than api.
const ClientHeader = "X-Dropshelf-Client"

// MCPClientPrefix begins the ClientHeader value of a request from the MCP server, which is
// mcp/<version>.
const MCPClientPrefix = "mcp/"

// clientSource says where a request came from for the event line and for deploys.source: web for
// a session, api for a bearer token, and mcp for a bearer token whose request names the MCP server
// in ClientHeader. Only a bearer request may claim it: the MCP server is a token client, and a
// session naming the header is a browser saying something untrue.
func clientSource(r *http.Request, p auth.Principal) string {
	// An upload with a ticket records where the ticket was asked for, which no header of the upload
	// request itself can claim.
	if u, ok := ticketUploadFrom(r); ok && u.source != "" {
		return u.source
	}
	if p.Kind != auth.KindToken {
		return obs.SourceWeb
	}
	if strings.HasPrefix(r.Header.Get(ClientHeader), MCPClientPrefix) {
		return obs.SourceMCP
	}
	return obs.SourceAPI
}

// ParseTrustedProxies reads server.trustedProxies, which the configuration has already checked are
// CIDRs, into the form clientIP matches against.
func ParseTrustedProxies(cidrs []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		p, err := netip.ParsePrefix(strings.TrimSpace(c))
		if err != nil {
			return nil, fmt.Errorf("server.trustedProxies: %w", err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// clientIP is the address the event line names as the request's origin. It is the connection's peer
// unless that peer is one of server.trustedProxies, and then it is read from X-Forwarded-For: behind
// an Ingress the peer is always the Ingress, which says nothing about who made a change.
//
// The header is read from the right, because each proxy appends the address it received the
// request from, and only the entries a trusted proxy appended can be believed: anything to their
// left is whatever the client chose to send. So the answer is the rightmost entry that is not itself
// a trusted proxy. A chain that is trusted all the way along is a client inside a trusted range,
// and its leftmost entry is the closest thing to that client there is. A header that cannot be read
// as addresses, from the right until that answer, is not guessed at: the answer is the peer, which
// is at least an address this server saw.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !isTrusted(peer.Unmap(), trusted) {
		return host
	}
	var hops []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(h, ",")...)
	}
	var leftmost netip.Addr
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return host
		}
		hop = hop.Unmap()
		if !isTrusted(hop, trusted) {
			return hop.String()
		}
		leftmost = hop
	}
	if leftmost.IsValid() {
		return leftmost.String()
	}
	return host
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// actorOf is the caller as the event line and the admin service see them: always a member, since
// every route here is behind auth.Require, with where the request came from.
func (h *handlers) actorOf(r *http.Request) admin.Actor {
	p := principal(r)
	return admin.Actor{Kind: obs.ActorUser, UserID: p.UserID, Source: clientSource(r, p),
		RequestID: obs.RequestIDFrom(r.Context()), IP: clientIP(r, h.TrustedProxies), UserAgent: r.UserAgent()}
}

// dropEvent is an event about a drop: its target kind is drop and its details carry the drop's type
// (design 2026-10-02 section 4.8). target is the name the event reports, which for a rename is the
// new one.
func (h *handlers) dropEvent(r *http.Request, name string, d *store.Drop, target string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["type"] = d.Type
	// An upload made with a ticket names it, so the draft can be traced to the upload.ticket.create
	// that issued it.
	if u, ok := ticketUploadFrom(r); ok {
		details["ticket"] = u.ticketID
	}
	h.event(r, name, "drop", target, details)
}

// event emits one event line for a write this handler made, with the actor read from the
// principal and the request context. The details map is the caller's and may be nil. A write the
// admin service makes emits its own line through the same actor, so the handler does not.
func (h *handlers) event(r *http.Request, name, targetKind, target string, details map[string]any) {
	a := h.actorOf(r)
	obs.LogEvent(h.logger(), obs.Event{
		Name: name, ActorKind: a.Kind, ActorID: a.UserID, Source: a.Source,
		TargetKind: targetKind, Target: target, RequestID: a.RequestID,
		IP: a.IP, UserAgent: a.UserAgent, Details: details,
	})
}
