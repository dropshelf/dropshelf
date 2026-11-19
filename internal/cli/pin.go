package cli

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/dropshelf/dropshelf/internal/client"
)

// A pin placed from the CLI (design 2026-11-20 part 2). comments add --on names an element of the
// drop's live page with a CSS selector. The CLI reads the page as the drop serves it, without
// running its script, and checks that the selector finds one element; the viewer's pin script
// then finds the same element when someone opens the drop. The pin has no box and no width, which
// only a viewer can measure, and no text unless it is given: the script compares against the text
// as drawn, which the page as served does not tell.

const (
	// pinMaxPage is how much of a page the CLI reads to look a selector up in.
	pinMaxPage = 2 << 20
	// pinMaxHops is how many redirects on the drop's own host the CLI follows to the page.
	pinMaxHops = 4
	// The server's limits for an anchor (internal/api/anchor.go).
	pinMaxSelectorBytes = 512
	pinMaxTextRunes     = 200
	pinMaxPathBytes     = 1024
)

var pinTag = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// pinPseudo are the pseudo-classes a pin's selector may use: the ones a browser and the CLI's
// matcher read the same way. The matcher also takes some no browser does, which would post a pin
// that never shows.
var pinPseudo = map[string]bool{
	"nth-of-type": true, "nth-child": true, "first-child": true, "last-child": true,
	"first-of-type": true, "last-of-type": true, "not": true,
}

var pinNth = regexp.MustCompile(`^\s*(odd|even|[0-9n+\- ]+)\s*$`)

const pinSelectorHelp = "--on takes a selector made of tags, #ids, .classes, [attr] and [attr=value], :nth-of-type(), :nth-child(), :first-child, :last-child, :not(), and the \"a b\" and \"a > b\" combinators"

func selectorRefused(what string) error {
	return usage("%s; %s is not taken", pinSelectorHelp, what)
}

// identStart reports whether s starts as a CSS identifier does: a letter, _, a character outside
// ASCII, or a - that a digit does not follow.
func identStart(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	switch {
	case c == '-':
		return len(s) > 1 && s[1] != '-' && (s[1] < '0' || s[1] > '9') && nameByte(s[1])
	case c >= '0' && c <= '9':
		return false
	}
	return nameByte(c)
}

func nameByte(c byte) bool {
	return c == '-' || c == '_' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// checkSelector refuses a selector outside the subset above.
func checkSelector(sel string) error {
	switch {
	case strings.TrimSpace(sel) == "":
		return usage("--on needs a selector, such as '#title' or 'main button'")
	case len(sel) > pinMaxSelectorBytes:
		return usage("the selector is %d bytes, and a pin's selector is at most %d", len(sel), pinMaxSelectorBytes)
	case hasControlByte(sel):
		return usage("the selector holds a control character")
	}
	return scanSelector(sel, false)
}

func hasControlByte(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func scanSelector(s string, inNot bool) error {
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '[':
			end, err := scanAttr(s, i)
			if err != nil {
				return err
			}
			i = end
		case c == ':':
			if i+1 < len(s) && s[i+1] == ':' {
				return selectorRefused("a pseudo-element (::)")
			}
			j := i + 1
			for j < len(s) && nameByte(s[j]) {
				j++
			}
			name := s[i+1 : j]
			if !pinPseudo[name] {
				return selectorRefused(":" + name)
			}
			needsArgs := name == "not" || strings.HasPrefix(name, "nth-")
			if j >= len(s) || s[j] != '(' {
				if needsArgs {
					return selectorRefused(":" + name + " without ()")
				}
				i = j
				continue
			}
			if !needsArgs {
				return selectorRefused(":" + name + "()")
			}
			depth, k := 1, j+1
			for k < len(s) && depth > 0 {
				switch s[k] {
				case '(':
					depth++
				case ')':
					depth--
				}
				k++
			}
			if depth != 0 {
				return selectorRefused("an unclosed (")
			}
			inner := s[j+1 : k-1]
			if name == "not" {
				if inNot || compound(inner) || strings.TrimSpace(inner) == "" {
					return selectorRefused(":not(" + inner + ")")
				}
				if err := scanSelector(inner, true); err != nil {
					return err
				}
			} else if !pinNth.MatchString(inner) {
				return selectorRefused(":" + name + "(" + inner + ")")
			}
			i = k
		case c == '#' || c == '.':
			// A browser refuses an id or a class that does not start as an identifier does, #1a for
			// one, where the CLI's matcher takes it: the pin would be posted and never shown.
			if !identStart(s[i+1:]) {
				what := "an id"
				if c == '.' {
					what = "a class"
				}
				return selectorRefused(fmt.Sprintf("%s that starts with a digit or is empty (write [id=\"1a\"] for an id like that)", what))
			}
			i++
		case c == ' ' || c == '>' || nameByte(c):
			i++
		default:
			return selectorRefused(fmt.Sprintf("%q", string(c)))
		}
	}
	return nil
}

