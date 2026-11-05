package api

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// clientIP reads X-Forwarded-For only from a peer in server.trustedProxies, and then only as far as
// the trusted proxies wrote it: the rightmost entry that is not a trusted proxy is the client, and
// everything to its left is the client's own say-so.
func TestClientIP(t *testing.T) {
	trusted, err := ParseTrustedProxies([]string{"10.0.0.0/8", " fd00::/8 ", "192.168.1.7/24"})
	require.NoError(t, err)
	for _, c := range []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"an untrusted peer is the answer, whatever it sends", "203.0.113.9:4000", []string{"198.51.100.1"}, "203.0.113.9"},
		{"a trusted peer with no header is the answer", "10.1.2.3:4000", nil, "10.1.2.3"},
		{"a trusted peer's header names the client", "10.1.2.3:4000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"the client's own entries left of it are not believed", "10.1.2.3:4000", []string{"6.6.6.6, 198.51.100.1, 10.9.9.9"}, "198.51.100.1"},
		{"a chain split over two headers reads as one", "10.1.2.3:4000", []string{"6.6.6.6, 198.51.100.1", "10.9.9.9"}, "198.51.100.1"},
		{"a chain trusted all the way is its leftmost entry", "10.1.2.3:4000", []string{"10.7.7.7, 192.168.1.20, 10.9.9.9"}, "10.7.7.7"},
		{"a malformed entry the trusted proxies reached is not guessed at", "10.1.2.3:4000", []string{"198.51.100.1, not-an-ip, 10.9.9.9"}, "10.1.2.3"},
		{"malformed entries left of the client do not matter", "10.1.2.3:4000", []string{"garbage, 198.51.100.1"}, "198.51.100.1"},
		{"an empty header is malformed", "10.1.2.3:4000", []string{""}, "10.1.2.3"},
		{"IPv6 peers and hops", "[fd00::1]:4000", []string{"2001:db8::5, fd00::2"}, "2001:db8::5"},
		{"a v4-mapped peer is the v4 address", "[::ffff:10.1.2.3]:4000", []string{"198.51.100.1"}, "198.51.100.1"},
		{"a peer without a port is still matched", "10.1.2.3", []string{"198.51.100.1"}, "198.51.100.1"},
		{"a peer that is not an address is kept as it is", "@unix", []string{"198.51.100.1"}, "@unix"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			for _, h := range c.xff {
				r.Header.Add("X-Forwarded-For", h)
			}
			require.Equal(t, c.want, clientIP(r, trusted))
		})
	}

	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.1.2.3:4000"
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	require.Equal(t, "10.1.2.3", clientIP(r, nil), "no trusted proxies means the header is never read")

	_, err = ParseTrustedProxies([]string{"10.0.0.0/33"})
	require.Error(t, err)
}

// The event line's ip is clientIP's answer, through the wiring the server uses.
func TestEventIPReadsTheTrustedProxysHeader(t *testing.T) {
	f, buf := eventFixture(t)
	trusted, err := ParseTrustedProxies([]string{"192.0.2.0/24"}) // httptest's RemoteAddr is 192.0.2.1
	require.NoError(t, err)
	f.deps.TrustedProxies = trusted
	f.h = New(f.deps)
	buf.Reset()
	rr, _ := f.doWithHeaders(t, call{method: "POST", path: "/api/v1/tokens", user: "alice", body: `{"name":"t"}`, contentType: "application/json"},
		map[string]string{"X-Forwarded-For": "6.6.6.6, 198.51.100.1"})
	require.Equal(t, 201, rr.Code, rr.Body.String())
	ev := events(buf)
	require.Len(t, ev, 1)
	require.Equal(t, "198.51.100.1", ev[0]["ip"])
}
