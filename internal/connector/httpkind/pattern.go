package httpkind

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A path is "/" followed by segments. A segment of a grant's pattern is a literal, "*" for exactly
// one segment, or, last, "**" for the rest. A segment of a call's path is a literal or exactly one
// {{name}} placeholder. Nothing is normalised: literals are compared as they are written, so the
// rules below refuse every form two systems could read differently.

// segmentChars is what a literal segment may hold: the characters a URL path takes as they are,
// and percent-escapes.
var segmentChars = regexp.MustCompile(`^(?:[A-Za-z0-9\-._~!$&'()+,=:@]|%[0-9A-Fa-f]{2})*$`)

// placeholderSeg is a segment that is exactly one placeholder.
var placeholderSeg = regexp.MustCompile(`^\{\{([a-z_][a-z0-9_]{0,63})\}\}$`)

// maxDecodes is how many times a segment is decoded while it keeps changing. Nothing legitimate is
// escaped this many times over.
const maxDecodes = 6

// dotLike are characters some systems fold into a full stop, and slashLike into a slash or a
// backslash, when they normalise text: a segment is read with them folded, so a fullwidth ".."
// is a dot segment here too.
var (
	dotLike   = strings.NewReplacer("\uff0e", ".", "\u2024", ".", "\ufe52", ".", "\u2025", "..", "\u3002", ".")
	slashLike = "\uff0f\u2215\u2044\uff3c\u29f5\u29f9\ufe68"
)

// danger says why a segment could be read as something other than one ordinary segment, by this
// code's reading or by another system's, or "" when it could not. raw is the segment as written
// or as a visitor gave it. It is read as written and then decoded again and again, because a proxy
// in front of an API may decode once more than the API does, and each reading is held to the same
// rules: no slash or backslash, no control character, nothing that is not text, and no dot segment,
// counting one that is followed by ;parameters or wrapped in spaces, which some servers drop.
func danger(raw string) string {
	text := raw
	for range maxDecodes {
		if why := readingDanger(text); why != "" {
			return why
		}
		next, err := url.PathUnescape(text)
		if err != nil || next == text {
			return ""
		}
		text = next
	}
	if why := readingDanger(text); why != "" {
		return why
	}
	return "it is escaped more times over than any system needs"
}

