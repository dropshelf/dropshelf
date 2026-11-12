package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// From the branch review of drop-cli.

func TestPushSendsOnlyPathsOfTheFolder(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	secret := filepath.Join(filepath.Dir(e.dir), "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("key"), 0o600))
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	s.ExtraNeed = []string{"../secret.txt"}
	require.NotEqual(t, ExitOK, e.run("push"))
	require.Zero(t, s.Sends, "nothing outside the push is sent")
	require.Contains(t, e.err.String(), "../secret.txt")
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

func TestLoginTokenIsNeverSentToTheHostALinkNames(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	// Someone else's machine: the folder arrives with its link, nobody is signed in.
	other := newTEnv(t)
	other.dir = e.dir
	other.stdin = "pat-alice\n"
	seen := len(s.SawURLs())
	require.Equal(t, ExitUsage, other.run("login", "--token"))
	require.Len(t, s.SawURLs(), seen, "the token went nowhere")
	require.Contains(t, other.err.String(), "dropshelf login "+s.URL+" --token")
	got, err := other.creds.Get(s.URL)
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestAKeychainSignInLeavesAnotherSessionsFileSignIn(t *testing.T) {
	keyring.MockInit()
	cfg := t.TempDir()
	ssh := &bothStores{keyring: false, file: &FileStore{Path: filepath.Join(cfg, "credentials.json")}}
	ssh.once.Do(func() {})
	require.NoError(t, ssh.Put("https://drops.example", &Credentials{AccessToken: "over-ssh"}))
	desk := &bothStores{file: &FileStore{Path: filepath.Join(cfg, "credentials.json")}}
	require.NoError(t, desk.Put("https://drops.example", &Credentials{AccessToken: "at-desk"}))
	got, err := ssh.Get("https://drops.example")
	require.NoError(t, err)
	require.NotNil(t, got, "the desktop's refresh must not sign the SSH session out")
	require.Equal(t, "over-ssh", got.AccessToken)
	require.NoError(t, desk.Delete("https://drops.example"))
	got, err = ssh.Get("https://drops.example")
	require.NoError(t, err)
	require.Nil(t, got, "a sign-out still clears both")
}

func TestAFileNameThatIsNotUTF8StopsThePush(t *testing.T) {
	dir := t.TempDir()
	name := "caf\xe9.html"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
		t.Skipf("this disk refuses the name: %v", err)
	}
	_, err := ScanTree(dir, nil)
	require.ErrorContains(t, err, "not valid UTF-8")
}

func TestNameCheckRefusesInvalidUTF8(t *testing.T) {
	require.ErrorContains(t, checkName("pages/caf\xe9.html"), `"pages/caf\xe9.html"`)
	require.NoError(t, checkName("pages/café.html"))
}

func TestABusyCommitIsRetriedAndNothingSentIsThrownAway(t *testing.T) {
	defer func(d time.Duration) { busyWait = d }(busyWait)
	busyWait = time.Millisecond
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	s.BusyCommits = 2
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Zero(t, s.Abandoned)
	require.Contains(t, e.out.String(), "v2 of site is a draft")
}

func TestPushToAnotherDropThanTheLinkIsRefused(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	s.AddDrop("prod", clitest.Alice, map[string]string{"index.html": "prod"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	plans := len(s.Plans())
	require.Equal(t, ExitUsage, e.run("push", "-d", "prod", "--publish"))
	require.Contains(t, e.err.String(), "linked to site")
	require.Len(t, s.Plans(), plans, "nothing was planned")
	require.Equal(t, ExitOK, e.run("push", "-d", "site"), e.err.String())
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
