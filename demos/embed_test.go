package demos

import (
	"archive/zip"
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every demo is a valid drop name with the demo- prefix, and zips with index.html at the top, which
// is the shape POST /api/v1/drops takes (design section 12).
func TestEveryDemoZipsWithIndexAtTheTop(t *testing.T) {
	slugRe := regexp.MustCompile(`^demo-[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	require.Len(t, All, 5)
	require.Equal(t, "demo-issues", All[4].Slug)
	require.True(t, All[4].NeedsTracker)
	require.False(t, All[4].NeedsConnectors, "the issues demo needs no warehouse")
	require.Equal(t, "demo-signups", All[3].Slug)
	require.True(t, All[3].NeedsConnectors)
	require.False(t, All[3].NeedsDB)
	require.Equal(t, "demo-welcome", All[0].Slug)
	require.False(t, All[0].NeedsDB)
	require.Equal(t, "demo-all-hands", All[1].Slug)
	require.True(t, All[1].NeedsDB)
	require.Equal(t, "demo-photo-wall", All[2].Slug)
	require.True(t, All[2].NeedsDB)
	require.True(t, All[2].NeedsAssets)
	for _, d := range All {
		require.Regexp(t, slugRe, d.Slug)
		require.NotContains(t, d.Slug, "--")
		require.LessOrEqual(t, len(d.Slug), 53)
		b, err := Zip(d)
		require.NoError(t, err, d.Slug)
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		require.NoError(t, err)
		names := map[string]bool{}
		for _, f := range zr.File {
			names[f.Name] = true
			require.False(t, f.FileInfo().IsDir(), "no directory entries: %s", f.Name)
		}
		require.True(t, names["index.html"], "%s: index.html at the top, got %v", d.Slug, names)
	}
}

// The welcome page uses only what the platform base offers: me, and nothing under /_dropshelf/db/.
func TestTheWelcomeDemoNeedsOnlyTheBase(t *testing.T) {
	b, err := files.ReadFile("welcome/index.html")
	require.NoError(t, err)
	require.Contains(t, string(b), "dropshelf.me()")
	require.NotContains(t, string(b), "/_dropshelf/db")
	require.NotContains(t, string(b), "innerHTML")
}

// The Q&A board puts every name and every question into the page as text, and stores no name in a
// document: names come from users(), looked up by createdBy.
func TestTheQADemoWritesOnlyText(t *testing.T) {
	b, err := files.ReadFile("all-hands/index.html")
	require.NoError(t, err)
	for _, sink := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "srcdoc", "createContextualFragment"} {
		require.NotContains(t, string(b), sink)
	}
	require.Contains(t, string(b), "dropshelf.users(")
	// A ballot lives under the member's own id, which the server reserves for that member.
	require.Contains(t, string(b), "upvotes.put(me.id,")
}

// The photo wall puts every name and caption into the page as text, stores no name in a document,
// and ships its seed photos beside the page.
func TestThePhotoWallWritesOnlyText(t *testing.T) {
	b, err := files.ReadFile("photo-wall/index.html")
	require.NoError(t, err)
	for _, sink := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "srcdoc", "createContextualFragment"} {
		require.NotContains(t, string(b), sink)
	}
	require.Contains(t, string(b), "dropshelf.users(")
	require.Contains(t, string(b), "dropshelf.assets.upload(")
	zb, err := Zip(All[2])
	require.NoError(t, err)
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	require.NoError(t, err)
	seeds := 0
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "seed/") && strings.HasSuffix(f.Name, ".jpg") {
			seeds++
		}
	}
	require.Equal(t, 12, seeds)
}

// The signups demo ships its queries file, which a plain embed pattern would leave out, and puts every
// value into the page as text.
func TestTheSignupsDemoCarriesItsQueries(t *testing.T) {
	b, err := Zip(All[3])
	require.NoError(t, err)
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	require.NoError(t, err)
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	require.True(t, names["_dropshelf/queries.yaml"], "got %v", names)
	page, err := files.ReadFile("demo-signups/index.html")
	require.NoError(t, err)
	require.Contains(t, string(page), "dropshelf.connect(")
	for _, sink := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		require.NotContains(t, string(page), sink)
	}
	q, err := files.ReadFile("demo-signups/_dropshelf/queries.yaml")
	require.NoError(t, err)
	require.Contains(t, string(q), "source: demo-warehouse")
}

// The issues demo carries its tool calls on the demo tracker, and its page builds every node with
// the DOM, never by parsing HTML from the answer.
func TestTheIssuesDemoCallsTheTracker(t *testing.T) {
	var d Demo
	for _, x := range All {
		if x.Slug == "demo-issues" {
			d = x
		}
	}
	b, err := Zip(d)
	require.NoError(t, err)
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	require.NoError(t, err)
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	require.True(t, names["_dropshelf/queries.yaml"], "got %v", names)
	page, err := files.ReadFile("demo-issues/index.html")
	require.NoError(t, err)
	require.Contains(t, string(page), "dropshelf.connect('demo-tracker')")
	for _, sink := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		require.NotContains(t, string(page), sink)
	}
	q, err := files.ReadFile("demo-issues/_dropshelf/queries.yaml")
	require.NoError(t, err)
	require.Contains(t, string(q), "source: demo-tracker")
	require.Contains(t, string(q), "tool: list_issues")
	require.Contains(t, string(q), "tool: issue_summary")
}
