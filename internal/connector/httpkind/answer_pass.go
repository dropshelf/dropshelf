package httpkind

import (
	"bytes"
	"encoding/json"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// passed is the body for an answer passed on without being built into a value: the space between
// its values taken out and its texts written plainly, nothing else touched. Keys keep the API's
// order, a key written twice stays twice, and numbers stay as written. It is false for an answer
// that must be rebuilt to be right, which then decides what happens to it:
//
//   - nothing, or bytes that are not one JSON value or not text;
//   - an answer that holds the credential, in any spelling, since it must be taken out;
//   - an answer over maxBytes, since one with a key written twice is smaller once rebuilt.
//
// The body holds no more memory than it is long: it may be kept for as long as its answer is good.
func passed(raw []byte, redact []string, maxBytes int64) ([]byte, bool) {
	// The cheap looks come first, so an answer that will be rebuilt anyway is not copied for nothing.
	if len(raw) == 0 || !utf8.Valid(raw) || holdsPlainly(raw, redact) {
		return nil, false
	}
	buf := bytes.NewBuffer(make([]byte, 0, len(resultOpen)+len(raw)+len(resultClose)))
	buf.WriteString(resultOpen)
	// Compact reads the whole value and refuses anything that is not exactly one.
	if err := json.Compact(buf, raw); err != nil {
		return nil, false
	}
	if holdsSpelled(raw, redact) {
		return nil, false
	}
	body := respell(buf.Bytes())
	if int64(len(body)-len(resultOpen)) > maxBytes {
		return nil, false
	}
	body = append(body, resultClose...)
	if cap(body) > len(body)+len(body)/8 {
		// The buffer was sized for the answer as it came; what is left of it may be far shorter.
		body = bytes.Clone(body)
	}
	return body, true
}

// respell rewrites the texts of b, which is valid JSON, so that no character is spelled longer
// than JSON needs, as the JSON package writes a text: \uXXXX becomes the character it names, a
// surrogate pair the one character it makes, half a pair on its own the mark for a broken
// character, and \/ a slash. A quote, a backslash and a control character stay escaped, in their
// short form where there is one. Nothing grows, so it is done in place, and b is returned shorter.
//
// One thing differs from the JSON package by choice: the two line separators U+2028 and U+2029
// are left as characters, where it would write each as an escape twice as long.
func respell(b []byte) []byte {
	const slash = 0x5c // a backslash, which in valid JSON stands only inside a text
	first := bytes.IndexByte(b, slash)
	if first < 0 {
		return b
	}
	hex := func(s []byte) (rune, bool) {
		if len(s) < 4 {
			return 0, false
		}
		var r rune
		for _, c := range s[:4] {
			switch {
			case c >= '0' && c <= '9':
				r = r<<4 | rune(c-'0')
			case c >= 'a' && c <= 'f':
				r = r<<4 | rune(c-'a'+10)
			case c >= 'A' && c <= 'F':
				r = r<<4 | rune(c-'A'+10)
			default:
				return 0, false
			}
		}
		return r, true
	}
	const digits = "0123456789abcdef"
	// short is the letter of a control character's short escape, 0 where it has none.
	short := [0x20]byte{'\b': 'b', '\f': 'f', '\n': 'n', '\r': 'r', '\t': 't'}
	w := first
	for r := first; r < len(b); {
		if b[r] != slash || r+1 >= len(b) {
			b[w] = b[r]
			w, r = w+1, r+1
			continue
		}
		switch b[r+1] {
		case '/':
			b[w] = '/'
			w, r = w+1, r+2
		case 'u':
			c, ok := hex(b[r+2:])
			if !ok {
				// Not an escape JSON has: kept as it stands.
				b[w], b[w+1] = slash, 'u'
				w, r = w+2, r+2
				continue
			}
			used := 6
			if utf16.IsSurrogate(c) {
				pair := rune(unicode.ReplacementChar)
				if r+7 < len(b) && b[r+6] == slash && b[r+7] == 'u' {
					if low, ok := hex(b[r+8:]); ok {
						if p := utf16.DecodeRune(c, low); p != unicode.ReplacementChar {
							pair, used = p, 12
						}
					}
				}
				c = pair
			}
			// What is written is never longer than what was read, so it never runs past r+used.
			switch {
			case c == '"' || c == slash:
				b[w], b[w+1] = slash, byte(c)
				w += 2
			case c < 0x20 && short[c] != 0:
				b[w], b[w+1] = slash, short[c]
				w += 2
			case c < 0x20:
				copy(b[w:], []byte{slash, 'u', '0', '0', digits[c>>4], digits[c&0xf]})
				w += 6
			default:
				w += utf8.EncodeRune(b[w:w+4], c)
			}
			r += used
		default:
			// \" \\ \b \f \n \r \t: already as short as they can be.
			b[w], b[w+1] = slash, b[r+1]
			w, r = w+2, r+2
		}
	}
	return b[:w]
}
