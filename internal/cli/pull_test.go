package cli

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// publish, pull and checkout (design 2026-11-11 section 7.4).

func read(t *testing.T, dir, p string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
	require.NoError(t, err)
	return string(b)
}

func exists(dir, p string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p)))
	return err == nil
}

func TestMerge(t *testing.T) {
	root := FileList{"same": ref("s"), "theirs": ref("t1"), "gone": ref("g"), "both": ref("b1"), "already": ref("a1"), "settle1": ref("x1"), "settle2": ref("y1")}
	live := FileList{"same": ref("s"), "theirs": ref("t2"), "both": ref("b2"), "already": ref("a2"), "added": ref("n"), "settle1": ref("x2"), "settle2": ref("y2")}
	local := FileList{"same": ref("s"), "theirs": ref("t1"), "gone": ref("g"), "both": ref("b3"), "already": ref("a2"), "mine-only": ref("m"),
		"settle1": ref("x3"), "settle2": ref("y3")}
	take, remove, conflicts := Merge(root, live, local, []string{"settle1"}, []string{"settle2"})
	require.Equal(t, []string{"added", "settle1", "theirs"}, take, "untouched paths take theirs; settle1 is settled for theirs")
	require.Equal(t, []string{"gone"}, remove, "removed upstream and untouched here is removed")
	require.Equal(t, []string{"both"}, conflicts, "changed on both sides; settle2 is kept as mine; mine-only is left alone")

	_, _, conflicts = Merge(nil, live, local, nil, nil)
	require.Contains(t, conflicts, "theirs", "with the root gone, every difference from live is listed")
	require.NotContains(t, conflicts, "already")
}

// twoVersions links a folder to a drop at v1 and has Bob publish data.js changed as v2.
func twoVersions(t *testing.T) (*clitest.Server, *tenv) {
	t.Helper()
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "data.js": "d1", "chart.js": "c1"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "data.js": "d1", "chart.js": "c1"})
	s.AddVersion("site", v1.ID, clitest.Bob, "New data", map[string]string{"index.html": "one", "data.js": "d2", "chart.js": "c1"}, true)
	return s, e
}

func TestPullWritesNothingOnAConflict(t *testing.T) {
	_, e := twoVersions(t)
	write(t, e.dir, map[string]string{"data.js": "mine"})
	before, _, _ := ReadLink(e.dir)
	require.Equal(t, ExitConflict, e.run("pull"))
	require.Contains(t, e.err.String(), "data.js")
	require.Equal(t, "mine", read(t, e.dir, "data.js"))
	after, _, _ := ReadLink(e.dir)
	require.Equal(t, before, after)
	require.Equal(t, ExitOK, e.run("pull", "--mine", "data.js"), e.err.String())
	require.Equal(t, "mine", read(t, e.dir, "data.js"))
}

func TestPullTakesWhatWasPublished(t *testing.T) {
	s, e := twoVersions(t)
	write(t, e.dir, map[string]string{"chart.js": "c2"})
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, "d2", read(t, e.dir, "data.js"))
	require.Equal(t, "c2", read(t, e.dir, "chart.js"), "the folder's own change stays")
	l, base, _ := ReadLink(e.dir)
	require.Equal(t, s.Drop("site").Live, l.Base)
	require.Equal(t, ref("d2"), base["data.js"])
	require.Equal(t, "Pulled v2 of site: 1 files taken, 0 removed. The folder's own changes are now changes on v2: look at the site, then dropshelf push --publish.\n", e.out.String())
}

func TestPullJSONKeepsTheFoldersOwnChanges(t *testing.T) {
	s, e := twoVersions(t)
	write(t, e.dir, map[string]string{"chart.js": "c2"})
	require.Equal(t, ExitOK, e.run("pull", "--json"), e.err.String())
	require.JSONEq(t, fmt.Sprintf(`{"slug":"site","base":%q,"version":2,"taken":["data.js"],"removed":null}`, s.Drop("site").Live), e.out.String())
	require.Empty(t, e.err.String())
	require.Equal(t, "d2", read(t, e.dir, "data.js"))
	require.Equal(t, "c2", read(t, e.dir, "chart.js"))
	l, base, err := ReadLink(e.dir)
	require.NoError(t, err)
	require.Equal(t, s.Drop("site").Live, l.Base)
	require.Equal(t, ref("c1"), base["chart.js"])
}