// compound reports whether s holds a combinator or a list: a space, > or , outside brackets and quotes.
func compound(s string) bool {
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[':
			depth++
		case c == ']':
			depth--
		case depth == 0 && (c == ' ' || c == '>' || c == ','):
			return true
		}
	}
	return false
}

// scanAttr reads [name], [name=value] or [name="value"] from s[i], which is '[', and answers the
// index after the ']'.
func scanAttr(s string, i int) (int, error) {
	skip := func(j int) int {
		for j < len(s) && s[j] == ' ' {
			j++
		}
		return j
	}
	start := skip(i + 1)
	j := start
	for j < len(s) && nameByte(s[j]) {
		j++
	}
	if j == start || !identStart(s[start:j]) {
		return 0, selectorRefused("an attribute selector without a name")
	}
	j = skip(j)
	if j < len(s) && s[j] == ']' {
		return j + 1, nil
	}
	if j >= len(s) || s[j] != '=' {
		return 0, selectorRefused("an attribute selector other than [attr] and [attr=value]")
	}
	j = skip(j + 1)
	if j < len(s) && (s[j] == '"' || s[j] == '\'') {
		q := s[j]
		k := j + 1
		for k < len(s) && s[k] != q {
			if s[k] == '\\' {
				return 0, selectorRefused("a backslash in an attribute's value")
			}
			k++
		}
		if k >= len(s) {
			return 0, selectorRefused("an unclosed quote")
		}
		j = k + 1
	} else {
		k := j
		for k < len(s) && nameByte(s[k]) {
			k++
		}
		switch {
		case k == j:
			return 0, selectorRefused("an attribute selector with no value after =")
		case !identStart(s[j:k]):
			return 0, selectorRefused(fmt.Sprintf("the unquoted value %s (quote a value that starts with a digit: [%s=\"%s\"])", s[j:k], strings.TrimSpace(s[start:strings.IndexByte(s[start:], '=')+start]), s[j:k]))
		}
		j = k
	}
	j = skip(j)
	if j >= len(s) || s[j] != ']' {
		return 0, selectorRefused("an unclosed [")
	}
	return j + 1, nil
}

// pinPageKey is the page key the viewer's pin script gives a page (pins.js pageKey): the pathname
// with a trailing index.html or slash dropped, / staying /, and the hash kept when it is a route.
func pinPageKey(pathname, hash string) string {
	p := pathname
	if strings.HasSuffix(p, "/index.html") {
		p = strings.TrimSuffix(p, "index.html")
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	if p == "" {
		p = "/"
	}
	if strings.HasPrefix(hash, "#/") || strings.HasPrefix(hash, "#!") {
		if route := p + hash; len(route) <= pinMaxPathBytes {
			return route
		}
	}
	return p
}

// pinText is text as an anchor holds it: whitespace collapsed, control characters gone, at most 200
// characters, the way the pin script reads an element's text.
func pinText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > pinMaxTextRunes {
		s = string([]rune(s)[:pinMaxTextRunes])
	}
	return s
}

// pinPage reads the drop's live page at path as the drop serves it, following redirects that stay
// on the drop's own host, and answers the pathname it ended on.
func (a *app) pinPage(c *client.Client, dropURL, path string) (string, []byte, error) {
	base, err := url.Parse(dropURL)
	if err != nil {
		return "", nil, err
	}
	for hop := 0; ; hop++ {
		// No Accept header: one that asks for a page makes the drop's host answer a refused sign-in
		// with its sign-in page's address, where a plain request gets the 401 that says so.
		res, err := c.DropRequest(a.ctx, dropURL, http.MethodGet, path, nil, -1, nil)
		if err != nil {
			return "", nil, err
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 && res.Header.Get("Location") != "" {
			_ = res.Body.Close()
			at, err := base.Parse(path)
			if err != nil {
				return "", nil, err
			}
			next, err := at.Parse(res.Header.Get("Location"))
			if err == nil && next.Host != base.Host && strings.HasSuffix(next.Path, "/auth/login") {
				return "", nil, &exitError{code: ExitSignIn, msg: "the drop's address did not accept your sign-in; run dropshelf login, or check DROPSHELF_TOKEN"}
			}
			if err != nil || next.Host != base.Host || next.Scheme != base.Scheme || hop >= pinMaxHops {
				return "", nil, failure("the drop redirects %s to %s, which the CLI does not follow; give --page the page's own address", path, res.Header.Get("Location"))
			}
			path = next.EscapedPath()
			if next.RawQuery != "" {
				path += "?" + next.RawQuery
			}
			continue
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, pinMaxPage+1))
		_ = res.Body.Close()
		if err != nil {
			return "", nil, err
		}
		pathname, _, _ := strings.Cut(path, "?")
		switch {
		case res.StatusCode == http.StatusUnauthorized:
			return "", nil, &exitError{code: ExitSignIn, msg: "the drop's address did not accept your sign-in; run dropshelf login, or check DROPSHELF_TOKEN"}
		case res.StatusCode != http.StatusOK:
			return "", nil, failure("the drop answered %s for %s, so there is no page there to pin a comment on", res.Status, pathname)
		case len(body) > pinMaxPage:
			return "", nil, failure("%s is over %d MB, more than the CLI reads to place a pin; pin the comment in the dashboard", pathname, pinMaxPage>>20)
		}
		if t, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type")); t != "text/html" {
			return "", nil, failure("%s is %s, not a page: a comment is pinned on a page", pathname, res.Header.Get("Content-Type"))
		}
		return pathname, body, nil
	}
}

