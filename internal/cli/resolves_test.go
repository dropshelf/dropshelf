package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/client"
)

// push --resolve, the pending resolves a folder keeps, and the nudge (design 2026-11-14 sections
// 1.4 to 1.6).

// withRequests is a drop "lunch" with two open change requests from Bob, #1 and #2, and a folder linked
// to it, signed in as its owner Alice.
func withRequests(t *testing.T) (*realServer, *tenv) {
	t.Helper()
	s := newRealServer(t)
	alice, bob := s.alice(), s.bob()
	s.addDrop(alice, "lunch", map[string]string{"index.html": "<h1>Team lunch</h1>"})
	for _, body := range []string{"Make the title bigger", "Add the date"} {
		status, b := s.do(bob, "POST", s.URL+"/api/v1/drops/lunch/comments", "application/json", []byte(`{"body":"`+body+`","changeRequest":true}`))
		require.Equal(t, 201, status, string(b))
	}
	e := newTEnv(t)
	s.signIn(e, alice)
	require.Equal(t, ExitOK, e.run("link", "lunch"), e.err.String())
	return s, e
}

// repliesTo is the texts of the replies to comment n.
func repliesTo(t *testing.T, s *realServer, n int) []string {
	t.Helper()
	status, b := s.do(s.alice(), "GET", s.URL+"/api/v1/drops/lunch/comments", "", nil)
	require.Equal(t, 200, status, string(b))
	var page client.CommentPage
	require.NoError(t, json.Unmarshal(b, &page))
	var out []string
	for _, c := range page.Items {
		if c.Number != nil && *c.Number == n {
			for _, r := range c.Replies {
				out = append(out, r.Body)
			}
		}
	}
	return out
}

// another is a second folder of the same drop, signed in as Alice.
func another(t *testing.T, s *realServer, version string) *tenv {
	t.Helper()
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("checkout", "-d", "lunch", version), e.err.String())
	return e
}

func TestPushResolveOnPublishClosesComments(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Bigger title", "--resolve", "1,2"), e.err.String())
	require.Empty(t, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 2))
}

func TestPushResolveOnADraftWaits(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	require.Contains(t, e.out.String(), "#1 will be resolved when v2 goes live.")
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Equal(t, []int{2}, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))
}

func TestPendingRidesWithLaterPushes(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	realFiles(t, e.dir, map[string]string{"menu.html": "menu"})
	require.Equal(t, ExitOK, e.run("push", "--note", "A menu"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Equal(t, []int{2}, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v3: Bigger title"}, repliesTo(t, s, 1), "the version that went live carries the fix")
}

func TestPublishForceOfACarryingDraftResolves(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	other := another(t, s, "1")
	realFiles(t, other.dir, map[string]string{"about.html": "about"})
	require.Equal(t, ExitOK, other.run("push", "--publish", "--note", "About page"), other.err.String())
	require.Equal(t, ExitOK, e.run("publish", "2", "--force"), e.err.String())
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))
}

func TestPendingCaughtUpAfterAPublishElsewhere(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	other := newTEnv(t)
	s.signIn(other, s.alice())
	require.Equal(t, ExitOK, other.run("publish", "2", "-d", "lunch"), other.err.String())
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Contains(t, e.err.String()+e.out.String(), "#1")
	require.Equal(t, []int{2}, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))
}

func TestPendingSurvivesSomeoneElsesPublish(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	other := another(t, s, "1")
	realFiles(t, other.dir, map[string]string{"about.html": "about"})
	require.Equal(t, ExitOK, other.run("push", "--publish", "--note", "About page"), other.err.String())
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Contains(t, e.out.String(), "#1 will be resolved when this folder's next version goes live.")
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))
}

func TestPendingDropsNumbersResolvedElsewhere(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	status, b := s.do(s.alice(), "PUT", s.URL+"/api/v1/drops/lunch/comments/1/resolved", "", nil)
	require.Equal(t, 200, status, string(b))
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.NotContains(t, e.out.String(), "will be resolved")
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Empty(t, repliesTo(t, s, 1), "a comment resolved elsewhere gets no Fixed reply")
}

func TestPushResolveRefusesBadNumbers(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "changed"})
	require.Equal(t, ExitUsage, e.run("push", "--resolve", "99"))
	require.Contains(t, e.err.String(), "99")
	status, b := s.do(s.alice(), "GET", s.URL+"/api/v1/drops/lunch/deploys", "", nil)
	require.Equal(t, 200, status)
	var page struct{ Items []any }
	require.NoError(t, json.Unmarshal(b, &page))
	require.Len(t, page.Items, 1, "nothing was pushed")
}

