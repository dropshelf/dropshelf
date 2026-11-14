package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A stalled instance must not hang an agent: connecting and the first byte of an answer time out,
// while a long upload or download, which has no total timeout, still finishes.
func TestHTTPClientHasTimeouts(t *testing.T) {
	c := newHTTPClient()
	require.Zero(t, c.Timeout, "no total timeout")
	tr, ok := c.Transport.(*http.Transport)
	require.True(t, ok)
	require.Equal(t, 10*time.Second, tr.TLSHandshakeTimeout)
	require.Equal(t, 90*time.Second, tr.ResponseHeaderTimeout, "longer than the instance's 60s long-poll")
	require.Equal(t, 10*time.Second, dialTimeout)
	require.NotNil(t, tr.DialContext)
	require.NotNil(t, tr.Proxy, "the environment's proxy is still used")
}
