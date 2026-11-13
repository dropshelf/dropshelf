package oauth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// The sign-in pages look like the dashboard: its role colors in both themes, its logo and its
// buttons, all inline, since the pages' policy loads nothing.
func TestSignInPagesWearTheDashboardTheme(t *testing.T) {
	h := newHarness(t)
	h.sessions.signIn(h.user)
	consent := h.do(httptest.NewRequest(http.MethodGet, authorizeURL(nil), nil))
	require.Equal(t, http.StatusOK, consent.Code, consent.Body.String())
	stopped := h.consent("garbage", "approve", base)
	require.Contains(t, stopped.Header().Get("Content-Type"), "text/html")
	for name, body := range map[string]string{"consent": consent.Body.String(), "error": stopped.Body.String()} {
		require.Contains(t, body, "--primary: #115E59", name)
		require.Contains(t, body, "@media (prefers-color-scheme: dark)", name)
		require.Contains(t, body, "--primary: #14B8A6", name, "the dark theme's primary")
		require.Contains(t, body, `fill="var(--logo-tile)"`, name)
		require.Contains(t, body, `class="wordmark">dropshelf<`, name)
		require.NotContains(t, body, "#1f6feb", name)
	}
	require.Contains(t, consent.Body.String(), `class="btn primary"`)
	require.Contains(t, stopped.Body.String(), "Sign-in stopped")
}