func TestACorruptPendingFileIsIgnoredWithANote(t *testing.T) {
	_, e := withRequests(t)
	require.NoError(t, os.WriteFile(filepath.Join(e.dir, linkDir, pendingFile), []byte("{not json"), 0o644))
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Contains(t, e.err.String(), "could not be read")
}

func TestNudgeOnPushAndStatus(t *testing.T) {
	s, e := withRequests(t)
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Contains(t, e.out.String(), "2 open change requests on lunch: dropshelf comments shows them.")
	require.Equal(t, ExitOK, e.run("status", "--json"), e.err.String())
	var st map[string]any
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &st))
	require.Equal(t, float64(2), st["openChangeRequests"])
	status, _ := s.do(s.alice(), "PUT", s.URL+"/api/v1/drops/lunch/comments/1/resolved", "", nil)
	require.Equal(t, 200, status)
	realFiles(t, e.dir, map[string]string{"index.html": "changed"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Contains(t, e.out.String(), "1 open change request on lunch: dropshelf comments shows it.")
	status, _ = s.do(s.alice(), "PUT", s.URL+"/api/v1/drops/lunch/comments/2/resolved", "", nil)
	require.Equal(t, 200, status)
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.NotContains(t, e.out.String(), "open change request")
}

// A comment named again by a later push is answered with that push's note, the last word on what
// fixed it; one the later push does not name keeps the note it was given.
func TestTheAnswerCarriesTheLastNoteThatNamedTheComment(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title, and the date", "--resolve", "1,2"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=bigger>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Title twice as large", "--resolve", "1"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Empty(t, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v3: Title twice as large"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v3: Bigger title, and the date"}, repliesTo(t, s, 2))
}

// A comment a later push names for the first time rides with that push's version and the ones after
// it, never with an earlier draft that another comment was pending on: publishing the earlier draft
// answers only what it fixed.
func TestALaterCommentDoesNotRideWithAnEarlierDraft(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch, 12 May</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title and the date", "--resolve", "1,2"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish", "2"), e.err.String())
	require.Equal(t, []int{2}, openNumbers(t, s), "v2 holds the title's fix, not the date's")
	require.Len(t, repliesTo(t, s, 1), 1)
	require.Empty(t, repliesTo(t, s, 2))
	require.Equal(t, ExitOK, e.run("publish", "3", "--force"), e.err.String())
	require.Empty(t, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v3: Bigger title and the date"}, repliesTo(t, s, 2))
	require.Len(t, repliesTo(t, s, 1), 1, "answered once")
}

// Named again without a note, a pending comment keeps the note it has.
func TestNamingAPendingCommentWithoutANoteKeepsItsNote(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=bigger>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--resolve", "1,2"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Equal(t, []string{"Fixed in v3: Bigger title"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v3."}, repliesTo(t, s, 2))
}

// An answer per comment: --resolve N=text (design 2026-11-20 part 1).

func TestParseResolves(t *testing.T) {
	groups, err := parseResolves([]string{"4,5", "6=The title is twice as large", "7, 8 = Same bug = both", "5=Added the date"})
	require.NoError(t, err)
	require.Equal(t, []resolveGroup{
		{Numbers: []int{4}},
		{Numbers: []int{5}, Answer: "Added the date"},
		{Numbers: []int{6}, Answer: "The title is twice as large"},
		{Numbers: []int{7, 8}, Answer: "Same bug = both"},
	}, groups, "the first = ends the numbers; named with and without an answer, the answer wins")
	require.Equal(t, []int{4, 5, 6, 7, 8}, numbersOf(groups))
	for _, bad := range [][]string{{"4="}, {"4=  "}, {"=x"}, {"x=y"}, {"4=one\ntwo"}, {"4=A", "4=B"}, {""}} {
		_, err := parseResolves(bad)
		require.Error(t, err, "%q", bad)
	}
	same, err := parseResolves([]string{"4=A", "4=A", "4"})
	require.NoError(t, err)
	require.Equal(t, []resolveGroup{{Numbers: []int{4}, Answer: "A"}}, same, "the same answer twice is one answer")
}

func TestPushResolveGivesEachCommentItsAnswer(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch, 12 May</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Title and date", "--resolve", "1=The title is twice as large", "--resolve", "2"), e.err.String())
	require.Empty(t, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: The title is twice as large"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Title and date"}, repliesTo(t, s, 2), "a number with no answer gets the version's note")
}

