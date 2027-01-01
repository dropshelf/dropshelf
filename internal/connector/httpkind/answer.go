package httpkind

import (
	"bytes"
	"encoding/json"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// answerBody turns the bytes an API answered with into the body a run returns, {"result": ...}:
// the credential taken out in each form in redact, the answer narrowed as def says, and the
// result held to maxBytes, counted as it is sent. status is the status the answer came with, for
// an answer that turns out not to be JSON.
//
// An answer the call does not narrow is passed on without being built into a value, where that is
// safe, which costs its own size in memory. Every other answer is rebuilt, which costs many times
// that. The two spell their texts the same way.
func answerBody(raw []byte, status int, def connector.HTTPDef, redact []string, maxBytes int64) ([]byte, error) {
	if def.Pick == "" && len(def.Fields) == 0 {
		if body, ok := passed(raw, redact, maxBytes); ok {
			return body, nil
		}
	}
	return rebuilt(raw, status, def, redact, maxBytes)
}

// resultOpen and resultClose stand around an answer in a run's body.
const resultOpen, resultClose = `{"result":`, "}"

// holdsPlainly is whether a form of the credential stands in raw as it is written.
func holdsPlainly(raw []byte, redact []string) bool {
	for _, form := range redact {
		if bytes.Contains(raw, []byte(form)) {
			return true
		}
	}
	return false
}

// holdsSpelled is whether a form of the credential stands in a text or a key of raw, which is
// valid JSON, spelled with an escape: JSON may write any character as one, so every text that
// holds an escape is read as the text it stands for and looked through. A text with no escape is
// exactly its bytes, which holdsPlainly has seen. When in doubt it is true.
func holdsSpelled(raw []byte, redact []string) bool {
	if len(redact) == 0 || bytes.IndexByte(raw, 0x5c) < 0 {
		return false
	}
	// In valid JSON a quote outside a text opens one, and inside it only an unescaped quote ends it.
	var text []byte
	for i := 0; i < len(raw); i++ {
		if raw[i] != '"' {
			continue
		}
		end, escaped := i+1, false
		for end < len(raw) && raw[end] != '"' {
			if raw[end] == '\\' {
				escaped = true
				end++
			}
			end++
		}
		if end >= len(raw) {
			return true
		}
		if escaped {
			var ok bool
			if text, ok = appendText(text[:0], raw[i+1:end]); !ok {
				return true
			}
			for _, form := range redact {
				if bytes.Contains(text, []byte(form)) {
					return true
				}
			}
		}
		i = end
	}
	return false
}

// appendText appends to dst the text that the bytes between a JSON string's quotes stand for,
// every escape undone as the JSON package undoes it: half of a surrogate pair on its own is the
// mark for a broken character. It is false for an escape JSON does not have, or one cut short.
// It builds the text in dst, so reading many strings into one buffer allocates nothing per string.
func appendText(dst, s []byte) ([]byte, bool) {
	hex := func(b []byte) (rune, bool) {
		if len(b) < 4 {
			return 0, false
		}
		var r rune
		for _, c := range b[:4] {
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
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			dst = append(dst, c)
			continue
		}
		if i++; i >= len(s) {
			return dst, false
		}
		switch s[i] {
		case '"', '\\', '/':
			dst = append(dst, s[i])
		case 'b':
			dst = append(dst, '\b')
		case 'f':
			dst = append(dst, '\f')
		case 'n':
			dst = append(dst, '\n')
		case 'r':
			dst = append(dst, '\r')
		case 't':
			dst = append(dst, '\t')
		case 'u':
			r, ok := hex(s[i+1:])
			if !ok {
				return dst, false
			}
			i += 4
			if utf16.IsSurrogate(r) {
				pair := rune(unicode.ReplacementChar)
				if i+2 < len(s) && s[i+1] == '\\' && s[i+2] == 'u' {
					if low, ok := hex(s[i+3:]); ok {
						if pair = utf16.DecodeRune(r, low); pair != unicode.ReplacementChar {
							i += 6
						}
					}
				}
				r = pair
			}
			dst = utf8.AppendRune(dst, r)
		default:
			return dst, false
		}
	}
	return dst, true
}

// rebuilt reads the whole answer into memory as a value, narrows that, and writes it out again.
// The value takes many times the answer's own size while it lives.
func rebuilt(raw []byte, status int, def connector.HTTPDef, redact []string, maxBytes int64) ([]byte, error) {
	answer, err := parsed(raw, status, redact)
	if err != nil {
		return nil, err
	}
	if answer, err = Pick(answer, def.Pick); err != nil {
		return nil, &connector.SourceError{Msg: err.Error()}
	}
	// Written as it is sent, with no character spelled out longer than it is: the size limit counts
	// what the answer holds.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(Keep(answer, def.Fields)); err != nil {
		return nil, err
	}
	out := bytes.TrimRight(buf.Bytes(), "\n")
	if int64(len(out)) > maxBytes {
		return nil, connector.ErrTooLarge
	}
	body := make([]byte, 0, len(resultOpen)+len(out)+len(resultClose))
	body = append(body, resultOpen...)
	body = append(body, out...)
	return append(body, resultClose...), nil
}
