package connector

import "strings"

// The token rules scanSQL and codeOnly share, so the two can never disagree about where a string or
// a comment ends. A scanner that ends a string earlier or later than the database does lets text
// hide from it, which is what the denylist and the single-statement check depend on not happening.

// quotedEnd is the index just past the string or quoted identifier that opens at sql[i] (' or ").
// Doubling the quote escapes it; in a Postgres escape string, E'...', a backslash escapes the next
// character too. Drivers turn standard_conforming_strings on, so a plain '...' has no backslash
// escapes. An unterminated string runs to the end.
func quotedEnd(sql string, i int) int {
	q := sql[i]
	escapes := q == '\'' && i > 0 && (sql[i-1] == 'e' || sql[i-1] == 'E') && (i < 2 || !isIdent(sql[i-2]))
	n := len(sql)
	for j := i + 1; j < n; j++ {
		switch {
		case escapes && sql[j] == '\\':
			j++
		case sql[j] == q:
			if j+1 < n && sql[j+1] == q {
				j++
				continue
			}
			return j + 1
		}
	}
	return n
}

// commentEnd is the index just past the block comment that opens at sql[i], counting nested
// /* */ pairs the way Postgres does. An unterminated comment runs to the end.
func commentEnd(sql string, i int) int {
	depth := 0
	n := len(sql)
	for j := i; j < n-1; j++ {
		switch {
		case sql[j] == '/' && sql[j+1] == '*':
			depth++
			j++
		case sql[j] == '*' && sql[j+1] == '/':
			depth--
			j++
			if depth == 0 {
				return j + 1
			}
		}
	}
	return n
}

// lineEnd is the index of the newline that ends the -- comment at sql[i], or the end.
func lineEnd(sql string, i int) int {
	if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(sql)
}

// dollarEnd is the index just past the $tag$ string that opens at sql[i], or 0 when sql[i] does not
// open one. A tag follows identifier rules: it cannot start with a digit.
func dollarEnd(sql string, i int) int {
	tag := dollarTag(sql[i:])
	if tag == "" {
		return 0
	}
	if j := strings.Index(sql[i+len(tag):], tag); j >= 0 {
		return i + len(tag) + j + len(tag)
	}
	return len(sql)
}

// dollarTag is the $tag$ (or $$) that opens a dollar-quoted string at the start of s, or "".
func dollarTag(s string) string {
	if len(s) < 2 || s[0] != '$' {
		return ""
	}
	if s[1] == '$' {
		return "$$"
	}
	if !isIdentStart(s[1]) {
		return ""
	}
	for j := 2; j < len(s); j++ {
		if s[j] == '$' {
			return s[:j+1]
		}
		if !isIdentStart(s[j]) && (s[j] < '0' || s[j] > '9') {
			return ""
		}
	}
	return ""
}
