package cli

import (
	"os"
	"path/filepath"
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

// At a terminal, login --token says what it waits for and reads the token without showing it: a
// member typing it into their own terminal, as start.md asks, must not face a silent prompt they
// may take for a hang, or see the token on screen (agent onboarding review).
func TestTokenLoginAtATerminalPromptsAndHidesTheToken(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.terminal = true
	read := false
	e.secret = func() (string, error) { read = true; return "pat-alice", nil }
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.True(t, read, "the token was read without echo")
	require.Contains(t, e.err.String(), "Paste your personal access token and press Enter")
}

// Piped, it stays silent and reads stdin, as scripts and CI use it.
func TestTokenLoginFromAPipeReadsStdinWithoutAPrompt(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.stdin = "pat-alice\n"
	e.secret = func() (string, error) { t.Fatal("not a terminal: stdin is read"); return "", nil }
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.NotContains(t, e.err.String(), "Paste your personal access token")
}
