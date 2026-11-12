package cli

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// From the review of Tasks 21 and 22.

func TestTreeFollowsASymlinkedFolder(t *testing.T) {
	real := t.TempDir()
	write(t, real, map[string]string{"index.html": "x"})
	link := filepath.Join(t.TempDir(), "site")
	require.NoError(t, os.Symlink(real, link))
	tree, err := ScanTree(link, nil)
	require.NoError(t, err)
	require.Equal(t, FileList{"index.html": ref("x")}, tree.Files)
}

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

func TestDoubleDashEndsTheFlags(t *testing.T) {
	a := &app{env: Env{Stderr: io.Discard}}
	fs := a.flags("x")
	pos, err := parse(fs, []string{"a", "--", "-x", "y", "--json"})
	require.NoError(t, err)
	require.Equal(t, []string{"a", "-x", "y", "--json"}, pos)
	require.False(t, a.json, "nothing after -- is a flag")
}
