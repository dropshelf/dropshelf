package deploy

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxNoteRunes is the longest note a version may carry.
const MaxNoteRunes = 200

// CheckNote trims a version's note and refuses one that is longer than MaxNoteRunes characters, is
// not valid UTF-8, or holds a control character or a line or paragraph separator (design 2026-11-11
// section 6.10). An empty note is no note.
func CheckNote(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		return "", invalid("a version's note is not valid UTF-8")
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return "", invalid("a version's note is one line of text, without control characters")
		}
	}
	if n := utf8.RuneCountInString(s); n > MaxNoteRunes {
		return "", invalid("a version's note is at most %d characters, got %d", MaxNoteRunes, n)
	}
	return s, nil
}
