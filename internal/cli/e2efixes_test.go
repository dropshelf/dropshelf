package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// From the end-to-end run against a local instance.

// Linking an empty folder brings in the live files: a folder left empty would read as every file
// removed, and its next push would take them off the drop.
func TestLinkingAnEmptyFolderWritesTheLiveFiles(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "style.css": "s1"})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("link", "site"), e.err.String())
	require.Equal(t, "one", read(t, e.dir, "index.html"))
	require.Equal(t, "s1", read(t, e.dir, "style.css"))
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Contains(t, e.out.String(), "No changes since the base")
}

// What a push leaves out (Finder's .DS_Store, a .git folder) does not make a folder a site's.
func TestLinkingAFolderWithOnlyLeftOutFilesWritesTheLiveFiles(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{".DS_Store": "x"})
	require.Equal(t, ExitOK, e.run("link", "site"), e.err.String())
	require.Equal(t, "one", read(t, e.dir, "index.html"))
}

// A folder with files of its own keeps them, and they read as edits on the live version.
func TestLinkingAFolderWithFilesKeepsThem(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "style.css": "s1"})
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "mine"})
	require.Equal(t, ExitOK, e.run("link", "site"), e.err.String())
	require.Equal(t, "mine", read(t, e.dir, "index.html"))
	_, err := os.Stat(filepath.Join(e.dir, "style.css"))
	require.True(t, os.IsNotExist(err))
}

func TestCheckoutMakesItsFolder(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("checkout", "-d", "site", "1", "copy/of/site"), e.err.String())
	require.Equal(t, "one", read(t, filepath.Join(e.dir, "copy", "of", "site"), "index.html"))
}

func TestDbPutSaysWhatItWrote(t *testing.T) {
	_, e := dbEnv(t)
	e.stdin = `{"n":1}`
	require.Equal(t, ExitOK, e.run("db", "put", "ballots", "b9", "-d", "votes"), e.err.String())
	require.Equal(t, "ballots: 1 created, 0 replaced, 0 unchanged, 0 recreated; 0 conflicts, 0 invalid lines.\n", e.out.String())
}

// -h starts with how the command is called, positional arguments included, then its flags.
func TestHelpShowsHowACommandIsCalled(t *testing.T) {
	e := newTEnv(t)
	require.Equal(t, ExitOK, e.run("publish", "-h"))
	require.True(t, strings.HasPrefix(e.err.String(), "dropshelf publish: make a version live: publish [version] [--force]"), e.err.String())
	require.Contains(t, e.err.String(), "\nFlags:\n")
	require.Contains(t, e.err.String(), "-force")
	require.Equal(t, ExitOK, e.run("db", "find", "-h"))
	require.Contains(t, e.err.String(), "dropshelf db find <coll> [--where")
	require.Equal(t, ExitOK, e.run("skills", "install", "-h"))
	require.Contains(t, e.err.String(), "dropshelf skills:")
	for name := range commands {
		if name == "completion" {
			continue
		}
		require.Equal(t, ExitOK, e.run(name, "-h"), name)
		require.True(t, strings.HasPrefix(e.err.String(), "dropshelf "+name), "%s: %s", name, e.err.String())
	}
}
