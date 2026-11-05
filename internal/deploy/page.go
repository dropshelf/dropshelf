package deploy

import (
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// pageMetaBytes is how much of a page PageMeta reads. A title and a description sit in the head,
// which is well inside this for any page a person wrote; a page that puts them further down is
// read as having none.
const pageMetaBytes = 64 << 10

// nameLimit and descriptionLimit are the API's limits on the two fields, in runes (design
// 2026-10-18 section 2). PageMeta cuts to them so a page's words fit without a refusal.
const (
	nameLimit        = 120
	descriptionLimit = 1000
)

// PageMeta reads what a page says about itself: the text of the first <title> and the content of
// the first <meta name="description">, with runs of whitespace collapsed, trimmed, and cut to the
// field limits. It reads the first 64 KB and stops at the end of the head, so a title in the body
// is not a title. Bytes that are not UTF-8 answer nothing: a name is text, not a guess at an
// encoding.
func PageMeta(r io.Reader) (title, description string) {
	raw, err := io.ReadAll(io.LimitReader(r, pageMetaBytes))
	if err != nil {
		return "", ""
	}
	// The cut can land inside a multi-byte letter; what is cut off was never going to be read, and
	// a page is not "not UTF-8" for it.
	if len(raw) == pageMetaBytes {
		raw = trimPartialRune(raw)
	}
	if !utf8.Valid(raw) {
		return "", ""
	}
	z := html.NewTokenizer(strings.NewReader(string(raw)))
	var inTitle bool
	var titleText strings.Builder
	gotTitle := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return clean(titleText.String(), nameLimit), description
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			switch string(name) {
			case "title":
				if !gotTitle {
					inTitle = true
				}
			case "meta":
				if description == "" && hasAttr {
					var metaName, content string
					for {
						k, v, more := z.TagAttr()
						switch strings.ToLower(string(k)) {
						case "name":
							metaName = strings.ToLower(string(v))
						case "content":
							content = string(v)
						}
						if !more {
							break
						}
					}
					if metaName == "description" {
						description = clean(content, descriptionLimit)
					}
				}
			case "body":
				return clean(titleText.String(), nameLimit), description
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "title":
				if inTitle {
					inTitle, gotTitle = false, true
				}
			case "head":
				return clean(titleText.String(), nameLimit), description
			}
		case html.TextToken:
			if inTitle {
				titleText.Write(z.Text())
			}
		}
	}
}

// trimPartialRune drops the bytes of an incomplete letter at the end of b, at most three: while the
// last rune decodes as a one-byte error, the cut went through a letter.
func trimPartialRune(b []byte) []byte {
	for i := 0; i < 3 && len(b) > 0; i++ {
		if r, size := utf8.DecodeLastRune(b); r != utf8.RuneError || size != 1 {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}

// clean drops control characters (a name is text, and the API refuses them), collapses whitespace,
// trims, and cuts to limit runes.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r == '\r' || (r >= 0x20 && r != 0x7f) {
			return r
		}
		return -1
	}, s)
	out := strings.Join(strings.Fields(s), " ")
	if runes := []rune(out); len(runes) > limit {
		out = strings.TrimSpace(string(runes[:limit]))
	}
	return out
}