func TestPullMovesTheBaseOnlyAfterTheFilesAreInPlace(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	s.AddVersion("site", v1.ID, clitest.Bob, "", map[string]string{"index.html": "two"}, true)
	s.FailFiles = true
	require.Equal(t, ExitFailure, e.run("pull"))
	l, _, _ := ReadLink(e.dir)
	require.Equal(t, v1.ID, l.Base, "a download that fails leaves the old link")
	require.Equal(t, "one", read(t, e.dir, "index.html"))
}

func TestPullFromADraftBaseFetchesTheRootsList(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "data.js": "d1"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "data.js": "d1"})
	write(t, e.dir, map[string]string{"index.html": "mine"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String()) // the base is now a draft on v1
	s.AddVersion("site", v1.ID, clitest.Bob, "", map[string]string{"index.html": "one", "data.js": "d2"}, true)
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, "d2", read(t, e.dir, "data.js"))
	require.Equal(t, "mine", read(t, e.dir, "index.html"))
}

func TestPullAfterARollbackTakesTheRolledBackFilesOut(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"new.js": "n"})
	require.Equal(t, ExitOK, e.run("push", "--publish"), e.err.String())
	s.Publish("site", v1.ID) // the rollback
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.False(t, exists(e.dir, "new.js"), "the rolled-back file is taken out")
}

func TestPullWithRootGoneListsEveryDifference(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"extra.js": "x"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String()) // a draft on v1
	s.AddVersion("site", v1.ID, clitest.Bob, "", map[string]string{"index.html": "two"}, true)
	s.Purge("site", v1.ID)
	require.Equal(t, ExitConflict, e.run("pull"))
	require.Contains(t, e.err.String(), "index.html")
	require.Contains(t, e.err.String(), "no longer kept")
}

func TestPullIntoAnEmptyFolderLinksIt(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "a/b.js": "b"})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("pull", "-d", "site"), e.err.String())
	require.Equal(t, "b", read(t, e.dir, "a/b.js"))
	l, _, _ := ReadLink(e.dir)
	require.Equal(t, "site", l.Slug)
}

func TestPublishTheFoldersDraft(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Contains(t, e.out.String(), "v2 of site is live")
	l, _, _ := ReadLink(e.dir)
	require.Equal(t, s.Drop("site").Live, l.Base)
}

