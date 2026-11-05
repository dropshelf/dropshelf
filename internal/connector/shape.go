package connector

import "strings"

// ReadOnlyShape is ErrNotReadOnly unless sql is one statement that starts with SELECT or WITH, after
// comments and opening parentheses (design section 8.4). Drivers call it before they plan a query: a
// second statement must never reach a database, and some protocols would run it. It is the shape
// only; the plan, the transaction and the role decide the rest.
func ReadOnlyShape(sql string) error {
	code := strings.TrimSpace(codeOnly(sql))
	for strings.HasSuffix(code, ";") {
		code = strings.TrimSpace(strings.TrimSuffix(code, ";"))
	}
	if code == "" || strings.Contains(code, ";") {
		return ErrNotReadOnly
	}
	// A data-modifying CTE, WITH x AS (DELETE ...), starts with SELECT's sibling WITH. Its write is
	// refused here as well as by the plan, because planning it can fail on the role's privileges
	// first and name a permission rather than the write.
	for i := strings.IndexByte(code, '('); i >= 0; {
		rest := strings.TrimLeft(code[i+1:], " \t\r\n")
		end := 0
		for end < len(rest) && isIdent(rest[end]) {
			end++
		}
		switch strings.ToLower(rest[:end]) {
		case "insert", "update", "delete", "merge":
			return ErrNotReadOnly
		}
		next := strings.IndexByte(code[i+1:], '(')
		if next < 0 {
			break
		}
		i += 1 + next
	}
	code = strings.TrimLeft(code, "( \t\r\n")
	end := 0
	for end < len(code) && isIdent(code[end]) {
		end++
	}
	switch strings.ToLower(code[:end]) {
	case "select", "with":
		return nil
	}
	return ErrNotReadOnly
}

// codeOnly is sql with comments removed and every string, quoted identifier and dollar-quoted body
// replaced by a single x, so what is left is the statement's own punctuation and words.
func codeOnly(sql string) string {
	var b strings.Builder
	n := len(sql)
	var prev byte
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '\'' || c == '"':
			b.WriteByte('x')
			i, prev = quotedEnd(sql, i), 'x'
		case c == '-' && i+1 < n && sql[i+1] == '-':
			b.WriteByte(' ')
			i = lineEnd(sql, i)
		case c == '/' && i+1 < n && sql[i+1] == '*':
			b.WriteByte(' ')
			i = commentEnd(sql, i)
		case c == '$' && !isIdent(prev) && dollarEnd(sql, i) > 0:
			b.WriteByte('x')
			i, prev = dollarEnd(sql, i), 'x'
		default:
			b.WriteByte(c)
			i, prev = i+1, c
		}
	}
	return b.String()
}
