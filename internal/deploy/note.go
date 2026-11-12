package deploy

import (
	"strings"
	"unicode/utf8"
)

// MaxNoteRunes is the longest note a version may carry.
const MaxNoteRunes = 200

// CheckNote trims a version's note and refuses one that is longer than MaxNoteRunes characters or
// spans more than one line (design 2026-11-11 section 6.10). An empty note is no note.
func CheckNote(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "\r\n") {
		return "", invalid("a version's note is one line")
	}
	if n := utf8.RuneCountInString(s); n > MaxNoteRunes {
		return "", invalid("a version's note is at most %d characters, got %d", MaxNoteRunes, n)
	}
	return s, nil
}
