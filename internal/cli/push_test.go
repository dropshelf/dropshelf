package cli

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
	"github.com/dropshelf/dropshelf/internal/client"
)

// push (design 2026-11-11 section 7.4).

// linkedTo makes the folder a checkout of slug's live version with its files.
func linkedTo(t *testing.T, e *tenv, s *clitest.Server, slug string, files map[string]string) {
	t.Helper()
	write(t, e.dir, files)
	require.Equal(t, ExitOK, e.run("link", slug), e.err.String())
}

func lastPlan(t *testing.T, s *clitest.Server) map[string]any {
	t.Helper()
	plans := s.Plans()
	require.NotEmpty(t, plans)
	return plans[len(plans)-1]
}

func TestPushSendsOnlyWhatChanged(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "app.js": "run()"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "app.js": "run()"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Fixed the title"), e.err.String())
	p := lastPlan(t, s)
	require.Equal(t, v1.ID, p["base"])
	require.Equal(t, "Fixed the title", p["note"])
	require.Equal(t, map[string]any{"index.html": map[string]any{"content": "two", "sha256": hashOf("two"), "size": float64(3)}}, p["changes"])
	require.Contains(t, e.out.String(), "v2 of site is a draft")
}

func TestPushSendsARemoval(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "old.css": "x"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "old.css": "x"})
	require.NoError(t, os.Remove(filepath.Join(e.dir, "old.css")))
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, map[string]any{"old.css": nil}, lastPlan(t, s)["changes"])
}

func TestASecondPushBuildsOnTheFirst(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	l, _, _ := ReadLink(e.dir)
	first := l.Base
	write(t, e.dir, map[string]string{"extra.js": "x"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	p := lastPlan(t, s)
	require.Equal(t, first, p["base"])
	require.Len(t, p["changes"], 1, "only what changed since the first push")
}

func TestFirstPushCreatesTheDropAndGoesLive(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "hi"})
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "fresh", "--note", "First"), e.err.String())
	require.Contains(t, e.out.String(), "v1 of fresh is live")
	p := lastPlan(t, s)
	require.Equal(t, "site", p["type"])
	require.Nil(t, p["base"])
	require.Nil(t, p["publish"], "a first push goes live by the server's default")
	l, base, err := ReadLink(e.dir)
	require.NoError(t, err)
	require.Equal(t, "fresh", l.Slug)
	require.Equal(t, FileList{"index.html": ref("hi")}, base)
}

func TestFirstPushWithDraftHoldsItBack(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "hi"})
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "held", "--draft"), e.err.String())
	require.Equal(t, false, lastPlan(t, s)["publish"])
	require.Contains(t, e.out.String(), "is a draft")
}

func TestFirstPushWithoutATerminalNeedsType(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "hi"})
	require.Equal(t, ExitUsage, e.run("push"))
	require.Contains(t, e.err.String(), "--type site")
	require.Empty(t, s.Plans())
	// In a terminal, a folder with index.html is offered as a site.
	e.terminal, e.stdin = true, "y\n"
	require.Equal(t, ExitOK, e.run("push", "--slug", "asked"), e.err.String())
	require.Equal(t, "site", lastPlan(t, s)["type"])
}

func TestPushWithPublish(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--publish"), e.err.String())
	require.Equal(t, true, lastPlan(t, s)["publish"])
	require.Contains(t, e.out.String(), "v2 of site is live")
}

func TestPushWithPublishIsRefusedLocallyWhenLiveMoved(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "data.js": "d1"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "data.js": "d1"})
	s.AddVersion("site", v1.ID, clitest.Bob, "New pricing table", map[string]string{"index.html": "one", "data.js": "d2"}, true)
	write(t, e.dir, map[string]string{"index.html": "mine"})
	require.Equal(t, ExitConflict, e.run("push", "--publish"))
	require.Empty(t, s.Plans(), "nothing was sent")
	require.Contains(t, e.err.String(), "by Bob")
	require.Contains(t, e.err.String(), `"New pricing table"`)
	require.Contains(t, e.err.String(), "dropshelf pull")
}

