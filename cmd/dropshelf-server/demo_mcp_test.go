package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The demo MCP server answers a demo user's token and nobody else's.
func TestDemoMCPServerTakesTheDemoTokens(t *testing.T) {
	hs := httptest.NewServer(nil)
	defer hs.Close()
	hs.Config.Handler = demoMCPHandler(hs.URL, []string{"user"})
	post := func(token string) int {
		req, err := http.NewRequest(http.MethodPost, hs.URL+"/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = res.Body.Close() }()
		return res.StatusCode
	}
	require.Equal(t, http.StatusOK, post("demo-user"))
	require.Equal(t, http.StatusUnauthorized, post("demo-stranger"))
	require.Equal(t, http.StatusUnauthorized, post(""))
}

func TestDemoMCPServerUsage(t *testing.T) {
	var out, errs bytes.Buffer
	require.Equal(t, 2, demoCommand([]string{"demo", "mcp-server", "extra"}, &out, &errs))
	require.Contains(t, errs.String(), "mcp-server")
}
