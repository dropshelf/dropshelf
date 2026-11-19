package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/client"
)

// comments add --on: a pin placed by naming the element (design 2026-11-20 part 2).

func TestCheckSelector(t *testing.T) {
	for _, ok := range []string{"#title", "h1", "main > ul li:nth-of-type(2)", "button.add", "[data-role]", "[data-role=row]", `a[href="/about"]`,
		"li:first-child", "li:last-child", "li:nth-child(2n+1)", "li:nth-of-type(odd)", "li:not(.done)", "body > main > div:nth-of-type(2) > h1", "#überschrift",
		`[ data-id = "42" ]`, `li:not([title="a b"])`, "#-row", "._x", `[data-id="42"]`} {
		require.NoError(t, checkSelector(ok), ok)
		_, err := cascadia.Parse(ok)
		require.NoError(t, err, "the matcher reads what the check lets through: %s", ok)
	}
	for _, bad := range []string{"", "  ", "h1, h2", "h1 + p", "h1 ~ p", "*", "h1::before", "a:hover", `p:contains("x")`, "li:has(a)", "[href^=x]", "[href*=x]", "[a!=b]",
		"li:nth-of-type", "li:first-child(2)", "li:nth-of-type(a)", "li:not(a b)", "li:not(:not(a))", "li:not()", "[=x]", "[a=]", `[a="x]`, "[a", "li:nth-of-type(2", `[a="x\"y"]`,
		strings.Repeat("a", 513), "h1\n", "#1a", "#2025", "#-1", "#", ".", "a..b", ".1x", "[data-id=42]", "[1a]", "li:not(.a, .b)"} {
		require.Error(t, checkSelector(bad), "%q", bad)
	}
}

func TestPinPageKey(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"/", ""}: "/", {"/index.html", ""}: "/", {"/about/", ""}: "/about", {"/about/index.html", ""}: "/about", {"/about.html", ""}: "/about.html",
		{"/", "#/settings"}: "/#/settings", {"/app/", "#!/x"}: "/app#!/x", {"/", "#top"}: "/", {"/a//", ""}: "/a",
	} {
		require.Equal(t, want, pinPageKey(in[0], in[1]), "%v", in)
	}
	require.Equal(t, "Tag the release", pinText("  Tag\n the \t release\x00 "))
	require.Len(t, []rune(pinText(strings.Repeat("é", 300))), 200)
}

// pinDrop is a drop with a page whose heading has an id, a list of two rows and a button, and a
// second page under /about/.
func pinDrop(t *testing.T) (*realServer, *tenv) {
	t.Helper()
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{
		"index.html":       `<h1 id="title">Team lunch</h1><ul id="list"><li>Pho</li><li>Tacos</li></ul><button class="add">ADD</button>`,
		"about/index.html": `<h1>About</h1><p id="who">Kari</p>`,
		"data.json":        `{}`,
	})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	return s, e
}

// anchorOf is the anchor the API holds for comment n.
func anchorOf(t *testing.T, s *realServer, n int) map[string]any {
	t.Helper()
	status, b := s.do(s.alice(), "GET", s.URL+"/api/v1/drops/lunch/comments", "", nil)
	require.Equal(t, http.StatusOK, status, string(b))
	var page struct{ Items []map[string]any }
	require.NoError(t, json.Unmarshal(b, &page))
	for _, c := range page.Items {
		if num, _ := c["number"].(float64); int(num) == n {
			a, _ := c["anchor"].(map[string]any)
			return a
		}
	}
	return nil
}

func TestCommentsAddPinsToAnElement(t *testing.T) {
	s, e := pinDrop(t)
	require.Equal(t, ExitOK, e.run("comments", "add", "The title is too small", "--change-request", "--on", "#title", "-d", "lunch"), e.err.String())
	require.Equal(t, "Added #1 on lunch, a change request, pinned on /, the heading (#title).\n", e.out.String())
	require.Empty(t, e.err.String())
	require.Equal(t, map[string]any{"path": "/", "selector": "#title", "tag": "h1", "text": ""}, anchorOf(t, s, 1),
		"no box, no width, and no text taken from the page: the viewer compares against the text as drawn")

	require.Equal(t, ExitOK, e.run("comments", "-d", "lunch"), e.err.String())
	require.Contains(t, e.out.String(), "    on /, the heading (#title)\n")

	// A second page, reached through the host's own redirect, is keyed as the viewer keys it.
	require.Equal(t, ExitOK, e.run("comments", "add", "Who is Kari?", "--on", "#who", "--page", "/about", "--text", "  Kari ", "-d", "lunch"), e.err.String())
	require.Contains(t, e.out.String(), `pinned on /about, the paragraph "Kari" (#who).`)
	require.Equal(t, map[string]any{"path": "/about", "selector": "#who", "tag": "p", "text": "Kari"}, anchorOf(t, s, 2))

	// A hash route is part of the key, and the page before the # is what is read.
	require.Equal(t, ExitOK, e.run("comments", "add", "x", "--on", "button.add", "--page", "/#/settings", "-d", "lunch"), e.err.String())
	require.Equal(t, "/#/settings", anchorOf(t, s, 3)["path"])
	require.Equal(t, "button", anchorOf(t, s, 3)["tag"])
}