func TestOneAnswerForSeveralComments(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch, 12 May</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--resolve", "1,2=Both came from one wrong heading"), e.err.String())
	require.Equal(t, []string{"Fixed in v2: Both came from one wrong heading"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Both came from one wrong heading"}, repliesTo(t, s, 2))
}

// On a draft each answer waits with its number, in the file's existing shape: one record per answer,
// the answer as its note, so an older CLI in the same folder loses nothing.
func TestAnAnswerWaitsWithItsDraft(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch, 12 May</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Title and date", "--resolve", "1=Bigger title", "--resolve", "2=Added the date"), e.err.String())
	require.Contains(t, e.out.String(), "#1, #2 will be resolved when v2 goes live.")
	b, err := os.ReadFile(filepath.Join(e.dir, ".dropshelf", "resolves.json"))
	require.NoError(t, err)
	var recs []map[string]any
	require.NoError(t, json.Unmarshal(b, &recs))
	require.Len(t, recs, 2)
	for _, r := range recs {
		require.NotContains(t, r, "answers")
		require.ElementsMatch(t, []string{"slug", "numbers", "deploys", "note"}, keysOf(r))
	}
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Added the date"}, repliesTo(t, s, 2))
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// An answer given on publish is the last word: it replaces what waited for that comment, and the
// others keep theirs.
func TestAnAnswerOnPublishReplacesWhatWaited(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch, 12 May</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Title and date", "--resolve", "1,2"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish", "--resolve", "1=Twice as large now"), e.err.String())
	require.Empty(t, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Twice as large now"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Title and date"}, repliesTo(t, s, 2))
}

func TestPublishGivesEachCommentItsAnswerWithNoFolder(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch, 12 May</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Title and date"), e.err.String())
	other := newTEnv(t)
	s.signIn(other, s.alice())
	require.Equal(t, ExitOK, other.run("publish", "2", "-d", "lunch", "--resolve", "1=Bigger", "--resolve", "2=Dated"), other.err.String())
	require.Equal(t, []string{"Fixed in v2: Bigger"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Dated"}, repliesTo(t, s, 2))
}

// A bad answer is refused before anything is sent or published.
func TestABadAnswerChangesNothing(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	long := strings.Repeat("x", 100_000)
	for _, bad := range [][]string{{"--resolve", "1="}, {"--resolve", "1=A", "--resolve", "1=B"}, {"--resolve", "1=one\ntwo"}, {"--resolve", "1=" + long}} {
		require.Equal(t, ExitUsage, e.run(append([]string{"push", "--publish", "--note", "x"}, bad...)...), "%v", bad[:1])
	}
	require.Contains(t, e.err.String(), "too long")
	require.Equal(t, ExitOK, e.run("versions"), e.err.String())
	require.NotContains(t, e.out.String(), "v2", "nothing was pushed")
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))

	require.Equal(t, ExitOK, e.run("push", "--note", "x"), e.err.String())
	require.Equal(t, ExitUsage, e.run("publish", "--resolve", "1="+long))
	require.Equal(t, ExitOK, e.run("versions"), e.err.String())
	require.Regexp(t, `v2\s+draft`, e.out.String(), "nothing was published")
}

// The hint for a folder with no draft names the numbers, never the raw flag with its answers.
func TestTheNoDraftHintNamesNumbersOnly(t *testing.T) {
	_, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "x"), e.err.String())
	require.Equal(t, ExitUsage, e.run("publish", "--resolve", "1=It's bigger", "--resolve", "2"))
	require.Contains(t, e.err.String(), "dropshelf push --resolve 1,2 ")
	require.NotContains(t, e.err.String(), "It's bigger")
}

// publish --resolve: the draft, preview, publish path answers what the draft fixed.

func TestPublishResolve(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title and the date"), e.err.String())
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))
	require.Equal(t, ExitOK, e.run("publish", "--resolve", "1,2"), e.err.String())
	require.Contains(t, e.err.String(), "Resolved #1 and #2 on lunch: the fix is live in v2.")
	require.Contains(t, e.out.String(), "v2 of lunch is live at")
	require.Empty(t, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title and the date"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Bigger title and the date"}, repliesTo(t, s, 2))
}

func TestPublishResolveJSONListsWhatItResolved(t *testing.T) {
	_, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish", "--resolve", "2", "--json"), e.err.String())
	var out struct{ Resolved []int }
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &out))
	require.ElementsMatch(t, []int{1, 2}, out.Resolved, "the folder's pending ones and the ones publish names")
}

func TestPublishResolveAnswersAPendingNumberOnce(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish", "--resolve", "1,2"), e.err.String())
	require.Empty(t, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 2))
}