func TestPublishRefusedPrintsWhatChanged(t *testing.T) {
	s, e := twoVersions(t)
	write(t, e.dir, map[string]string{"chart.js": "c2"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, ExitConflict, e.run("publish"))
	require.Contains(t, e.err.String(), "by Bob")
	require.Contains(t, e.err.String(), `"New data"`)
	require.Contains(t, e.err.String(), "data.js (modified)")
	_ = s
}

func TestPublishForce(t *testing.T) {
	s, e := twoVersions(t)
	write(t, e.dir, map[string]string{"chart.js": "c2"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	l, _, _ := ReadLink(e.dir)
	require.Equal(t, ExitOK, e.run("publish", "--force"), e.err.String())
	require.Equal(t, l.Base, s.Drop("site").Live)
}

func TestPublishAnOlderVersionIsARollback(t *testing.T) {
	s, e := twoVersions(t)
	require.Equal(t, ExitOK, e.run("publish", "1"), e.err.String())
	require.Equal(t, s.Drop("site").Versions[0].ID, s.Drop("site").Live)
}

func TestCheckoutOfSomeonesDraftAndAPushBuiltOnIt(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	theirs := s.AddVersion("site", v1.ID, clitest.Bob, "Bob's idea", map[string]string{"index.html": "bob"}, false)
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("checkout", "-d", "site", fmt.Sprint(theirs.Number)), e.err.String())
	require.Equal(t, "bob", read(t, e.dir, "index.html"))
	write(t, e.dir, map[string]string{"index.html": "bob and alice"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, theirs.ID, lastPlan(t, s)["base"])
	e.dir = t.TempDir()
	write(t, e.dir, map[string]string{"x": "y"})
	require.Equal(t, ExitUsage, e.run("checkout", "-d", "site", "1"), "only into an empty folder")
}

func TestThenPushPublishKeepsBothWritersFiles(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "data.js": "d1", "chart.js": "c1"})
	a := newTEnv(t)
	a.signedIn(s)
	linkedTo(t, a, s, "site", map[string]string{"index.html": "one", "data.js": "d1", "chart.js": "c1"})
	write(t, a.dir, map[string]string{"chart.js": "c2"})
	s.AddVersion("site", v1.ID, clitest.Bob, "Bob's data", map[string]string{"index.html": "one", "data.js": "d2", "chart.js": "c1"}, true)

	require.Equal(t, ExitConflict, a.run("push", "--publish"))
	require.Equal(t, ExitOK, a.run("pull"), a.err.String())
	require.Equal(t, ExitOK, a.run("push", "--publish"), a.err.String())
	d := s.Drop("site")
	var live *clitest.Version
	for _, v := range d.Versions {
		if v.ID == d.Live {
			live = v
		}
	}
	require.Equal(t, "d2", string(live.Files["data.js"]))
	require.Equal(t, "c2", string(live.Files["chart.js"]))
	_ = strings.Contains
}

// Two files changed on both sides: a pull naming only one of them still writes nothing, so every
// decision goes in one pull, each file named with --theirs or --mine (the skills teach this).
func TestPullSettlesSeveralConflictsInOneRun(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "data.js": "d1"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "data.js": "d1"})
	s.AddVersion("site", v1.ID, clitest.Bob, "Both", map[string]string{"index.html": "theirs", "data.js": "d2"}, true)
	write(t, e.dir, map[string]string{"index.html": "mine", "data.js": "mine"})

	require.Equal(t, ExitConflict, e.run("pull", "--theirs", "index.html"))
	require.Equal(t, "mine", read(t, e.dir, "index.html"), "one decision of two writes nothing")
	require.Equal(t, ExitOK, e.run("pull", "--theirs", "index.html", "--mine", "data.js"), e.err.String())
	require.Equal(t, "theirs", read(t, e.dir, "index.html"))
	require.Equal(t, "mine", read(t, e.dir, "data.js"))
}

func TestPullRefusesAPathOutsideTheFolder(t *testing.T) {
	s := clitest.New(t)
	files := map[string]string{"index.html": "one"}
	_, v1 := s.AddDrop("site", clitest.Alice, files)
	e := newTEnv(t)
	parent := t.TempDir()
	e.dir = filepath.Join(parent, "folder")
	require.NoError(t, os.Mkdir(e.dir, 0o755))
	e.signedIn(s)
	linkedTo(t, e, s, "site", files)
	evil := map[string]string{"index.html": "one", "../zz-evil.txt": "pwned"}
	for i := range 25 {
		evil[fmt.Sprintf("f%02d.txt", i)] = "x"
	}
	s.AddVersion("site", v1.ID, clitest.Bob, "", evil, true)
	require.NotEqual(t, ExitOK, e.run("pull"))
	_, err := os.Stat(filepath.Join(parent, "zz-evil.txt"))
	require.ErrorIs(t, err, os.ErrNotExist, "nothing was written outside the folder")
}

func TestPullLeavesTheFoldersOwnDraftAlone(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	draft, _, _ := ReadLink(e.dir)
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Contains(t, e.out.String(), "up to date")
	l, _, _ := ReadLink(e.dir)
	require.Equal(t, draft.Base, l.Base, "the folder stays built on its own draft")
}

func TestPullHandlesAFileBecomingAFolder(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "a": "file"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "a": "file"})
	v2 := s.AddVersion("site", v1.ID, clitest.Bob, "", map[string]string{"index.html": "one", "a/b": "nested"}, true)
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, "nested", read(t, e.dir, "a/b"))
	s.AddVersion("site", v2.ID, clitest.Bob, "", map[string]string{"index.html": "one", "a": "file again"}, true)
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, "file again", read(t, e.dir, "a"))
}