// pinFor builds the anchor for comments add --on. checked is whether the page as served holds the
// element: when it does not, the anchor is the caller's word, which needs tag.
func (a *app) pinFor(c *client.Client, slug, selector, page, tag, text string) (anchor *client.Anchor, checked bool, err error) {
	if err := checkSelector(selector); err != nil {
		return nil, false, err
	}
	sel, err := cascadia.Parse(selector)
	if err != nil {
		return nil, false, usage("--on %q is not a selector a browser takes (%v); check for a stray or doubled >, # or .", selector, err)
	}
	if tag != "" && !pinTag.MatchString(tag) {
		return nil, false, usage("--tag takes an element's name in lowercase, such as li or button, not %q", tag)
	}
	if page == "" {
		page = "/"
	}
	if !strings.HasPrefix(page, "/") || strings.HasPrefix(page, "//") || hasControlByte(page) {
		return nil, false, usage("--page takes a page's path on the drop, such as / or /about, not %q", page)
	}
	at, err := url.Parse(page)
	if err != nil || at.Host != "" || at.Scheme != "" || at.RawQuery != "" {
		return nil, false, usage("--page takes a page's path on the drop, such as / or /about, with no query, not %q", page)
	}
	// The path and the hash as a browser spells them, percent-encoded, which is what the viewer's
	// page key is made of.
	pathname, hash := at.EscapedPath(), ""
	if at.Fragment != "" {
		hash = "#" + at.EscapedFragment()
	}
	d, err := c.Drop(a.ctx, slug)
	if err != nil {
		return nil, false, err
	}
	if d.CurrentDeploy == nil {
		return nil, false, failure("%s has no live version yet, and a comment is pinned on the live page; publish first", slug)
	}
	final, body, err := a.pinPage(c, d.URL, pathname)
	if err != nil {
		return nil, false, err
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, false, failure("%s could not be read as a page: %v", final, err)
	}
	var found []*html.Node
	unseen := ""
	for _, n := range cascadia.QueryAll(doc, sel) {
		switch why := neverShown(n); {
		case why == "template":
			// A browser keeps a template's content out of the document: querySelector never finds it.
		case why != "":
			unseen = why
		default:
			found = append(found, n)
		}
	}
	if len(found) == 0 && unseen != "" && tag == "" {
		return nil, false, usage("%q finds only a <%s> in %s, which a page does not show; pin an element a visitor sees", selector, unseen, final)
	}
	switch {
	case len(found) > 1:
		return nil, false, usage("%d elements of %s match %q; narrow it to one, by an id where the page has one", len(found), final, selector)
	case len(found) == 1:
		is := strings.ToLower(found[0].Data)
		if tag != "" && tag != is {
			return nil, false, usage("%q is a <%s> in %s, not a <%s>; leave --tag out", selector, is, final, tag)
		}
		tag, checked = is, true
		if !pinTag.MatchString(tag) {
			return nil, false, failure("the element %q finds is a <%s>, which a pin cannot name", selector, is)
		}
		if want := pinText(text); want != "" && !strings.HasPrefix(pinText(textOf(found[0])), want) {
			a.note("The element's text in the page as served does not start with %q. The pin shows only where the text a visitor sees starts with it; leave --text out when unsure.", want)
		}
	case tag == "":
		return nil, false, usage("nothing in %s as the drop serves it matches %q; if the page's script draws the element, add --tag with its name, such as --tag li, or pin its container", final, selector)
	}
	key := pinPageKey(final, hash)
	if len(key) > pinMaxPathBytes {
		return nil, false, usage("the page's path is over %d bytes", pinMaxPathBytes)
	}
	return &client.Anchor{Path: key, Selector: selector, Tag: tag, Text: pinText(text)}, checked, nil
}

// neverShown is why a browser never shows n as part of the page: "template" when it sits inside a
// template, whose content is not in the document at all, or the tag of an element that draws
// nothing, n's own or the head it sits in. "" for an element a page can show.
func neverShown(n *html.Node) string {
	why := ""
	for at := n; at != nil; at = at.Parent {
		if at.Type != html.ElementNode {
			continue
		}
		switch tag := strings.ToLower(at.Data); tag {
		case "template":
			if at != n {
				return "template"
			}
			why = tag
		case "head", "script", "style", "noscript", "title", "meta", "link", "base":
			if why == "" {
				why = tag
			}
		}
	}
	return why
}

// textOf is an element's text as the page's source holds it.
func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(at *html.Node) {
		if at.Type == html.TextNode {
			b.WriteString(at.Data)
		}
		for c := at.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
