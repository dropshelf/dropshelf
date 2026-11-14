package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

func TestLinkRefusesALinkedFolder(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("one", clitest.Alice, map[string]string{"index.html": "x"})
	s.AddDrop("two", clitest.Alice, map[string]string{"index.html": "y"})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("link", "one"), e.err.String())
	require.Equal(t, ExitUsage, e.run("link", "two"))
	require.Contains(t, e.err.String(), "already linked")
	l, _, _ := ReadLink(e.dir)
	require.Equal(t, "one", l.Slug)
	require.Equal(t, ExitOK, e.run("link", "two", "--force"), e.err.String())
}

func TestAMissingOrMismatchedBaseListIsRefused(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, WriteLink(dir, &Link{Instance: "https://x", Slug: "s", Base: "D1"}, FileList{"a": ref("a")}))
	require.NoError(t, writeAtomic(filepath.Join(dir, linkDir, "link.json"), &Link{Instance: "https://x", Slug: "s", Base: "D2"}))
	_, _, err := ReadLink(dir)
	require.Error(t, err, "a list written for another base")
	require.Contains(t, err.Error(), "dropshelf link s --force", "pull reads the link too, so the repair is a new link")
	require.NoError(t, os.Remove(filepath.Join(dir, linkDir, "base.json")))
	_, _, err = ReadLink(dir)
	require.Error(t, err, "a base with no list")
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