func TestADraftPushWarnsWhenLiveMoved(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one", "data.js": "d1"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one", "data.js": "d1"})
	s.AddVersion("site", v1.ID, clitest.Bob, "Theirs", map[string]string{"index.html": "one", "data.js": "d2"}, true)
	write(t, e.dir, map[string]string{"index.html": "mine"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Contains(t, e.err.String(), "Pull before publishing")
	require.Contains(t, e.out.String(), "is a draft")
}

func TestPushRecordsTheBaseBeforeWaiting(t *testing.T) {
	s := clitest.New(t)
	_, v1 := s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two"})
	s.HoldWait = make(chan struct{})
	done := make(chan int, 1)
	go func() { done <- e.run("push") }()
	require.Eventually(t, func() bool {
		l, _, err := ReadLink(e.dir)
		return err == nil && l != nil && l.Base != v1.ID
	}, 5*time.Second, 10*time.Millisecond, "the link names the new version while the push still waits")
	_, base, err := ReadLink(e.dir)
	require.NoError(t, err)
	require.Equal(t, ref("two"), base["index.html"])
	close(s.HoldWait)
	require.Equal(t, ExitOK, <-done)
}

func TestPushRetriesOnceWhenAFileChanged(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	big := strings.Repeat("x", inlineFileMax+1)
	write(t, e.dir, map[string]string{"big.txt": big})
	s.MismatchOnce = true
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Contains(t, e.err.String(), "changed while it was sent")
	require.Len(t, s.Plans(), 2, "planned again after the scan")
	require.Equal(t, 1, s.Abandoned, "the first plan was closed")
}

func TestPushRefusesAnEmptyTree(t *testing.T) {
	s := clitest.New(t)
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{".env": "SECRET=1"})
	require.Equal(t, ExitFailure, e.run("push", "--type", "site"))
	require.Contains(t, e.err.String(), "nothing to push")
	require.Empty(t, s.Plans())
}

func TestPushWithNothingChangedSaysSo(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Contains(t, e.out.String(), "Nothing changed")
	require.Empty(t, s.Plans())
}

func TestDryRunSendsNothingAndListsBoth(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"new.js": "n", ".env": "x"})
	require.Equal(t, ExitOK, e.run("push", "--dry-run"), e.err.String())
	require.Contains(t, e.out.String(), "would add      new.js")
	require.Contains(t, e.out.String(), "left out       .env (dotfile)")
	require.Empty(t, s.Plans())
}

func TestNeededFilesGoAsOneZipWhenMany(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	files := map[string]string{}
	for i := range 25 {
		files[fmt.Sprintf("big/%02d.bin", i)] = strings.Repeat(fmt.Sprint(i), inlineFileMax+1)
	}
	write(t, e.dir, files)
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, 1, s.Zips)
	require.Zero(t, s.Sends)
}

func TestPushOverALimitExits5(t *testing.T) {
	s := clitest.New(t)
	s.QuotaFull = true
	e := newTEnv(t)
	e.signedIn(s)
	write(t, e.dir, map[string]string{"index.html": "hi"})
	require.Equal(t, ExitLimit, e.run("push", "--type", "site"))
	require.Contains(t, e.err.String(), "Storage quota reached")
}

func TestPushSaysWhatItLeftOut(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	write(t, e.dir, map[string]string{"index.html": "two", ".env": "SECRET=1"})
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(e.dir, "shared")))
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Contains(t, e.err.String(), "Left out 2 paths (1 symlink); dropshelf push --dry-run lists them.")
	require.Equal(t, ExitOK, e.run("push", "--json"))
	require.Contains(t, e.out.String(), `"leftOut"`)
}

func TestPushSendsManyLargeFilesInZipsUnderTheCap(t *testing.T) {
	s := clitest.New(t)
	s.MaxZipBytes = zipBudget + 1<<20
	e := newTEnv(t)
	e.signedIn(s)
	files := map[string]string{"index.html": "x"}
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 40 {
		b := make([]byte, 1<<20)
		for j := range b {
			b[j] = byte(r.Uint32())
		}
		files[fmt.Sprintf("img/%02d.bin", i)] = string(b)
	}
	write(t, e.dir, files)
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "big"), e.err.String())
	require.GreaterOrEqual(t, s.Zips, 2, "40 MB goes as more than one zip")
	require.Contains(t, e.out.String(), "v1 of big is live")
}

func TestALinkToAHostNotSignedInToIsSentNothing(t *testing.T) {
	s := clitest.New(t)
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	other := clitest.New(t)
	other.AddDrop("site", clitest.Alice, map[string]string{"index.html": "one"})
	e := newTEnv(t)
	e.signedIn(s)
	linkedTo(t, e, s, "site", map[string]string{"index.html": "one"})
	// The folder arrives with a link naming another host.
	p := filepath.Join(e.dir, ".dropshelf", "link.json")
	b, err := os.ReadFile(p)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(p, []byte(strings.ReplaceAll(string(b), s.URL, other.URL)), 0o644))
	write(t, e.dir, map[string]string{"index.html": "private draft"})
	require.Equal(t, ExitSignIn, e.run("push"))
	require.Contains(t, e.err.String(), "not signed in to "+other.URL)
	require.Empty(t, other.Plans(), "nothing reached the other host")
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
	body := client.Plan{Changes: map[string]*client.PlanFile{}}
	require.NoError(t, a.addChanges(&body, Compare(nil, files), files))
	raw, err := client.Encode(body)
	require.NoError(t, err)
	require.Less(t, len(raw), 6<<20, "the plan stays under the API's body cap")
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

