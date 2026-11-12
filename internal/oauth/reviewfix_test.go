package oauth

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// From the branch review of drop-cli.

// The CLI names the instance as its person typed it, and an operator may write publicBaseURL with
// a default port or capitals: both spell the same address, and the CLI's sign-in works for either.
func TestTheCLIClientIsKnownByAnySpellingOfTheInstance(t *testing.T) {
	h := newHarness(t)
	for _, inst := range []string{"https://DROP.example.com", "https://drop.example.com:443", "HTTPS://drop.example.com/"} {
		id := inst + CLIClientPath
		if inst == "HTTPS://drop.example.com/" {
			id = "HTTPS://drop.example.com" + CLIClientPath
		}
		require.True(t, h.srv.clientAllowed(id), id)
		c, err := h.srv.client(t.Context(), id)
		require.NoError(t, err, id)
		require.Equal(t, "dropshelf CLI", c.Name)
		require.True(t, h.srv.resourceAllowed(id, inst), inst)
	}
	require.False(t, h.srv.clientAllowed("https://drop.example.com:8443"+CLIClientPath))
	require.False(t, h.srv.resourceAllowed(base+CLIClientPath, "https://drop.example.com:8443"))
	require.False(t, h.srv.clientAllowed("https://evil.example.com"+CLIClientPath))
}