// readingDanger holds one reading of a segment to the rules danger gives.
func readingDanger(text string) string {
	if !utf8.ValidString(text) {
		return "it does not decode to text"
	}
	if strings.ContainsAny(text, `/\`) || strings.ContainsAny(text, slashLike) {
		return "it holds a slash or a backslash"
	}
	if strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return "it holds a control character"
	}
	// What a server that drops ;parameters, trims spaces and folds lookalike dots would be left with.
	core, _, _ := strings.Cut(text, ";")
	core = strings.TrimFunc(dotLike.Replace(core), unicode.IsSpace)
	if core == "." || core == ".." {
		return "it can be read as a dot segment"
	}
	if text != "" && strings.TrimFunc(text, unicode.IsSpace) == "" {
		return "it is only spaces"
	}
	return ""
}

// split reads a path into its segments. "/" has none. A trailing slash is an empty last segment,
// kept because "/a/" and "/a" are two addresses.
func split(path string) ([]string, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("a path starts with /")
	}
	if path == "/" {
		return nil, nil
	}
	segs := strings.Split(path[1:], "/")
	for i, s := range segs {
		if s == "" && i != len(segs)-1 {
			return nil, errors.New("a path may not hold an empty segment (//)")
		}
	}
	return segs, nil
}

// literal holds a literal segment to what is safe to compare and to send as written.
func literal(s string) error {
	switch {
	case s == "." || s == "..":
		return fmt.Errorf("a path may not hold the segment %q", s)
	case strings.ContainsRune(s, ';'):
		return fmt.Errorf("the segment %q holds a ;, which some servers read as the start of parameters and drop", s)
	case !segmentChars.MatchString(s):
		return fmt.Errorf("the segment %q holds a character a path does not take as it is; escape it as %%XX", s)
	}
	if why := danger(s); why != "" {
		return fmt.Errorf("the segment %q cannot be used: %s", s, why)
	}
	// A written segment has no need of a ; in any spelling. A visitor's value may hold one.
	for text, i := s, 0; i < maxDecodes; i++ {
		next, err := url.PathUnescape(text)
		if err != nil || next == text {
			break
		}
		if strings.ContainsRune(next, ';') {
			return fmt.Errorf("the segment %q holds an escaped ;, which some servers read as the start of parameters and drop", s)
		}
		text = next
	}
	return nil
}

// Pattern is one path a grant admits.
type Pattern struct {
	segs []string
	// rest is a pattern that ends in **: the segments before it, then anything.
	rest bool
	raw  string
}

// ParsePattern reads a grant's path pattern.
func ParsePattern(path string) (Pattern, error) {
	segs, err := split(path)
	if err != nil {
		return Pattern{}, err
	}
	p := Pattern{raw: path}
	for i, s := range segs {
		switch {
		case s == "**":
			if i != len(segs)-1 {
				return Pattern{}, errors.New("** stands for the rest of a path, so it comes last")
			}
			p.rest = true
			continue
		case s == "*":
		case strings.Contains(s, "*"):
			return Pattern{}, fmt.Errorf("the segment %q mixes * with text; * stands for one whole segment", s)
		default:
			if err := literal(s); err != nil {
				return Pattern{}, err
			}
		}
		p.segs = append(p.segs, s)
	}
	return p, nil
}

// String is the pattern as it was written.
func (p Pattern) String() string { return p.raw }

// Literals is how many of the pattern's segments are literals: of two patterns that cover a call,
// the one with more says more about where it may go.
func (p Pattern) Literals() int {
	n := 0
	for _, s := range p.segs {
		if s != "*" && s != "" {
			n++
		}
	}
	return n
}

// CallPath is a call's path: literals and placeholders.
type CallPath struct {
	segs []callSeg
	raw  string
}

// callSeg is a literal, or the name of the parameter that fills the segment.
type callSeg struct{ lit, param string }

// ParseCallPath reads a call's path. A placeholder fills a whole segment.
func ParseCallPath(path string) (CallPath, error) {
	segs, err := split(path)
	if err != nil {
		return CallPath{}, err
	}
	c := CallPath{raw: path}
	for _, s := range segs {
		if m := placeholderSeg.FindStringSubmatch(s); m != nil {
			c.segs = append(c.segs, callSeg{param: m[1]})
			continue
		}
		if strings.Contains(s, "{{") || strings.Contains(s, "}}") {
			return CallPath{}, fmt.Errorf("the segment %q mixes a placeholder with text; a placeholder fills one whole segment", s)
		}
		if err := literal(s); err != nil {
			return CallPath{}, err
		}
		c.segs = append(c.segs, callSeg{lit: s})
	}
	return c, nil
}

// String is the path as it was written.
func (c CallPath) String() string { return c.raw }

// Placeholders are the names that fill segments, in order.
func (c CallPath) Placeholders() []string {
	var out []string
	for _, s := range c.segs {
		if s.param != "" {
			out = append(out, s.param)
		}
	}
	return out
}

// Covers reports whether the pattern admits the call's path, segment by segment: a literal admits
// the same literal, * admits any one segment that is not empty, and ** admits the rest. A
// placeholder is admitted only by * or **: its value is not known until the call runs.
func (p Pattern) Covers(c CallPath) bool {
	if p.rest {
		if len(c.segs) < len(p.segs) {
			return false
		}
	} else if len(c.segs) != len(p.segs) {
		return false
	}
	for i, want := range p.segs {
		got := c.segs[i]
		switch {
		case want == "*":
			if got.param == "" && got.lit == "" {
				return false
			}
		case got.param != "" || got.lit != want:
			return false
		}
	}
	return true
}