func TestPullDoesNotWriteThroughASymlink(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	elsewhere := t.TempDir()
	require.NoError(t, os.Symlink(elsewhere, filepath.Join(e.dir, "assets")))
	s.AddVersion("site", v1.ID, clitest.Bob, "", map[string]string{"index.html": "one", "assets/x.css": "x"}, true)
	_ = e.run("pull")
	_, err := os.Stat(filepath.Join(elsewhere, "x.css"))
	require.ErrorIs(t, err, os.ErrNotExist, "nothing was written through the link")
}

func TestPullDoesNotWriteLeftOutPaths(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	s.AddVersion("site", v1.ID, clitest.Bob, "", map[string]string{"index.html": "two", ".dropshelfignore": "*.html\n", ".envrc": "x", ".dropshelf/x": "y"}, true)
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, "two", read(t, e.dir, "index.html"))
	for _, p := range []string{".dropshelfignore", ".envrc", ".dropshelf/x"} {
		require.False(t, exists(e.dir, p), p)
	}
}

func TestARefusalNamesThePublisher(t *testing.T) {
	s, e := twoVersions(t)
	write(t, e.dir, map[string]string{"chart.js": "c2"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, ExitConflict, e.run("publish"))
	require.Contains(t, e.err.String(), "by Bob")
	require.NotContains(t, e.err.String(), "by U2")
	_ = s
}

func TestPullDoesNotWriteThroughAnotherSpellingOfALeftOutFolder(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	s.AddVersion("site", v1.ID, clitest.Alice, "", map[string]string{"index.html": "two", "Node_Modules/evil.js": "x", "THUMBS.DB": "y"}, true)
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, "two", read(t, e.dir, "index.html"))
	require.False(t, exists(e.dir, "node_modules/evil.js"))
	require.False(t, exists(e.dir, "Node_Modules/evil.js"))
	require.False(t, exists(e.dir, "Thumbs.db"))
}

// A folder linked while its drop held only drafts has no base; once someone publishes, it pulls the
// published files as built on nothing, and is told to before a push.
func TestAFolderLinkedToADraftsOnlyDropSyncsAfterItsFirstPublish(t *testing.T) {
	s := clitest.New(t)
	d, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "draft"})
	d.Live, v1.Status = "", "ready"
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "mine", "local.css": "x"})
	require.Equal(t, ExitOK, e.run("link", "site"), e.err.String())
	v2 := s.AddVersion("site", v1.ID, clitest.Alice, "Launch", map[string]string{"index.html": "draft", "new.js": "n"}, true)

	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Contains(t, e.out.String(), "v2")
	plans := len(s.Plans())
	require.Equal(t, ExitConflict, e.run("push"))
	require.Contains(t, e.err.String(), "dropshelf pull")
	require.Len(t, s.Plans(), plans, "nothing was planned")

	require.Equal(t, ExitConflict, e.run("pull"))
	require.Contains(t, e.err.String(), "index.html")
	require.NotContains(t, e.err.String(), "local.css", "a file only this folder holds is left alone")
	require.Equal(t, ExitOK, e.run("pull", "--mine", "index.html"), e.err.String())
	require.Equal(t, "n", read(t, e.dir, "new.js"))
	require.Equal(t, "x", read(t, e.dir, "local.css"))
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, v2.ID, lastPlan(t, s)["base"])
}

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

func TestCheckoutMakesItsFolder(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("checkout", "-d", "site", "1", "copy/of/site"), e.err.String())
	require.Equal(t, "one", read(t, filepath.Join(e.dir, "copy", "of", "site"), "index.html"))
}

