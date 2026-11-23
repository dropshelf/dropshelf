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

// The demo tracker beside it answers with no token at all, so a source with auth none can call it.
func TestDemoTrackerAsksForNoToken(t *testing.T) {
	hs := httptest.NewServer(nil)
	defer hs.Close()
	hs.Config.Handler = demoMCPHandler(hs.URL, []string{"user"})
	req, err := http.NewRequest(http.MethodPost, hs.URL+trackerPath, strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	require.Equal(t, http.StatusOK, res.StatusCode)
}

// The tracker's tools filter and count the same fixed issues, so the page shows numbers that agree.
func TestDemoTrackerToolsAgree(t *testing.T) {
	sum := issueSummary()
	require.Equal(t, len(listIssues(listIssuesIn{Status: "open"}).Issues), sum.Open)
	require.Equal(t, len(listIssues(listIssuesIn{Status: "in_progress"}).Issues), sum.InProgress)
	require.Equal(t, len(listIssues(listIssuesIn{Status: "closed"}).Issues), sum.Closed)
	require.Len(t, listIssues(listIssuesIn{Status: "all", Team: "all"}).Issues, len(trackerIssues))
	open := 0
	for _, tc := range sum.Teams {
		count := func(status string) int { return len(listIssues(listIssuesIn{Status: status, Team: tc.Team}).Issues) }
		require.Equal(t, count("open"), tc.Open, tc.Team)
		require.Equal(t, count("in_progress"), tc.InProgress, tc.Team)
		require.Equal(t, count("closed"), tc.Closed, tc.Team)
		require.Equal(t, tc.Open+tc.InProgress, tc.Active, tc.Team)
		require.Equal(t, count("all"), tc.Total, tc.Team)
		open += tc.Active
	}
	require.Equal(t, sum.Open+sum.InProgress, open)
	for _, is := range listIssues(listIssuesIn{Team: "docs"}).Issues {
		require.Equal(t, "docs", is.Team)
	}
	require.NotNil(t, listIssues(listIssuesIn{Team: "nobody"}).Issues, "an empty answer is a list, not null")
}
