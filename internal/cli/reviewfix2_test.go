package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// From the second branch review of drop-cli.

// A folder linked while its drop held only drafts pushes a draft, which is built on no files at
// all. When a version is published since, a pull takes what only that version changed, as it would
// for a folder built on a published version: an unknown root would make every difference a conflict.
func TestAFolderWhoseDraftIsBuiltOnNothingPullsWithoutConflicts(t *testing.T) {
	s := clitest.New(t)
	d, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "draft"})
	d.Live, v1.Status = "", "ready"
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "mine"})
	require.Equal(t, ExitOK, e.run("link", "site"), e.err.String())
	require.Equal(t, ExitOK, e.run("push"), e.err.String())

	s.AddVersion("site", "", clitest.Alice, "Launch", map[string]string{"index.html": "mine", "new.js": "n"}, true)
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, "n", read(t, e.dir, "new.js"))
	require.Equal(t, "mine", read(t, e.dir, "index.html"))
}

// A push never reads through a symlink, so a pull never writes through one either: a published
// path under a symlinked folder, or a published file where the folder holds a symlink, is left as
// it is, whatever the symlink points at inside the folder.
func TestPullDoesNotWriteThroughASymlinkInTheFolder(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"node_modules/pkg/index.js": "safe", ".git/hooks/pre-commit": "safe"})
	require.NoError(t, os.Symlink("node_modules/pkg", filepath.Join(e.dir, "lib")))
	require.NoError(t, os.Symlink(".git/hooks/pre-commit", filepath.Join(e.dir, "hook.sh")))

	s.AddVersion("site", v1.ID, clitest.Bob, "Scripts", map[string]string{"index.html": "one", "lib/index.js": "evil", "hook.sh": "evil"}, true)
	_ = e.run("pull")
	require.Equal(t, "safe", read(t, e.dir, "node_modules/pkg/index.js"))
	require.Equal(t, "safe", read(t, e.dir, ".git/hooks/pre-commit"))
}

// An unreadable link is repaired by the commands that replace or remove it, and every other command
// says which those are.
func TestAnUnreadableLinkIsRepairedByUnlinkOrLinkForce(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "one", ".dropshelf/link.json": "{trunc"})

	require.NotEqual(t, ExitOK, e.run("status"))
	require.Contains(t, e.err.String(), "dropshelf unlink")
	require.Equal(t, ExitOK, e.run("link", "site", "--force"), e.err.String())
	require.Equal(t, ExitOK, e.run("status"), e.err.String())

	write(t, e.dir, map[string]string{".dropshelf/link.json": "{trunc"})
	require.Equal(t, ExitOK, e.run("unlink"), e.err.String())
	_, err := os.Stat(filepath.Join(e.dir, ".dropshelf"))
	require.True(t, os.IsNotExist(err))
}

// A link whose base list is gone names a command that can run: pull cannot, since it reads the
// link too, but link --force can, on the instance the link names.
func TestALinkWithoutItsBaseListNamesARepairThatRuns(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	require.NoError(t, os.Remove(filepath.Join(e.dir, ".dropshelf", "base.json")))

	require.NotEqual(t, ExitOK, e.run("push"))
	require.Contains(t, e.err.String(), "dropshelf link site --force")
	require.Equal(t, ExitOK, e.run("link", "site", "--force"), e.err.String())
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
}

// Flags may come before the subcommand, as they may everywhere else.
func TestAssetsSubcommandAfterFlags(t *testing.T) {
	_, e := assetsEnv(t)
	require.Equal(t, ExitOK, e.run("assets", "-d", "board", "rm", "A1", "--yes"), e.err.String())
	require.Equal(t, ExitOK, e.run("assets", "-d", "board", "--json"))
	require.NotContains(t, e.out.String(), `"A1"`)
	require.Equal(t, ExitUsage, e.run("assets", "-d", "board", "frobnicate"))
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
