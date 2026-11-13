package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	require.Contains(t, e.out.String(), "push --publish")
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
