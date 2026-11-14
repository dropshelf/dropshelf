package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// The folder: its link, its files and what it leaves out (design 2026-11-11 sections 7.1, 7.5).

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}
}

func hashOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func ref(s string) FileRef { return FileRef{SHA256: hashOf(s), Size: int64(len(s))} }

func TestTreeSkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"index.html": "x"})
	outside := filepath.Join(t.TempDir(), "secret.txt")
	require.NoError(t, os.WriteFile(outside, []byte("secret"), 0o644))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "secret.txt")))
	tree, err := ScanTree(dir, nil)
	require.NoError(t, err)
	require.Equal(t, FileList{"index.html": ref("x")}, tree.Files)
	require.Equal(t, []Skip{{"secret.txt", "symlink"}}, tree.Skipped)
}

func TestTreeRefusesCaseCollisions(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"img/Logo.png": "a", "img/logo.png": "b"})
	if entries, _ := os.ReadDir(filepath.Join(dir, "img")); len(entries) < 2 {
		t.Skip("this file system folds case, so the two cannot exist side by side")
	}
	_, err := ScanTree(dir, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Logo.png")
	require.Contains(t, err.Error(), "logo.png")
}

func TestTreeUsesForwardSlashes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{filepath.Join("a", "b", "c.js"): "c"})
	tree, err := ScanTree(dir, nil)
	require.NoError(t, err)
	require.Contains(t, tree.Files, "a/b/c.js")
}

func TestTreeLeavesDotfilesOutButKeepsWellKnown(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"index.html": "x", ".env": "SECRET=1", ".git/config": "c", "node_modules/x/i.js": "n",
		"a/.hidden": "h", ".well-known/security.txt": "s", ".DS_Store": "d", ".dropshelf/link.json": "{}"})
	tree, err := ScanTree(dir, nil)
	require.NoError(t, err)
	require.Equal(t, FileList{"index.html": ref("x"), ".well-known/security.txt": ref("s")}, tree.Files)
	skipped := map[string]bool{}
	for _, s := range tree.Skipped {
		skipped[s.Path] = true
	}
	for _, p := range []string{".env", ".git", "node_modules", "a/.hidden", ".DS_Store", ".dropshelf"} {
		require.True(t, skipped[p], p)
	}
}

func TestTreeHonoursDropshelfignore(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"index.html": "x", "notes/plan.md": "p", "draft.psd": "d", ignoreFile: "notes/\n*.psd\n"})
	tree, err := ScanTree(dir, nil)
	require.NoError(t, err)
	require.Equal(t, FileList{"index.html": ref("x")}, tree.Files)
}

func TestALeftOutPathTheBaseHoldsIsCarried(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"index.html": "x", ".nojekyll": ""})
	base := FileList{"index.html": ref("x"), ".nojekyll": ref("")}
	tree, err := ScanTree(dir, base)
	require.NoError(t, err)
	require.Equal(t, base, tree.Files)
	require.True(t, Compare(base, tree.Files).Empty(), "a carried path is no change and no removal")
	// Carried even when the folder no longer has it.
	require.NoError(t, os.Remove(filepath.Join(dir, ".nojekyll")))
	tree, err = ScanTree(dir, base)
	require.NoError(t, err)
	require.True(t, Compare(base, tree.Files).Empty())
}

func TestCompare(t *testing.T) {
	base := FileList{"a": ref("1"), "b": ref("2"), "c": ref("3")}
	local := FileList{"a": ref("1"), "b": ref("two"), "d": ref("4")}
	require.Equal(t, Diff{Added: []string{"d"}, Modified: []string{"b"}, Removed: []string{"c"}}, Compare(base, local))
	require.True(t, Compare(base, base).Empty())
}

func TestWriteLinkIsAtomic(t *testing.T) {
	dir := t.TempDir()
	l := &Link{Instance: "https://drop.example.com", Slug: "x", Base: "D1"}
	require.NoError(t, WriteLink(dir, l, FileList{"index.html": ref("x")}))
	got, base, err := ReadLink(dir)
	require.NoError(t, err)
	require.Equal(t, l, got)
	require.Equal(t, FileList{"index.html": ref("x")}, base)
	entries, err := os.ReadDir(filepath.Join(dir, linkDir))
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	require.ElementsMatch(t, []string{"base.json", "link.json"}, names, "no temporary file is left behind")
	none, _, err := ReadLink(t.TempDir())
	require.NoError(t, err)
	require.Nil(t, none)
}

func TestStatusSaysWhatWasPublishedSince(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("dash", clitest.Alice, map[string]string{"index.html": "one", "data.js": "d1"})
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "one", "data.js": "d1"})
	require.Equal(t, ExitOK, e.run("link", "dash"), e.err.String())
	l, _, err := ReadLink(e.dir)
	require.NoError(t, err)
	require.Equal(t, v1.ID, l.Base)

	write(t, e.dir, map[string]string{"index.html": "mine"})
	s.AddVersion("dash", v1.ID, clitest.Bob, "New pricing table", map[string]string{"index.html": "one", "data.js": "d2"}, true)
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "Base: v1 (was live)")
	require.Contains(t, out, "~ index.html")
	require.Contains(t, out, `Published since: v2 by Bob`)
	require.Contains(t, out, `"New pricing table". Pull before publishing.`)

	require.Equal(t, ExitOK, e.run("diff", "index.html"), e.err.String())
	require.Equal(t, "-one\n+mine\n", e.out.String())
}

func TestLinkToADropYouCannotEditIs403(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("theirs", clitest.Bob, map[string]string{"index.html": "x"})
	e := newTEnv(t)
	e.signedIn(s)
	require.Equal(t, ExitFailure, e.run("link", "theirs"))
	require.Contains(t, e.err.String(), "Only the owner")
	l, _, err := ReadLink(e.dir)
	require.NoError(t, err)
	require.Nil(t, l, "nothing is linked")
	_ = strings.Contains
}

func TestTreeFollowsASymlinkedFolder(t *testing.T) {
	real := t.TempDir()
	write(t, real, map[string]string{"index.html": "x"})
	link := filepath.Join(t.TempDir(), "site")
	require.NoError(t, os.Symlink(real, link))
	tree, err := ScanTree(link, nil)
	require.NoError(t, err)
	require.Equal(t, FileList{"index.html": ref("x")}, tree.Files)
}

func TestLeftOutKnowsWindowsSpellings(t *testing.T) {
	defer func(w bool) { onWindows = w }(onWindows)
	onWindows = true
	for _, p := range []string{"GIT~1/hooks/pre-commit", "NODE_M~1/x.js", "node_modules./x.js", "node_modules /x.js", ".dropshelf./link.json"} {
		require.NotEmpty(t, leftOut(p, false, nil), p)
	}
	require.Empty(t, leftOut("fonts/a~b.woff", false, nil))
	onWindows = false
	require.Empty(t, leftOut("GIT~1/x", false, nil), "a ~ in a name is only an alias on Windows")
}

func TestNameCheckRefusesInvalidUTF8(t *testing.T) {
	require.ErrorContains(t, checkName("pages/caf\xe9.html"), `"pages/caf\xe9.html"`)
	require.NoError(t, checkName("pages/café.html"))
}
