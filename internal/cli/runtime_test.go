package cli

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// countingCreds counts reads of the stored sign-in, which on macOS each start /usr/bin/security.
type countingCreds struct {
	CredStore
	gets int
}

func (c *countingCreds) Get(instance string) (*Credentials, error) {
	c.gets++
	return c.CredStore.Get(instance)
}

func TestTheSignInIsReadOncePerCommand(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"a.html": "a", "b.html": "b", "c.html": "c", "d.html": "d", "e.html": "e"})
	counting := &countingCreds{CredStore: e.creds}
	e.credStore = counting
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, 1, counting.gets, "one read of the stored sign-in for the whole push")
}

func TestOpenWithoutATerminalOnlyPrints(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	opened := 0
	e.browser = func(string) error { opened++; return nil }
	require.Equal(t, ExitOK, e.run("open", "-d", "site"), e.err.String())
	require.Contains(t, e.out.String(), "site")
	require.Zero(t, opened, "an agent's run, with no terminal, gets the address and no browser")
	e.terminal = true
	require.Equal(t, ExitOK, e.run("open", "-d", "site"), e.err.String())
	require.Equal(t, 1, opened)
}

// deploysListed counts the versions listings the fake saw since from.
func deploysListed(s *clitest.Server, from int) int {
	n := 0
	for _, u := range s.URLs[from:] {
		if strings.HasSuffix(strings.SplitN(u, "?", 2)[0], "/deploys") {
			n++
		}
	}
	return n
}

// A refused publish words its message from the versions list it already read, not a second one.
func TestARefusedPublishReadsTheVersionsOnce(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	s.AddVersion("site", v1.ID, clitest.Bob, "Bob's", map[string]string{"index.html": "bob"}, true)
	before := len(s.URLs)
	require.Equal(t, ExitConflict, e.run("publish"), e.err.String())
	require.Contains(t, e.err.String(), "Bob")
	require.Equal(t, 1, deploysListed(s, before), "%v", s.URLs[before:])
}

// The sign-in is read once, but its expiry is still checked on every request: a long command that
// outlives the access token refreshes it, as it did before the read was kept.
func TestTheKeptSignInStillRefreshesWhenItExpires(t *testing.T) {
	s := clitest.New(t)
	s.AccessTTL = 600
	e := newTEnv(t)
	require.Equal(t, ExitOK, e.run("login", s.URL, "--skills", "no"), e.err.String())
	counting := &countingCreds{CredStore: e.creds}
	e.credStore = counting
	env := e.envFor()
	env.HTTP = http.DefaultClient // what Run sets when none is given
	a := &app{env: env, ctx: context.Background()}
	c, _, err := a.client()
	require.NoError(t, err)
	first, err := c.Token(context.Background())
	require.NoError(t, err)
	before := s.Refreshes
	e.now = e.now.Add(20 * time.Minute)
	second, err := c.Token(context.Background())
	require.NoError(t, err)
	require.Equal(t, before+1, s.Refreshes, "the expired access token is refreshed")
	require.NotEqual(t, first, second)
	third, err := c.Token(context.Background())
	require.NoError(t, err)
	require.Equal(t, second, third)
	require.Equal(t, 1, counting.gets, "and the store is still read once")
}
