package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/dropshelf/dropshelf/internal/store"
)

// The parameters the server fills from the signed-in visitor are the registered viewer parameters
// (extend.go). A queries file never declares them and a request never passes them (design section
// 8.1).

// scan is one left-to-right pass over a statement: the placeholders it names, in order, the
// functions it calls, and the text with each placeholder cut out. It understands single-quoted
// strings, quoted identifiers, -- and /* */ comments, Postgres $tag$ quoting and :: casts, and treats
// a colon right after an identifier, a quoted identifier, ] or ) as Snowflake's path syntax or a
// slice (design section 8.2).
type scan struct {
	parts  []string // text between placeholders; len(parts) == len(names)+1
	names  []string
	called []string // lowercased function names, quotes removed
}

func isIdentStart(c byte) bool { return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') }
func isIdent(c byte) bool      { return isIdentStart(c) || ('0' <= c && c <= '9') || c == '$' }

func scanSQL(sql string) scan {
	var s scan
	var cur strings.Builder
	n := len(sql)
	// lastIdent is the identifier just passed and whether only spaces followed it, for function
	// detection; prevSig is the last character outside spaces that decides whether a colon opens a
	// placeholder.
	lastIdent := ""
	var prev byte
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '\'' || c == '"':
			j := quotedEnd(sql, i)
			cur.WriteString(sql[i:j])
			if c == '"' {
				lastIdent = strings.ToLower(strings.ReplaceAll(sql[i+1:max(i+1, j-1)], `""`, `"`))
			} else {
				lastIdent = ""
			}
			i, prev = j, c
		case c == '-' && i+1 < n && sql[i+1] == '-':
			j := lineEnd(sql, i)
			cur.WriteString(sql[i:j])
			i = j
		case c == '/' && i+1 < n && sql[i+1] == '*':
			j := commentEnd(sql, i)
			cur.WriteString(sql[i:j])
			i = j
		case c == '$' && !isIdent(prev) && dollarEnd(sql, i) > 0:
			j := dollarEnd(sql, i)
			cur.WriteString(sql[i:j])
			i, prev, lastIdent = j, '$', ""
		case c == ':' && i+1 < n && sql[i+1] == ':':
			cur.WriteString("::")
			i, prev, lastIdent = i+2, ':', ""
		case c == ':' && i+1 < n && isIdentStart(sql[i+1]) && !isIdent(prev) && prev != '"' && prev != ']' && prev != ')' && prev != ':' && prev != '[':
			j := i + 1
			for j < n && isIdent(sql[j]) && sql[j] != '$' {
				j++
			}
			s.parts = append(s.parts, cur.String())
			cur.Reset()
			s.names = append(s.names, sql[i+1:j])
			i, prev, lastIdent = j, 'x', ""
		case isIdentStart(c):
			j := i
			for j < n && isIdent(sql[j]) {
				j++
			}
			cur.WriteString(sql[i:j])
			lastIdent = strings.ToLower(sql[i:j])
			i, prev = j, sql[j-1]
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			// A space ends "right after": col :from is a placeholder. The identifier before it still
			// counts for a call, so name (x) is a call of name.
			cur.WriteByte(c)
			i, prev = i+1, c
		case c == '(':
			if lastIdent != "" {
				s.called = append(s.called, lastIdent)
			}
			cur.WriteByte(c)
			i, prev, lastIdent = i+1, c, ""
		default:
			cur.WriteByte(c)
			i, prev, lastIdent = i+1, c, ""
		}
	}
	s.parts = append(s.parts, cur.String())
	return s
}

