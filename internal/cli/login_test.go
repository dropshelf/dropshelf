package cli

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

func TestTheEnvTokenGoesOnlyToItsInstance(t *testing.T) {
	s := clitest.New(t)
	other := clitest.New(t)
	e := newTEnv(t)
	require.NoError(t, WriteLink(e.dir, &Link{Instance: other.URL, Slug: "x"}, nil))
	e.vars["DROPSHELF_TOKEN"] = "pat-alice"
	e.vars["DROPSHELF_URL"] = s.URL
	require.Equal(t, ExitUsage, e.run("whoami"))
	require.Contains(t, e.err.String(), "DROPSHELF_TOKEN")
	for _, u := range other.SawURLs() {
		require.NotContains(t, u, "/api/v1/me", "the token never reached the folder's instance")
	}
	delete(e.vars, "DROPSHELF_URL")
	require.Equal(t, ExitUsage, e.run("whoami"), "an environment token needs DROPSHELF_URL or --instance")
	require.Equal(t, ExitOK, e.run("whoami", "--instance", other.URL), e.err.String())
}

func TestALoginIgnoresAStrangersCallback(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	follow := e.browser
	e.browser = func(u string) error {
		q, _ := url.Parse(u)
		redirect := q.Query().Get("redirect_uri")
		res, err := http.Get(redirect + "?code=evil&state=wrong")
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		require.Equal(t, http.StatusBadRequest, res.StatusCode)
		return follow(u)
	}
	require.Equal(t, ExitOK, e.run("login", s.URL), e.err.String())
}

func TestLoginTokenIsNeverSentToTheHostALinkNames(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	// Someone else's machine: the folder arrives with its link, nobody is signed in.
	other := newTEnv(t)
	other.dir = e.dir
	other.stdin = "pat-alice\n"
	seen := len(s.SawURLs())
	require.Equal(t, ExitUsage, other.run("login", "--token"))
	require.Len(t, s.SawURLs(), seen, "the token went nowhere")
	require.Contains(t, other.err.String(), "dropshelf login "+s.URL+" --token")
	got, err := other.creds.Get(s.URL)
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestAKeychainSignInLeavesAnotherSessionsFileSignIn(t *testing.T) {
	keyring.MockInit()
	cfg := t.TempDir()
	ssh := &bothStores{keyring: false, file: &FileStore{Path: filepath.Join(cfg, "credentials.json")}}
	ssh.once.Do(func() {})
	require.NoError(t, ssh.Put("https://drops.example", &Credentials{AccessToken: "over-ssh"}))
	desk := &bothStores{file: &FileStore{Path: filepath.Join(cfg, "credentials.json")}}
	require.NoError(t, desk.Put("https://drops.example", &Credentials{AccessToken: "at-desk"}))
	got, err := ssh.Get("https://drops.example")
	require.NoError(t, err)
	require.NotNil(t, got, "the desktop's refresh must not sign the SSH session out")
	require.Equal(t, "over-ssh", got.AccessToken)
	require.NoError(t, desk.Delete("https://drops.example"))
	got, err = ssh.Get("https://drops.example")
	require.NoError(t, err)
	require.Nil(t, got, "a sign-out still clears both")
}

// A token typed by hand is read without echo: the CLI prompts, and reads with ReadSecret, whenever
// one is given, which the binary does when stdin is a terminal, whatever stdout is (a --json run
// redirected to a file still hides it) (agent onboarding review).
func TestTokenLoginAtATerminalPromptsAndHidesTheToken(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	read := false
	e.secret = func() (string, error) { read = true; return "pat-alice", nil }
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token", "--json"), e.err.String())
	require.True(t, read, "the token was read without echo")
	require.Contains(t, e.err.String(), "Paste your personal access token and press Enter")
}

// Piped, it stays silent and reads stdin, as scripts and CI use it.
func TestTokenLoginFromAPipeReadsStdinWithoutAPrompt(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.NotContains(t, e.err.String(), "Paste your personal access token")
}

// At a terminal, Ctrl-C and an empty line end the login with words for a person at a keyboard,
// not advice to pipe a token.
func TestTokenLoginAtATerminalCanBeCancelledOrLeftEmpty(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.secret = func() (string, error) { return "", ErrCancelled }
	require.Equal(t, ExitUsage, e.run("login", s.URL, "--token"))
	require.Contains(t, e.err.String(), "cancelled")
	require.NotContains(t, e.err.String(), "echo")
	e.secret = func() (string, error) { return "", io.EOF }
	require.Equal(t, ExitUsage, e.run("login", s.URL, "--token"))
	require.Contains(t, e.err.String(), "no token was entered")
	e.secret = func() (string, error) { return "", errors.New("the terminal could not be set up") }
	require.NotEqual(t, ExitOK, e.run("login", s.URL, "--token"))
	require.Contains(t, e.err.String(), "the terminal could not be set up", "a read that failed says why")
	require.NotContains(t, e.err.String(), "no token was entered")
	e.secret = func() (string, error) { return "  ", nil }
	require.Equal(t, ExitUsage, e.run("login", s.URL, "--token"))
	require.Contains(t, e.err.String(), "no token was entered")
	c, err := e.creds.Get(s.URL)
	require.NoError(t, err)
	require.Nil(t, c, "nothing was stored")
}

// ReadHiddenLine is the keyboard side of the hidden read, on a terminal in raw mode: Enter ends the
// line, Backspace deletes, Ctrl-C cancels, and Ctrl-D on an empty line is the end of input.
func TestReadHiddenLine(t *testing.T) {
	for in, want := range map[string]string{"abc\r": "abc", "abc\n": "abc", "ab\x7fc\r": "ac", "ab\bc\r": "ac", "\x7f\x7fx\r": "x", "abc": "abc", "ab\x04c\r": "abc"} {
		got, err := ReadHiddenLine(strings.NewReader(in))
		require.NoError(t, err, "%q", in)
		require.Equal(t, want, got, "%q", in)
	}
	// Keys that edited the line before raw mode still do, and no other control key or arrow key
	// ends up in the token.
	for in, want := range map[string]string{"bad\x15good\r": "good", "one two\x17three\r": "one three", "ab\x1b[Dc\r": "abc", "a\x1a\x0cb\r": "ab", "pat-\xc3\xa9\x7f\r": "pat-", "x\x1bOAy\r": "xy"} {
		got, err := ReadHiddenLine(strings.NewReader(in))
		require.NoError(t, err, "%q", in)
		require.Equal(t, want, got, "%q", in)
	}
	_, err := ReadHiddenLine(strings.NewReader("ab\x03cd\r"))
	require.ErrorIs(t, err, ErrCancelled)
	_, err = ReadHiddenLine(strings.NewReader("\x04"))
	require.ErrorIs(t, err, io.EOF)
	_, err = ReadHiddenLine(strings.NewReader(""))
	require.ErrorIs(t, err, io.EOF)
}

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
