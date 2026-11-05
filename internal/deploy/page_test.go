package deploy

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// PageMeta reads what a drop's page says about itself: the first <title> and the first meta
// description, as a person would read them (design 2026-10-18 section 2).
func TestPageMeta(t *testing.T) {
	long := strings.Repeat("ab", 100)
	cases := []struct {
		name, html, title, description string
	}{
		{"plain", `<html><head><title>Lunch vote</title><meta name="description" content="Where we eat on Friday"></head><body></body></html>`, "Lunch vote", "Where we eat on Friday"},
		{"capitals and attribute case", `<HEAD><TITLE>Lunch</TITLE><META NAME="Description" CONTENT="Food"></HEAD>`, "Lunch", "Food"},
		{"whitespace collapsed", "<title>\n  Lunch\n\tvote  \n</title>", "Lunch vote", ""},
		{"entities decoded", `<title>Fish &amp; chips</title>`, "Fish & chips", ""},
		{"a title of whitespace is none", "<title>   </title>", "", ""},
		{"no head at all", `<p>Hello</p>`, "", ""},
		{"no title but a description", `<meta name="description" content="Only this">`, "", "Only this"},
		{"other metas are not descriptions", `<meta name="author" content="Kari"><meta property="og:description" content="no">`, "", ""},
		{"a title in the body is not read", `<head></head><body><title>Late</title></body>`, "", ""},
		{"the first of each wins", `<title>One</title><title>Two</title>`, "One", ""},
		{"cut to 120 runes at a multi-byte letter", "<title>" + strings.Repeat("é", 130) + "</title>", strings.Repeat("é", 120), ""},
		{"a title past 64 KB is not seen", "<!--" + strings.Repeat("x", 70<<10) + "--><title>" + long + "</title>", "", ""},
		{"not UTF-8 is none", "<title>caf\xe9</title>", "", ""},
		{"a multi-byte letter split at the 64 KB cut keeps the title", "<title>Lunch vote</title><!--" + strings.Repeat("x", 64<<10-len("<title>Lunch vote</title><!--")-1) + "é" + strings.Repeat("y", 100) + "-->", "Lunch vote", ""},
		{"control characters are dropped", "<title>a\x07b &#1; c</title><meta name=\"description\" content=\"x\x1fy\">", "ab c", "xy"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			title, description := PageMeta(strings.NewReader(c.html))
			require.Equal(t, c.title, title)
			require.Equal(t, c.description, description)
		})
	}
}

func TestPageMetaCutsTheDescription(t *testing.T) {
	_, d := PageMeta(strings.NewReader(`<meta name="description" content="` + strings.Repeat("w ", 700) + `">`))
	require.LessOrEqual(t, len([]rune(d)), 1000)
	require.NotEmpty(t, d)
}

// trimPartialRune drops only an incomplete letter at the end of a cut, never a whole one.
func TestTrimPartialRune(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"ascii", "abc", "abc"},
		{"a whole two-byte letter", "ab\xc3\xa9", "ab\xc3\xa9"},
		{"a two-byte letter cut after one", "ab\xc3", "ab"},
		{"a three-byte letter cut after one", "ab\xe2", "ab"},
		{"a three-byte letter cut after two", "ab\xe2\x82", "ab"},
		{"a four-byte letter cut after three", "ab\xf0\x9f\x98", "ab"},
		{"a whole four-byte letter", "ab\xf0\x9f\x98\x80", "ab\xf0\x9f\x98\x80"},
		{"a whole letter after a whole one", "\xc3\xa9x", "\xc3\xa9x"},
	} {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, string(trimPartialRune([]byte(c.in))))
		})
	}
}