// assemble writes the statement back with the driver's placeholders, and the bind order.
func (s scan) assemble(style BindStyle) (string, []string) {
	var b strings.Builder
	var binds []string
	index := map[string]int{}
	for i, name := range s.names {
		b.WriteString(s.parts[i])
		switch style {
		case BindNumbered:
			n, ok := index[name]
			if !ok {
				binds = append(binds, name)
				n = len(binds)
				index[name] = n
			}
			b.WriteString("$" + strconv.Itoa(n))
		default:
			binds = append(binds, name)
			b.WriteString("?")
		}
	}
	b.WriteString(s.parts[len(s.parts)-1])
	return b.String(), binds
}

func (s scan) viewerParams() []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range s.names {
		if isViewerParam(n) && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// Prepare turns a declared query into one the driver binds: every placeholder declared or a viewer
// parameter, no denied function called. A declared parameter the SQL never uses is a warning.
func Prepare(def QueryDef, style BindStyle, denied []DenyRule) (Prepared, []string, error) {
	s := scanSQL(def.SQL)
	declared := map[string]bool{}
	for _, p := range def.Params {
		declared[p.Name] = true
	}
	used := map[string]bool{}
	for _, n := range s.names {
		if !declared[n] && !isViewerParam(n) {
			return Prepared{}, nil, fmt.Errorf("query %s uses :%s, which is neither declared under params nor a viewer parameter", def.Name, n)
		}
		used[n] = true
	}
	for _, f := range s.called {
		for _, r := range denied {
			if r.Matches(f) {
				return Prepared{}, nil, fmt.Errorf("query %s calls %s, which reads data outside what dropshelf can check and is not allowed", def.Name, f)
			}
		}
	}
	var warnings []string
	for _, p := range def.Params {
		if !used[p.Name] {
			warnings = append(warnings, fmt.Sprintf("query %s declares %s but never uses it", def.Name, p.Name))
		}
	}
	sql, binds := s.assemble(style)
	return Prepared{SQL: sql, Binds: binds, Params: canonicalParams(def.Params), ViewerParams: s.viewerParams()}, warnings, nil
}

// PreparedFrom rebuilds a stored query's driver text from the author's SQL and its stored params. It
// was checked at deploy, so no function is checked again.
func PreparedFrom(q *store.DropQuery, style BindStyle) (Prepared, error) {
	var params []Param
	if len(q.Params) > 0 {
		if err := json.Unmarshal(q.Params, &params); err != nil {
			return Prepared{}, fmt.Errorf("connector: query %s params: %w", q.Name, err)
		}
	}
	p, _, err := Prepare(QueryDef{Name: q.Name, SQL: q.SQL, Params: params}, style, nil)
	return p, err
}

// canonicalParams sorts by name and drops empty slices, so equal declarations hash alike.
func canonicalParams(ps []Param) []Param {
	if len(ps) == 0 {
		return nil
	}
	out := make([]Param, len(ps))
	copy(out, ps)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Hash keys a query's approval: the source, the driver text, which parameter fills each placeholder
// in order, and the declared parameters (design sections 8.5 and 8.6). The order of the bindings is
// in it because the driver text alone cannot tell :viewer_email in one place from :email there.
func Hash(sourceID string, p Prepared) string {
	params, _ := json.Marshal(canonicalParams(p.Params))
	binds, _ := json.Marshal(p.Binds)
	h := sha256.New()
	h.Write([]byte(sourceID))
	h.Write([]byte{0})
	h.Write([]byte(p.SQL))
	h.Write([]byte{0})
	h.Write(binds)
	h.Write([]byte{0})
	h.Write(params)
	return hex.EncodeToString(h.Sum(nil))
}

// DeniedRelations is the relations a driver's rules refuse, compared lowercased on database.schema.name
// and on schema.name, so a rule that names no database holds in every database.
func DeniedRelations(rels Relations, rules []DenyRule) Relations {
	var out Relations
	for _, r := range rels {
		full := strings.ToLower(r.String())
		short := strings.ToLower(r.Schema + "." + r.Name)
		for _, rule := range rules {
			if rule.Matches(full) || rule.Matches(short) {
				out = append(out, r)
				break
			}
		}
	}
	return out
}