func TestUseArchiveChoosesByBytes(t *testing.T) {
	want := FileList{"big.bin": {Size: 1000}}
	var small []string
	for i := range 30 {
		p := fmt.Sprintf("s%d.txt", i)
		want[p] = FileRef{Size: 1}
		small = append(small, p)
	}
	require.False(t, useArchive(small, want), "30 small files beside a large one go one by one")
	three := FileList{"a": {Size: 40}, "b": {Size: 20}, "c": {Size: 20}, "d": {Size: 10}, "e": {Size: 10}}
	require.True(t, useArchive([]string{"a", "b", "c"}, three), "80% of the bytes take the archive")
	require.False(t, useArchive(nil, three))
}

// manyChanged is a drop with one large unchanged file and n small ones Bob changed since the folder's
// base, so a pull fetches the n small files one by one.
func manyChanged(t *testing.T, n int) (*clitest.Server, *tenv) {
	t.Helper()
	s := clitest.New(t)
	files := map[string]string{"big.bin": strings.Repeat("x", 100_000)}
	for i := range n {
		files[fmt.Sprintf("p%d.html", i)] = "old"
	}
	_, v1 := s.AddDrop("site", clitest.Alice, files)
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", files)
	next := map[string]string{"big.bin": files["big.bin"]}
	for i := range n {
		next[fmt.Sprintf("p%d.html", i)] = "new"
	}
	s.AddVersion("site", v1.ID, clitest.Bob, "New pages", next, true)
	return s, e
}

// fileWatch is a transport that sees each single-file download: it can hold requests until enough
// are in flight, and fail the nth.
type fileWatch struct {
	mu       sync.Mutex
	inFlight int
	most     int
	seen     int
	failAt   int
	gate     int
	opened   chan struct{}
}

func (w *fileWatch) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.Contains(r.URL.Path, "/files/") {
		return http.DefaultTransport.RoundTrip(r)
	}
	w.mu.Lock()
	w.seen++
	n := w.seen
	w.inFlight++
	w.most = max(w.most, w.inFlight)
	if w.gate > 0 && w.inFlight >= w.gate {
		close(w.opened)
		w.gate = 0
	}
	opened := w.opened
	w.mu.Unlock()
	defer func() { w.mu.Lock(); w.inFlight--; w.mu.Unlock() }()
	if opened != nil {
		select {
		case <-opened:
		case <-time.After(2 * time.Second):
		}
	}
	if n == w.failAt {
		return &http.Response{StatusCode: 500, Header: http.Header{"Content-Type": {"application/problem+json"}},
			Body: http.NoBody, Request: r}, nil
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestPullFetchesInParallel(t *testing.T) {
	_, e := manyChanged(t, 10)
	w := &fileWatch{gate: fetchWorkers, opened: make(chan struct{})}
	e.http = &http.Client{Transport: w}
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, fetchWorkers, w.most, "six files at a time, never more")
	require.Equal(t, "new", read(t, e.dir, "p9.html"))
}

func TestPullFailingMidwayLeavesNoTempAndNoPartialFile(t *testing.T) {
	_, e := manyChanged(t, 10)
	e.http = &http.Client{Transport: &fileWatch{failAt: 3}}
	require.NotEqual(t, ExitOK, e.run("pull"))
	for i := range 10 {
		require.Equal(t, "old", read(t, e.dir, fmt.Sprintf("p%d.html", i)), "nothing is written when a download fails")
	}
	entries, err := os.ReadDir(filepath.Join(e.dir, linkDir))
	require.NoError(t, err)
	for _, x := range entries {
		require.False(t, strings.HasPrefix(x.Name(), "pull-"), "no temp left: %s", x.Name())
	}
}

func TestPullStreamsTheArchive(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "big.bin": strings.Repeat("y", 50_000)})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitOK, e.run("checkout", "-d", "site", "1"), e.err.String())
	require.Equal(t, "one", read(t, e.dir, "index.html"))
	entries, err := os.ReadDir(filepath.Join(e.dir, linkDir))
	require.NoError(t, err)
	for _, x := range entries {
		require.False(t, strings.HasPrefix(x.Name(), "pull-"), "no temp left: %s", x.Name())
	}
	archived := false
	for _, u := range s.URLs {
		archived = archived || strings.HasSuffix(u, "/archive")
	}
	require.True(t, archived, "a checkout of the whole version takes the archive")
}
