package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	srvconfig "github.com/dropshelf/dropshelf/internal/config"
)

// A browser of the agent's own: no sign-in, a cookie jar, and redirects followed only on request.
func (s *realServer) freshBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	return &http.Client{Transport: s.HTTP.Transport, Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func browserGet(t *testing.T, c *http.Client, u string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("GET", u, nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "text/html")
	res, err := c.Do(req)
	require.NoError(t, err)
	b, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	_ = res.Body.Close()
	return res, string(b)
}

func TestOpenLinkPrintsALinkAndOpensNoBrowser(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "<h1>lunch</h1>"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	opened := 0
	e.browser = func(string) error { opened++; return nil }
	e.terminal = true
	e.out.Reset()
	e.err.Reset()
	require.Equal(t, ExitOK, e.run("open", "--link", "lunch"), e.err.String())
	link := strings.TrimSpace(e.out.String())
	require.True(t, strings.HasPrefix(link, s.URL+"/auth/link?code=odl_"), link)
	require.NotContains(t, link, "\n", "stdout is the link alone")
	require.Zero(t, opened, "the link is for the agent's own browser, never the person's")
	require.Equal(t, "Open this in your own browser within 60 minutes. It works once and signs that browser in to lunch for 60 minutes. Do not show it or send it anywhere.\n", e.err.String())

	e.out.Reset()
	e.err.Reset()
	require.Equal(t, ExitOK, e.run("open", "--link", "lunch", "--json"), e.err.String())
	require.Contains(t, e.err.String(), "Do not show it or send it anywhere.", "the warning reaches an agent on --json too, on stderr")
	var out map[string]any
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &out), e.out.String())
	require.Contains(t, out["url"], "/auth/link?code=odl_")
	require.NotEmpty(t, out["expiresAt"])
	require.EqualValues(t, 3600, out["sessionSeconds"])
}

// The whole path an agent takes: ask with the CLI, open in a browser that has never signed in, land
// on the page, and find every other drop still closed.
func TestABrowserOpensTheLinkAndReachesOnlyThatDrop(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "<h1>lunch</h1>", "about.html": "<h1>about</h1>"})
	s.addDrop(s.alice(), "dinner", map[string]string{"index.html": "<h1>dinner</h1>"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	e.out.Reset()
	require.Equal(t, ExitOK, e.run("open", "--link", "--path", "/about.html", "lunch"), e.err.String())
	link := strings.TrimSpace(e.out.String())

	b := s.freshBrowser(t)
	res, _ := browserGet(t, b, link)
	require.Equal(t, http.StatusSeeOther, res.StatusCode)
	require.Equal(t, s.dropURL("lunch")+"/about.html", res.Header.Get("Location"))
	res, body := browserGet(t, b, res.Header.Get("Location"))
	require.Equal(t, http.StatusOK, res.StatusCode, body)
	require.Contains(t, body, "<h1>about</h1>")

	res, _ = browserGet(t, b, s.dropURL("dinner")+"/")
	require.Equal(t, http.StatusFound, res.StatusCode, "another drop sends the browser to sign in")
	require.Contains(t, res.Header.Get("Location"), "/auth/login")
	res, _ = browserGet(t, b, s.URL+"/api/v1/me")
	require.Equal(t, http.StatusUnauthorized, res.StatusCode, "the dashboard's API is not reached")

	res, body = browserGet(t, s.freshBrowser(t), link)
	require.Equal(t, http.StatusGone, res.StatusCode, "the link works once")
	require.Contains(t, body, "This link has been used or has expired.")
}

func TestOpenLinkToAVersion(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "<h1>two</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Two"), e.err.String())
	e.out.Reset()
	require.Equal(t, ExitOK, e.run("open", "--link", "--version", "2"), e.err.String())
	b := s.freshBrowser(t)
	res, _ := browserGet(t, b, strings.TrimSpace(e.out.String()))
	require.Equal(t, http.StatusSeeOther, res.StatusCode)
	res, body := browserGet(t, b, res.Header.Get("Location"))
	require.Equal(t, http.StatusOK, res.StatusCode, body)
	require.Contains(t, body, "<h1>two</h1>", "the draft's preview, before it is published")
}

func TestOpenPathNeedsLink(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitUsage, e.run("open", "--path", "/about", "lunch"))
	require.Contains(t, e.err.String(), "--path goes with --link")
}

func TestOpenLinkWhenTheInstanceHasThemOff(t *testing.T) {
	s := newRealServer(t, func(c *srvconfig.Config) { c.Auth.BrowserLinks.Enabled = false })
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.NotEqual(t, ExitOK, e.run("open", "--link", "lunch"))
	require.Contains(t, e.err.String(), "Browser links are switched off on this instance.")
}

func TestADraftPushPointsToABrowserLink(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Two"), e.err.String())
	require.Contains(t, e.out.String(), "dropshelf open --link --version 2 gives a link your own browser can open without signing in.")
}

func TestADraftPushSaysNothingOfLinksWhenTheyAreOff(t *testing.T) {
	s := newRealServer(t, func(c *srvconfig.Config) { c.Auth.BrowserLinks.Enabled = false })
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Two"), e.err.String())
	require.NotContains(t, e.out.String(), "open --link")
}

// countingTransport counts the requests to one path, to see what a command asks the instance.
type countingTransport struct {
	next http.RoundTripper
	path string
	n    int
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == c.path {
		c.n++
	}
	return c.next.RoundTrip(r)
}

// Under --json the hint is not printed, so the push does not ask the instance whether it serves links.
func TestADraftPushUnderJSONDoesNotAskForTheInstancesFeatures(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	count := &countingTransport{next: s.HTTP.Transport, path: "/api/v1/instance"}
	e.http = &http.Client{Transport: count}
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Two"), e.err.String())
	require.Equal(t, 1, count.n, "the printed hint asks once")
	count.n = 0
	realFiles(t, e.dir, map[string]string{"index.html": "three"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Three", "--json"), e.err.String())
	require.Zero(t, count.n, "no feature read for a hint nobody sees")
}
