package outbound

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func why(t *testing.T, err error) string {
	t.Helper()
	var r *Refused
	require.ErrorAs(t, err, &r)
	return r.Why
}

func TestRuleAlwaysRefuses(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1": "loopback", "127.8.8.8": "loopback", "::1": "loopback",
		"169.254.169.254": "link-local", "169.254.0.1": "link-local", "fe80::1": "link-local",
		"fd00:ec2::254": "metadata", "100.100.100.200": "metadata", "192.0.0.192": "metadata",
		"168.63.129.16": "metadata", "fd20:ce::254": "metadata", "fd00:c1::a9fe:a9fe": "metadata", "fd00:ec2::23": "metadata",
		// An IPv4 address a NAT64 gateway would reach is held as that address is.
		"64:ff9b::7f00:1": "loopback", "64:ff9b::a9fe:a9fe": "link-local", "64:ff9b::a83f:8110": "metadata",
		"0.0.0.0": "unspecified", "::": "unspecified",
		"224.0.0.1": "multicast", "ff02::1": "multicast",
		"::ffff:127.0.0.1": "loopback", "::ffff:169.254.169.254": "link-local", "::ffff:100.100.100.200": "metadata",
	}
	for _, allow := range []bool{false, true} {
		for _, private := range []bool{false, true} {
			r := Rule{AllowPrivate: allow}
			for addr, want := range cases {
				err := r.Allowed(netip.MustParseAddr(addr), private)
				require.Error(t, err, "%s with allow %v private %v", addr, allow, private)
				require.Equal(t, want, why(t, err), addr)
			}
		}
	}
}

func TestRulePrivate(t *testing.T) {
	private := []string{"10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1", "100.64.0.1", "100.127.255.255", "fd12::1", "fc00::1", "::ffff:10.1.2.3",
		// Ranges some networks hand out as private ones, and the old site-local range.
		"240.0.0.1", "198.18.0.1", "192.0.0.8", "fec0::1",
		// A private address behind a NAT64 gateway.
		"64:ff9b::a00:5"}
	for _, addr := range private {
		ip := netip.MustParseAddr(addr)
		require.Equal(t, "private", why(t, Rule{AllowPrivate: true}.Allowed(ip, false)), "%s without the caller's word", addr)
		require.NoError(t, Rule{AllowPrivate: true}.Allowed(ip, true), "%s with the caller's word", addr)
		require.Equal(t, "private", why(t, Rule{AllowPrivate: false}.Allowed(ip, true)), "%s when the instance takes no such word", addr)
		require.Equal(t, "private", why(t, Rule{}.Allowed(ip, false)), addr)
	}
	for _, addr := range []string{"172.32.0.1", "172.15.255.255", "100.128.0.1", "100.63.255.255", "192.169.0.1", "11.0.0.1"} {
		require.NoError(t, Rule{}.Allowed(netip.MustParseAddr(addr), false), "%s is public", addr)
	}
}

func TestRulePublic(t *testing.T) {
	for _, addr := range []string{"93.184.216.34", "2606:2800:220:1::1", "8.8.8.8", "64:ff9b::808:808"} {
		for _, allow := range []bool{false, true} {
			for _, private := range []bool{false, true} {
				require.NoError(t, Rule{AllowPrivate: allow}.Allowed(netip.MustParseAddr(addr), private), addr)
			}
		}
	}
}

func TestRefusedSaysWhy(t *testing.T) {
	err := Rule{}.Allowed(netip.MustParseAddr("127.0.0.1"), false)
	require.EqualError(t, err, "the address 127.0.0.1 is not allowed: loopback")
	require.Equal(t, netip.MustParseAddr("127.0.0.1"), err.(*Refused).Addr)
}

// The rule is applied to the address the socket connects to: a listener on a refused address
// accepts nothing.
func TestDialerRefusesAtConnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- struct{}{}
			_ = c.Close()
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := Dialer(Rule{}, false).DialContext(ctx, "tcp", ln.Addr().String())
	if conn != nil {
		_ = conn.Close()
	}
	require.Error(t, err)
	var r *Refused
	require.True(t, errors.As(err, &r), "the dial fails with the refusal: %v", err)
	require.Equal(t, "loopback", r.Why)
	select {
	case <-accepted:
		t.Fatal("the listener accepted a connection the rule refuses")
	case <-time.After(100 * time.Millisecond):
	}
}

type allowAll struct{}

func (allowAll) Allowed(netip.Addr, bool) error { return nil }

func TestDialerConnectsWhereTheCheckerAllows(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	conn, err := Dialer(allowAll{}, false).DialContext(context.Background(), "tcp", ln.Addr().String())
	require.NoError(t, err)
	_ = conn.Close()
}

func TestCheckHostLiteral(t *testing.T) {
	ctx := context.Background()
	require.Equal(t, "loopback", why(t, CheckHost(ctx, Rule{}, "127.0.0.1", false)))
	require.Equal(t, "loopback", why(t, CheckHost(ctx, Rule{}, "[::1]", false)))
	require.Equal(t, "private", why(t, CheckHost(ctx, Rule{AllowPrivate: true}, "10.0.0.5", false)))
	require.NoError(t, CheckHost(ctx, Rule{AllowPrivate: true}, "10.0.0.5", true))
	require.NoError(t, CheckHost(ctx, Rule{}, "93.184.216.34", false), "a literal address needs no lookup")
}

func TestCheckHostName(t *testing.T) {
	ctx := context.Background()
	require.Equal(t, "loopback", why(t, CheckHost(ctx, Rule{}, "localhost", false)), "every address a name has is held to the rule")
}

// A name is held as its addresses are: the dial of a name that means this machine is refused.
func TestDialerRefusesAName(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := Dialer(Rule{AllowPrivate: true}, true).DialContext(ctx, "tcp", net.JoinHostPort("localhost", port))
	if conn != nil {
		_ = conn.Close()
	}
	var r *Refused
	require.ErrorAs(t, err, &r)
	require.Equal(t, "loopback", r.Why)
}

// The refusal survives the wrapping an HTTP client puts around a failed dial.
func TestRefusalThroughAnHTTPClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the request reached the server") }))
	defer srv.Close()
	hc := &http.Client{Transport: &http.Transport{DialContext: Dialer(Rule{}, false).DialContext, Proxy: nil}}
	res, err := hc.Get(srv.URL)
	if res != nil {
		_ = res.Body.Close()
	}
	var r *Refused
	require.ErrorAs(t, err, &r)
}