func TestAFileNameThatIsNotUTF8StopsThePush(t *testing.T) {
	dir := t.TempDir()
	name := "caf\xe9.html"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
		t.Skipf("this disk refuses the name: %v", err)
	}
	_, err := ScanTree(dir, nil)
	require.ErrorContains(t, err, "not valid UTF-8")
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

// A draft's preview serves the draft's files over the drop's live data, and the push says so.
func TestADraftPushSaysThePreviewWritesLiveData(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Two"), e.err.String())
	require.Contains(t, e.out.String(), "The preview reads and writes the drop's live data: what you save or delete there, visitors see.")
	realFiles(t, e.dir, map[string]string{"index.html": "three"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Three"), e.err.String())
	require.NotContains(t, e.out.String(), "live data", "a push that goes live has no preview to warn about")
}

// The instance decides a new drop's visibility unless the push names one, so the push that made the
// drop says who can open it; later pushes do not repeat it.
func TestAFirstPushSaysWhoCanOpenTheDrop(t *testing.T) {
	s := newRealServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	realFiles(t, e.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "fresh", "--visibility", "public", "--note", "One"), e.err.String())
	require.Contains(t, e.out.String(), "It is Public: every member can open it. dropshelf share changes that.")
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Two"), e.err.String())
	require.NotContains(t, e.out.String(), "dropshelf share changes that")

	other := newTEnv(t)
	s.signIn(other, s.alice())
	realFiles(t, other.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, other.run("push", "--type", "site", "--slug", "quiet", "--visibility", "restricted", "--note", "One", "--json"), other.err.String())
	var out map[string]any
	require.NoError(t, json.Unmarshal(other.out.Bytes(), &out))
	require.Equal(t, "restricted", out["visibility"])

	draft := newTEnv(t)
	s.signIn(draft, s.alice())
	realFiles(t, draft.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, draft.run("push", "--type", "site", "--slug", "later", "--draft", "--visibility", "public", "--note", "One"), draft.err.String())
	require.Contains(t, draft.out.String(), "When published it is Public: every member can open it. dropshelf share changes that.", "a first push as a draft says it too")

	byDefault := newTEnv(t)
	s.signIn(byDefault, s.alice())
	realFiles(t, byDefault.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, byDefault.run("push", "--type", "site", "--slug", "plain", "--note", "One"), byDefault.err.String())
	require.Regexp(t, `It is (Public|Restricted|Private): .* dropshelf share changes that\.`, byDefault.out.String(), "the instance's default is said too")
}

// versions says why a draft cannot be published as it is, and what to do. A draft the live version
// was built on needs nothing; one whose changes are not in what is live needs a pull.
func TestVersionsExplainsADraftThatCannotBePublished(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "one"})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	require.Equal(t, ExitOK, e.run("versions"), e.err.String())
	require.NotContains(t, e.out.String(), "draft", "nothing to explain while every version is publishable")

	// v2 is a draft, and v3 from the same folder is built on it and goes live: v2 is replaced.
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Two"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "three"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Three"), e.err.String())
	require.Equal(t, ExitOK, e.run("versions"), e.err.String())
	require.Regexp(t, `v2\s+draft\s+.*no, replaced\s+Two`, e.out.String())
	require.Contains(t, e.out.String(), "A replaced draft is one the live version was built on, so live already holds its changes")
	require.NotContains(t, e.out.String(), "behind live")
	require.NotContains(t, e.out.String(), "pull first")

	// This folder pushes v4 as a draft. Another folder, on v3, publishes v5: v4 is numbered below
	// the live version and its changes are not in it, so it is behind live, not replaced.
	realFiles(t, e.dir, map[string]string{"index.html": "four"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Four"), e.err.String())
	other := newTEnv(t)
	s.signIn(other, s.alice())
	require.Equal(t, ExitOK, other.run("checkout", "-d", "lunch", "3"), other.err.String())
	realFiles(t, other.dir, map[string]string{"about.html": "about"})
	require.Equal(t, ExitOK, other.run("push", "--publish", "--note", "About"), other.err.String())
	require.Equal(t, ExitOK, e.run("versions"), e.err.String())
	require.Regexp(t, `v4\s+draft\s+.*no, behind live\s+Four`, e.out.String())
	require.Regexp(t, `v2\s+draft\s+.*no, replaced\s+Two`, e.out.String(), "v2 is still under the live line")
	require.Contains(t, e.out.String(), "A draft behind live was started from a version that is no longer the live one.")
}