// A selector that finds several elements, or none, posts nothing; --tag posts a pin for an element
// the page's script draws, on the caller's word, and says so.
func TestCommentsAddRefusesAPinItCannotPlace(t *testing.T) {
	s, e := pinDrop(t)
	count := func() int {
		t.Helper()
		status, b := s.do(s.alice(), "GET", s.URL+"/api/v1/drops/lunch/comments", "", nil)
		require.Equal(t, http.StatusOK, status)
		var page client.CommentPage
		require.NoError(t, json.Unmarshal(b, &page))
		return len(page.Items)
	}
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "li", "-d", "lunch"))
	require.Contains(t, e.err.String(), "2 elements of / match")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "#row-7", "-d", "lunch"))
	require.Contains(t, e.err.String(), "add --tag")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "#title", "--tag", "li", "-d", "lunch"))
	require.Contains(t, e.err.String(), "is a <h1>")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "h1:contains(Team)", "-d", "lunch"))
	require.Contains(t, e.err.String(), ":contains is not taken")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--page", "/about", "-d", "lunch"), "--page without --on")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "h1", "--page", "about", "-d", "lunch"))
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "h1", "--tag", "LI", "-d", "lunch"))
	require.Equal(t, ExitFailure, e.run("comments", "add", "x", "--on", "h1", "--page", "/nope", "-d", "lunch"))
	require.Contains(t, e.err.String(), "404")
	require.Equal(t, ExitFailure, e.run("comments", "add", "x", "--on", "h1", "--page", "/data.json", "-d", "lunch"))
	require.Contains(t, e.err.String(), "not a page")
	require.Zero(t, count(), "nothing was posted")

	require.Equal(t, ExitOK, e.run("comments", "add", "The seventh row is wrong", "--on", "#row-7", "--tag", "li", "-d", "lunch"), e.err.String())
	require.Contains(t, e.err.String(), "the pin is on your word")
	require.Equal(t, map[string]any{"path": "/", "selector": "#row-7", "tag": "li", "text": ""}, anchorOf(t, s, 1))
	require.Equal(t, 1, count())
}

// What a browser never shows is not something to pin: a template's content is not in the document,
// and an element in the head draws nothing.
func TestAPinIsOnSomethingAVisitorSees(t *testing.T) {
	s := newRealServer(t)
	s.addDrop(s.alice(), "lunch", map[string]string{
		"index.html": `<html><head><title>Lunch</title><meta name="x" id="m"></head><body><ul id="list"><li class="row">Pho</li></ul>` +
			`<template id="tpl"><li class="row">row</li><p class="only-here">x</p></template><p id="note">ADD a place</p></body></html>`,
		"my page/index.html": `<h1 id="t">Spaced</h1>`,
	})
	e := newTEnv(t)
	s.signIn(e, s.alice())
	require.Equal(t, ExitOK, e.run("comments", "add", "x", "--on", "li.row", "-d", "lunch"), e.err.String())
	require.Empty(t, e.err.String(), "the template's copy is not counted, so one row matches")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", ".only-here", "-d", "lunch"))
	require.Contains(t, e.err.String(), "add --tag", "what is only in a template is not in the page")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "#m", "-d", "lunch"))
	require.Contains(t, e.err.String(), "which a page does not show")
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "title", "-d", "lunch"))

	// A text the element cannot start with is said, since it would hide a pin that is otherwise right.
	require.Equal(t, ExitOK, e.run("comments", "add", "x", "--on", "#note", "--text", "Add a place", "-d", "lunch"), e.err.String())
	require.Contains(t, e.err.String(), `does not start with "Add a place"`)
	require.Equal(t, ExitOK, e.run("comments", "add", "x", "--on", "#note", "--text", "ADD a", "-d", "lunch"), e.err.String())
	require.Empty(t, e.err.String())

	// A page's path is kept as a browser spells it.
	require.Equal(t, ExitOK, e.run("comments", "add", "x", "--on", "#t", "--page", "/my page/", "-d", "lunch"), e.err.String())
	require.Equal(t, "/my%20page", anchorOf(t, s, 4)["path"])
	require.Equal(t, ExitUsage, e.run("comments", "add", "x", "--on", "#t", "--page", "/?x=1", "-d", "lunch"))
}

func TestAPinNeedsALivePage(t *testing.T) {
	s := newRealServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	realFiles(t, e.dir, map[string]string{"index.html": `<h1 id="t">Draft</h1>`})
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "later", "--draft", "--note", "One"), e.err.String())
	require.Equal(t, ExitFailure, e.run("comments", "add", "x", "--on", "#t"))
	require.Contains(t, e.err.String(), "no live version yet")
}
