package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
	"github.com/dropshelf/dropshelf/internal/client"
)

// From the review of Tasks 23 and 24.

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

func TestInlineBudgetCountsTheEncodedBytes(t *testing.T) {
	e := newTEnv(t)
	a := &app{env: Env{Dir: e.dir}}
	files := FileList{}
	page := strings.Repeat("<td>&</td>", 25<<10) // 250 KB of markup, each byte of < > & six when escaped
	for i := range 16 {
		p := fmt.Sprintf("p%02d.html", i)
		write(t, e.dir, map[string]string{p: page})
		files[p] = ref(page)
	}
	body := client.PlanBody{Changes: map[string]*client.PlanFile{}}
	require.NoError(t, a.addChanges(&body, Compare(nil, files), files))
	raw, err := client.Encode(body)
	require.NoError(t, err)
	require.Less(t, len(raw), 6<<20, "the plan stays under the API's body cap")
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

func TestPushRecoversALostCommitAnswer(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	s.LoseCommitAnswer = true
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	l, _, _ := ReadLink(e.dir)
	d := s.Drop("site")
	require.Equal(t, d.Versions[len(d.Versions)-1].ID, l.Base, "the link names the version the lost answer was for")
	require.Equal(t, ExitOK, e.run("push"))
	require.Contains(t, e.out.String(), "Nothing changed")
	_ = json.Marshal
}