func TestPublishResolveRefusesBadNumbersBeforePublishing(t *testing.T) {
	s, e := withRequests(t)
	status, b := s.do(s.bob(), "POST", s.URL+"/api/v1/drops/lunch/comments", "application/json", []byte(`{"body":"Love it"}`))
	require.Equal(t, 201, status, string(b))
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title"), e.err.String())
	for _, bad := range []string{"3", "1,99", "x"} {
		require.Equal(t, ExitUsage, e.run("publish", "--resolve", bad), bad)
	}
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))
	require.Equal(t, ExitOK, e.run("versions"), e.err.String())
	require.Contains(t, e.out.String(), "draft", "nothing was published")
}

func TestARefusedPublishResolvesNothing(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title"), e.err.String())
	other := another(t, s, "1")
	realFiles(t, other.dir, map[string]string{"index.html": "<h1>Team lunch on Friday</h1>"})
	require.Equal(t, ExitOK, other.run("push", "--publish", "--note", "Friday"), other.err.String())
	require.Equal(t, ExitConflict, e.run("publish", "--resolve", "1,2"), e.err.String())
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))
	require.Empty(t, repliesTo(t, s, 1))
}

func TestPublishResolveNeedsNoFolder(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title"), e.err.String())
	other := newTEnv(t)
	s.signIn(other, s.alice())
	require.Equal(t, ExitOK, other.run("publish", "2", "-d", "lunch", "--resolve", "2"), other.err.String())
	require.Equal(t, []int{1}, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 2))
}

func TestPublishResolveOnANamedVersionThatIsAlreadyLive(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Bigger title"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish", "2", "--resolve", "1"), e.err.String())
	require.Contains(t, e.out.String(), "v2 of lunch is already live.")
	require.Equal(t, []int{2}, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))
}

// With no version named and no draft, nothing is published, so nothing says the fix is in a
// version: a folder edited after its last push would otherwise close a request it never sent.
func TestPublishResolveWithNoDraftResolvesNothing(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Bigger title"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch, with the date</h1>"})
	require.Equal(t, ExitUsage, e.run("publish", "--resolve", "2"), e.err.String())
	require.Contains(t, e.err.String(), "nothing was resolved")
	require.Contains(t, e.err.String(), "dropshelf push --resolve 2")
	require.ElementsMatch(t, []int{1, 2}, openNumbers(t, s))
	require.Empty(t, repliesTo(t, s, 2))
}

// A pending number whose resolve failed is the pending file's to retry: publish --resolve naming
// it too does not answer it a second time.
func TestPublishResolveLeavesAFailedPendingNumberToItsRetry(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	real := e.http
	e.http = &http.Client{Transport: failResolve{next: s.HTTP.Transport}}
	require.Equal(t, ExitOK, e.run("publish", "--resolve", "1"), e.err.String())
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1), "answered once")
	e.http = real
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Equal(t, []int{2}, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1), "the retry resolves without a second reply")
}

// hint is the copy, pinned here word for word.
const hint = "A push or publish with --resolve <numbers> answers the ones it fixes."

func TestPushNudgeSaysHowToResolve(t *testing.T) {
	_, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, e.run("push", "--note", "One"), e.err.String())
	require.Contains(t, e.out.String(), "2 open change requests on lunch: dropshelf comments shows them. "+hint)
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.NotContains(t, e.out.String(), hint, "status keeps the short line")
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Two", "--resolve", "1"), e.err.String())
	require.NotContains(t, e.out.String(), hint, "a push that names what it fixes needs no telling")
	require.Contains(t, e.out.String(), "2 open change requests on lunch: dropshelf comments shows them.")
}

// failResolve fails every resolve, as an instance that broke after the push went live would.
type failResolve struct{ next http.RoundTripper }

func (f failResolve) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/resolved") {
		return &http.Response{StatusCode: 503, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	}
	return f.next.RoundTrip(r)
}

func TestResolveFailureAfterLiveStillSucceeds(t *testing.T) {
	s, e := withRequests(t)
	e.http = &http.Client{Transport: failResolve{next: s.HTTP.Transport}}
	realFiles(t, e.dir, map[string]string{"index.html": "changed"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--json", "--note", "x", "--resolve", "1"), e.err.String())
	require.Contains(t, e.err.String(), "dropshelf comments resolve 1")
	var out map[string]any
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &out))
	require.Equal(t, true, out["published"])
	require.Contains(t, out, "unresolved")
}

