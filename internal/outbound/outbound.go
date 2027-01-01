// Package outbound decides which addresses this server may connect to on someone else's word: a
// request whose destination a person typed must never reach the server's own loopback, its
// neighbours' link-local addresses, or a cloud's metadata service, and reaches a private network
// only where that was allowed. It knows nothing of what the request is for.
package outbound

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"syscall"
)

// Checker decides whether a request may connect to ip. inside is the caller's word that the
// destination is inside the company's network.
type Checker interface {
	Allowed(ip netip.Addr, inside bool) error
}

// Rule is the instance's rule. AllowPrivate is whether any caller's private word counts.
type Rule struct{ AllowPrivate bool }

// Refused is an address the rule does not allow. Why is "loopback", "link-local", "metadata",
// "unspecified", "multicast" or "private".
type Refused struct {
	Addr netip.Addr
	Why  string
}

func (r *Refused) Error() string {
	return fmt.Sprintf("the address %s is not allowed: %s", r.Addr, r.Why)
}

// metadata are the addresses clouds serve instance credentials and node secrets at that sit outside
// the link-local range. They are checked before the private ranges, since most of them are inside
// one, and one of them looks public.
var metadata = []netip.Addr{
	netip.MustParseAddr("fd00:ec2::254"),      // Amazon, IPv6
	netip.MustParseAddr("fd00:ec2::23"),       // Amazon EKS pod identity
	netip.MustParseAddr("100.100.100.200"),    // Alibaba
	netip.MustParseAddr("192.0.0.192"),        // Oracle
	netip.MustParseAddr("fd00:c1::a9fe:a9fe"), // Oracle, IPv6
	netip.MustParseAddr("fd20:ce::254"),       // Google, IPv6
	netip.MustParseAddr("168.63.129.16"),      // Azure's host service
}

// private are the ranges a network hands out inside itself that netip does not count as private:
// the carrier range (RFC 6598), the protocol and benchmark ranges, the reserved range some clouds
// give to pods, and the old site-local range.
var private = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("fec0::/10"),
}

// nat64 is the well-known prefix a NAT64 gateway translates (RFC 6052): the last four bytes are the
// IPv4 address the connection reaches.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// Allowed refuses loopback, link-local, unspecified, multicast and cloud metadata addresses
// whatever the caller says, and a private address unless the caller says the destination is inside
// the network and the instance takes that word.
func (r Rule) Allowed(ip netip.Addr, inside bool) error {
	ip = ip.Unmap().WithZone("")
	if nat64.Contains(ip) {
		// Held as the IPv4 address the gateway would reach, so a private or refused one cannot hide
		// behind the prefix and a public one stays reachable.
		b := ip.As16()
		ip = netip.AddrFrom4([4]byte(b[12:16]))
	}
	switch {
	case !ip.IsValid() || ip.IsUnspecified():
		return &Refused{Addr: ip, Why: "unspecified"}
	case ip.IsLoopback():
		return &Refused{Addr: ip, Why: "loopback"}
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast():
		if ip.IsMulticast() {
			return &Refused{Addr: ip, Why: "multicast"}
		}
		return &Refused{Addr: ip, Why: "link-local"}
	case ip.IsMulticast():
		return &Refused{Addr: ip, Why: "multicast"}
	}
	for _, m := range metadata {
		if ip == m {
			return &Refused{Addr: ip, Why: "metadata"}
		}
	}
	if isPrivate(ip) && (!inside || !r.AllowPrivate) {
		return &Refused{Addr: ip, Why: "private"}
	}
	return nil
}

func isPrivate(ip netip.Addr) bool {
	if ip.IsPrivate() {
		return true
	}
	for _, p := range private {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Dialer is a dialer whose every connection is held to c at the moment it connects: the address
// checked is the one the socket is about to use, so a name that resolves differently from one
// moment to the next is still held.
func Dialer(c Checker, inside bool) *net.Dialer {
	return &net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return fmt.Errorf("outbound: cannot read the address %q a connection is made to: %w", address, err)
		}
		return c.Allowed(ap.Addr(), inside)
	}}
}

// CheckHost resolves host and applies c to every address it has, for an early answer. A literal
// address is checked as it is, with no lookup.
func CheckHost(ctx context.Context, c Checker, host string, inside bool) error {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if ip, err := netip.ParseAddr(host); err == nil {
		return c.Allowed(ip, inside)
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("the name %s could not be looked up: %w", host, err)
	}
	for _, ip := range addrs {
		if err := c.Allowed(ip, inside); err != nil {
			return err
		}
	}
	return nil
}
