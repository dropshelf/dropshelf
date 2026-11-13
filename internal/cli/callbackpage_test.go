package cli

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// The page the browser lands on after the sign-in looks like the instance's consent page: the
// dashboard's colors in both themes, its logo, and the message on a card.
func TestTheSignInCallbackPageWearsTheDashboardTheme(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	var page string
	e.browser = func(u string) error {
		res, err := http.Get(u)
		if err != nil {
			return err
		}
		b, _ := io.ReadAll(res.Body)
		page = string(b)
		return res.Body.Close()
	}
	require.Equal(t, ExitOK, e.run("login", s.URL), e.err.String())
	require.Contains(t, page, "--primary: #115E59")
	require.Contains(t, page, "@media (prefers-color-scheme: dark)")
	require.Contains(t, page, `fill="var(--logo-tile)"`)
	require.Contains(t, page, `<div class="card">`)
	require.Contains(t, page, "You can close this tab; the terminal finishes signing in.")
}

func TestTheSignInCallbackPageEscapesTheReason(t *testing.T) {
	page := callbackPage(failure("the sign-in was refused: <script>alert(1)</script>"))
	require.Contains(t, page, "Sign-in stopped")
	require.Contains(t, page, "&lt;script&gt;")
	require.NotContains(t, page, "<script>")
}