// The draft and pending lines are the design's fixed copy: numbers separated by commas.
func TestPendingCopy(t *testing.T) {
	require.Equal(t, "#4, #5 will be resolved when v7 goes live.", drafted([]int{5, 4}, 7))
	require.Equal(t, "#4 will be resolved when this folder's next version goes live.", waitingLine([]int{4}))
	require.Equal(t, "#4, #5 will be resolved when this folder's next version goes live.", waitingLine([]int{4, 5}))
	require.Equal(t, "2 open change requests on lunch: dropshelf comments shows them.", nudge("lunch", 2))
	require.Equal(t, "1 open change request on lunch: dropshelf comments shows it.", nudge("lunch", 1))
	require.Empty(t, nudge("lunch", 0))
}

// A reply that went in is not posted again when only the resolve failed.
func TestAFailedResolveIsRetriedWithoutASecondReply(t *testing.T) {
	s, e := withRequests(t)
	plain := e.http
	e.http = &http.Client{Transport: failResolve{next: s.HTTP.Transport}}
	realFiles(t, e.dir, map[string]string{"index.html": "changed"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "x", "--resolve", "1"), e.err.String())
	e.http = plain
	require.Equal(t, ExitOK, e.run("status"), e.err.String())
	require.Equal(t, []int{2}, openNumbers(t, s))
	require.Equal(t, []string{"Fixed in v2: x"}, repliesTo(t, s, 1), "one reply, though resolving took two tries")
}

// A number given on two drafts is answered once.
func TestANumberPendingTwiceIsAnsweredOnce(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, e.run("push", "--note", "first", "--resolve", "1"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--note", "second", "--resolve", "1"), e.err.String())
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Len(t, repliesTo(t, s, 1), 1)
}

// Pending resolves belong to the drop they were given for: linking the folder elsewhere leaves
// that drop's comments alone.
func TestPendingResolvesStayWithTheirDrop(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, e.run("push", "--note", "first", "--resolve", "1"), e.err.String())
	s.addDrop(s.alice(), "other", map[string]string{"index.html": "x"})
	status, b := s.do(s.bob(), "POST", s.URL+"/api/v1/drops/other/comments", "application/json", []byte(`{"body":"other's request","changeRequest":true}`))
	require.Equal(t, 201, status, string(b))
	require.Equal(t, ExitOK, e.run("link", "other", "--force"), e.err.String())
	realFiles(t, e.dir, map[string]string{"index.html": "two"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "unrelated"), e.err.String())
	status, b = s.do(s.alice(), "GET", s.URL+"/api/v1/drops/other/comments?openChangeRequests=true", "", nil)
	require.Equal(t, 200, status)
	require.Contains(t, string(b), "other's request", "the other drop's #1 is left open")
}

// A pull that finds nothing new still catches up, as does publishing a version already live.
func TestPendingCaughtUpByAPullThatFindsNothing(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "one"})
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	other := newTEnv(t)
	s.signIn(other, s.alice())
	require.Equal(t, ExitOK, other.run("publish", "2", "-d", "lunch"), other.err.String())
	require.Equal(t, ExitOK, e.run("pull"), e.err.String())
	require.Equal(t, []int{2}, openNumbers(t, s))
}

func TestResolvedIsAlwaysAList(t *testing.T) {
	_, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "changed"})
	require.Equal(t, ExitOK, e.run("push", "--publish", "--json"), e.err.String())
	require.Contains(t, e.out.String(), `"resolved": []`)
}

// push --resolve with nothing new to push records the numbers against the folder's base: a draft
// base resolves them when it goes live, a live one at once.
func TestPushResolveWithNothingNewUsesTheBase(t *testing.T) {
	s, e := withRequests(t)
	realFiles(t, e.dir, map[string]string{"index.html": "<h1 class=big>Team lunch</h1>"})
	require.Equal(t, ExitOK, e.run("push"), e.err.String())
	require.Equal(t, ExitOK, e.run("push", "--note", "Bigger title", "--resolve", "1"), e.err.String())
	require.Contains(t, e.out.String(), "#1 will be resolved when v2 goes live.")
	require.Equal(t, ExitOK, e.run("publish"), e.err.String())
	require.Equal(t, []string{"Fixed in v2: Bigger title"}, repliesTo(t, s, 1))

	require.Equal(t, ExitOK, e.run("push", "--publish", "--note", "Date added", "--resolve", "2"), e.err.String())
	require.Empty(t, openNumbers(t, s), "the base is live, so #2 is resolved at once")
	require.Equal(t, []string{"Fixed in v2: Date added"}, repliesTo(t, s, 2))
}
