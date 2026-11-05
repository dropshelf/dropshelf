package oauth

import (
	"net/url"
	"strings"

	"github.com/dropshelf/dropshelf/internal/config"
)

// redirectAllowed reports whether requested is one of a client's registered redirect URIs (design
// section 5.4). A loopback URI matches on scheme, host and path with the port ignored, which RFC 8252
// section 7.3 requires because a native client listens on whatever port is free; localhost and
// 127.0.0.1 are not interchangeable, so the host must be one the client listed. Anything else must
// match exactly. A requested URI with a query, a fragment or userinfo never matches: neither client
// uses one, and each is a place to smuggle a second destination.
func redirectAllowed(registered []string, requested string) bool {
	req, err := url.Parse(requested)
	if err != nil || req.RawQuery != "" || req.ForceQuery || req.Fragment != "" || req.User != nil || req.Opaque != "" {
		return false
	}
	for _, r := range registered {
		if r == requested {
			return true
		}
		reg, err := url.Parse(r)
		if err != nil || reg.Scheme != "http" || req.Scheme != "http" || !config.LoopbackHost(reg.Hostname()) {
			continue
		}
		if strings.EqualFold(reg.Hostname(), req.Hostname()) && reg.EscapedPath() == req.EscapedPath() && validPort(req.Port()) {
			return true
		}
	}
	return false
}

// validPort accepts an absent port or a decimal one, which is all url.Parse lets through anyway; it
// is spelled out so the loopback rule does not lean on that.
func validPort(p string) bool {
	if len(p) > 5 {
		return false
	}
	for _, c := range p {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// loopbackRedirect reports whether a redirect goes to an app on the member's own machine, which is
// what the consent page tells them.
func loopbackRedirect(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && config.LoopbackHost(u.Hostname())
}
