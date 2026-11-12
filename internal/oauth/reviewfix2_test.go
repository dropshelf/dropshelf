package oauth

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// From the second branch review of drop-cli.

// An MCP client names the endpoint as its member typed it: a default port or capitals spell the
// same address, for the MCP resource as for the CLI's.
func TestTheMCPResourceIsKnownByAnySpellingOfTheInstance(t *testing.T) {
	h := newHarness(t)
	for _, res := range []string{base + "/mcp", base + "/mcp/", "https://DROP.example.com/mcp", "https://drop.example.com:443/mcp"} {
		require.True(t, h.srv.resourceMatches(res), res)
	}
	for _, res := range []string{"https://drop.example.com:8443/mcp", base + "/mcp?x=1", base, "https://evil.example.com/mcp"} {
		require.False(t, h.srv.resourceMatches(res), res)
	}
}
