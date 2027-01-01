package connector

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Scope is what someone may read on a source: everything its role reads (All), or the schema and
// table entries of their grants (grants addendum 2).
type Scope struct {
	All     bool               `json:"all"`
	Entries []store.ScopeEntry `json:"scope,omitempty"`
}

// Words is the scope as a refusal names it: "everything the role can read" or "marketing.*,
// sales.revenue_by_region".
func (s Scope) Words() string {
	if s.All {
		return "everything the role can read"
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range s.Entries {
		w := e.Schema + ".*"
		if e.Table != "" {
			w = e.Schema + "." + e.Table
		}
		if e.Database != "" {
			w = e.Database + "." + w
		}
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return "nothing"
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// ScopeOfGrants is the union of grants: all if any is, else every entry of each.
func ScopeOfGrants(gs []store.SourceGrant) Scope { return unionScope(gs) }

func unionScope(gs []store.SourceGrant) Scope {
	var s Scope
	for _, g := range gs {
		if g.All {
			return Scope{All: true}
		}
		s.Entries = append(s.Entries, g.Scope...)
	}
	return s
}

// Admit is a scope against a catalog. Direct admits a relation by its own entry or its schema's;
// Through admits a relation only because a view Direct admits reads it, recursively.
type Admit struct {
	Direct, Through func(Relation) bool
}

// AdmitFor builds Admit. All admits every relation directly.
func AdmitFor(s Scope, cat Catalog) Admit {
	if s.All {
		return Admit{Direct: func(Relation) bool { return true }, Through: func(Relation) bool { return false }}
	}
	schemas := map[[2]string]bool{}
	tables := map[Relation]bool{}
	for _, e := range s.Entries {
		if e.Table == "" {
			schemas[[2]string{e.Database, e.Schema}] = true
		} else {
			tables[Relation{Database: e.Database, Schema: e.Schema, Name: e.Table}] = true
		}
	}
	direct := func(r Relation) bool { return tables[r] || schemas[[2]string{r.Database, r.Schema}] }
	deps := map[Relation][]Relation{}
	for _, r := range cat.Relations {
		if r.View {
			deps[r.Relation] = r.DependsOn
		}
	}
	through := map[Relation]bool{}
	var visit func(Relation)
	visit = func(v Relation) {
		for _, d := range deps[v] {
			if direct(d) || through[d] {
				continue
			}
			through[d] = true
			visit(d)
		}
	}
	for v := range deps {
		if direct(v) {
			visit(v)
		}
	}
	return Admit{Direct: direct, Through: func(r Relation) bool { return through[r] }}
}

// Allowed checks a query's planned relations and the relations its text names: outside is what the
// scope does not admit at all, and namedThrough what the text names although the scope admits it
// only through a view, which reads a table the grant gave only behind that view.
func (a Admit) Allowed(rels, named Relations) (outside, namedThrough Relations) {
	for _, r := range rels {
		if !a.Direct(r) && !a.Through(r) {
			outside = append(outside, r)
		}
	}
	for _, n := range named {
		if !a.Direct(n) && a.Through(n) {
			namedThrough = append(namedThrough, n)
		}
	}
	return outside, namedThrough
}

// identPart is one part of a dotted name in SQL text; a quoted part compares exactly, a bare one
// without case, which over-matches where a database folds case and so refuses more, never less.
type identPart struct {
	text   string
	quoted bool
}

// identStart and identChar are the lexer's identifier bytes, and every byte of a multi-byte
// character, which Postgres takes as a letter of an unquoted name.
func identStart(c byte) bool { return isIdentStart(c) || c >= 0x80 }
func identChar(c byte) bool  { return isIdent(c) || c >= 0x80 }

// nameInString reads a Snowflake IDENTIFIER('...') or TABLE('...') argument as a dotted name.
func nameInString(s string) []identPart {
	var parts []identPart
	for _, p := range splitDotted(s) {
		parts = append(parts, identPart{text: p})
	}
	return parts
}

// splitDotted splits a dotted name, a quoted part keeping its dots and losing its quotes.
func splitDotted(s string) []string {
	var parts []string
	var cur strings.Builder
	quoted := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' && quoted && i+1 < len(s) && s[i+1] == '"':
			cur.WriteByte('"')
			i++
		case c == '"':
			quoted = !quoted
		case c == '.' && !quoted:
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(parts, strings.TrimSpace(cur.String()))
}

// UnicodeEscaped reports whether sql spells a name with Postgres's U&"..." escapes, outside strings
// and comments. A deploy refuses it: the escapes hide what the name is from the view rule (G1-G2
// review), and no ordinary query needs them.
func UnicodeEscaped(sql string) bool {
	n := len(sql)
	var prev byte
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '\'' || c == '"':
			i, prev = quotedEnd(sql, i), c
		case c == '-' && i+1 < n && sql[i+1] == '-':
			i = lineEnd(sql, i)
		case c == '/' && i+1 < n && sql[i+1] == '*':
			i = commentEnd(sql, i)
		case c == '$' && !isIdent(prev) && dollarEnd(sql, i) > 0:
			i, prev = dollarEnd(sql, i), '$'
		case (c == 'U' || c == 'u') && !identChar(prev) && i+2 < n && sql[i+1] == '&' && sql[i+2] == '"':
			return true
		default:
			i, prev = i+1, c
		}
	}
	return false
}

// identChains is every dotted name in sql outside strings, comments, dollar quotes and placeholders,
// with the string argument of IDENTIFIER( and TABLE( read as a name, single- or dollar-quoted.
func identChains(sql string) [][]identPart {
	var chains [][]identPart
	var cur []identPart
	afterDot, skipNext := false, false
	flush := func() {
		if len(cur) > 0 {
			chains = append(chains, cur)
		}
		cur, afterDot = nil, false
	}
	add := func(p identPart) {
		if skipNext {
			skipNext = false
			flush()
			return
		}
		if !afterDot {
			flush()
		}
		cur = append(cur, p)
		afterDot = false
	}
	n := len(sql)
	var prev byte
	// nameCall is set after IDENTIFIER( or TABLE(, whose string argument is a name.
	nameCall := false
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '\'':
			j := quotedEnd(sql, i)
			if nameCall {
				flush()
				chains = append(chains, nameInString(sql[i+1:max(i+1, j-1)]))
			}
			flush()
			nameCall = false
			i, prev = j, c
		case c == '"':
			j := quotedEnd(sql, i)
			add(identPart{text: strings.ReplaceAll(sql[i+1:max(i+1, j-1)], `""`, `"`), quoted: true})
			i, prev = j, c
		case c == '-' && i+1 < n && sql[i+1] == '-':
			flush()
			i = lineEnd(sql, i)
		case c == '/' && i+1 < n && sql[i+1] == '*':
			flush()
			i = commentEnd(sql, i)
		case c == '$' && !isIdent(prev) && dollarEnd(sql, i) > 0:
			end := dollarEnd(sql, i)
			if nameCall {
				// A dollar-quoted string is a string on Snowflake too: IDENTIFIER($$db.s.t$$) names it.
				tag := strings.IndexByte(sql[i+1:], '$') + 2
				flush()
				chains = append(chains, nameInString(sql[i+tag:max(i+tag, end-tag)]))
			}
			flush()
			nameCall = false
			i, prev = end, '$'
		case c == ':':
			// A placeholder's name, or the type after a :: cast, is not a relation.
			flush()
			skipNext = true
			i, prev = i+1, c
		case identStart(c):
			j := i
			for j < n && identChar(sql[j]) {
				j++
			}
			add(identPart{text: sql[i:j]})
			i, prev = j, sql[j-1]
		case c == '(':
			last := ""
			if len(cur) > 0 && !cur[len(cur)-1].quoted {
				last = strings.ToLower(cur[len(cur)-1].text)
			}
			flush()
			nameCall = last == "identifier" || last == "table"
			i, prev = i+1, c
		case c == '.' && len(cur) > 0:
			afterDot = true
			i, prev = i+1, c
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i, prev = i+1, c
		default:
			flush()
			skipNext, nameCall = false, false
			i, prev = i+1, c
		}
	}
	flush()
	return chains
}

// partIs compares without case, quoted parts too: a Snowflake account may ignore the case of quoted
// names, and matching more only refuses more.
func partIs(p identPart, s string) bool { return strings.EqualFold(p.text, s) }

// NamedRelations is every catalog relation the text of sql names: a name, schema.name or
// database.schema.name anywhere in a dotted name outside strings and comments. A column or alias
// spelled like a table is named too, which refuses more and never less.
func NamedRelations(sql string, cat Catalog) Relations {
	byName := map[string][]Relation{}
	for _, r := range cat.Relations {
		k := strings.ToLower(r.Name)
		byName[k] = append(byName[k], r.Relation)
	}
	seen := map[Relation]bool{}
	var out Relations
	for _, chain := range identChains(sql) {
		for end := range chain {
			for _, r := range byName[strings.ToLower(chain[end].text)] {
				if seen[r] || !partIs(chain[end], r.Name) || !qualifies(chain, end, r) {
					continue
				}
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

// qualifies reports whether the parts before chain[end] name r's schema and database as far as they
// go: a bare name always does; a part before it that is not r's schema is an alias or another
// relation, as in alias.column.
func qualifies(chain []identPart, end int, r Relation) bool {
	if end == 0 {
		return true
	}
	if !partIs(chain[end-1], r.Schema) {
		return false
	}
	return end == 1 || r.Database == "" || partIs(chain[end-2], r.Database)
}

// NotCoveredError is a query no grant of the deployer covers: what lies outside their scope, what
// they name although their scope admits it only through a view, and their scope.
type NotCoveredError struct {
	Outside, Through Relations
	Scope            Scope
}

func (e *NotCoveredError) Error() string {
	if len(e.Outside) > 0 {
		return "reads " + joinRels(e.Outside) + ", which none of your grants covers; your scope: " + e.Scope.Words()
	}
	return "names " + joinRels(e.Through) + ", which your grants admit only through a view; read it through the view"
}

func covers(s Scope, cat Catalog, rels, named Relations) bool {
	outside, through := AdmitFor(s, cat).Allowed(rels, named)
	return len(outside) == 0 && len(through) == 0
}

func kindRank(k string) int {
	if kind, ok := grantKinds[k]; ok {
		return kind.Rank
	}
	return 1 << 30
}

func admittedCount(s Scope, cat Catalog) int {
	if s.All {
		return len(cat.Relations) + 1
	}
	a := AdmitFor(s, cat)
	n := 0
	for _, r := range cat.Relations {
		if a.Direct(r.Relation) {
			n++
		}
	}
	return n
}

// Bind picks what a query runs under (grants addendum 3), among the grants w matches (every grant,
// for an admin): the grant as names when it is given; else the narrowest single grant that covers it
// (a scoped one before all, then the one admitting fewest relations, then by the kinds' rank);
// else the smallest set of them whose union covers it; else, for an admin, the role.
func Bind(w Who, grants []store.SourceGrant, cat Catalog, rels, named Relations, as string) ([]store.GrantRef, error) {
	if as != "" {
		g, role, err := NamedGrant(w, grants, as)
		if err != nil {
			return nil, err
		}
		if role {
			return []store.GrantRef{{Kind: store.GrantRole}}, nil
		}
		if !covers(unionScope([]store.SourceGrant{g}), cat, rels, named) {
			outside, through := AdmitFor(unionScope([]store.SourceGrant{g}), cat).Allowed(rels, named)
			return nil, &NotCoveredError{Outside: outside, Through: through, Scope: unionScope([]store.SourceGrant{g})}
		}
		return []store.GrantRef{store.RefOf(g)}, nil
	}
	mine := Candidates(w, grants)
	type candidate struct {
		g     store.SourceGrant
		count int
	}
	var singles []candidate
	for _, g := range mine {
		if s := unionScope([]store.SourceGrant{g}); covers(s, cat, rels, named) {
			singles = append(singles, candidate{g, admittedCount(s, cat)})
		}
	}
	if len(singles) > 0 {
		sort.Slice(singles, func(i, j int) bool {
			a, b := singles[i], singles[j]
			if a.g.All != b.g.All {
				return !a.g.All
			}
			if a.count != b.count {
				return a.count < b.count
			}
			if kindRank(a.g.Kind) != kindRank(b.g.Kind) {
				return kindRank(a.g.Kind) < kindRank(b.g.Kind)
			}
			return a.g.Value < b.g.Value
		})
		return []store.GrantRef{store.RefOf(singles[0].g)}, nil
	}
	// No single grant covers: the grants that admit some of what it reads, together.
	var parts []store.SourceGrant
	for _, g := range mine {
		a := AdmitFor(unionScope([]store.SourceGrant{g}), cat)
		helps := false
		for _, r := range rels {
			helps = helps || a.Direct(r) || a.Through(r)
		}
		for _, n := range named {
			helps = helps || a.Direct(n)
		}
		if helps {
			parts = append(parts, g)
		}
	}
	if len(parts) > 1 && covers(unionScope(parts), cat, rels, named) {
		// Drop what the rest cover without: everyone first, then by kind, all grants before scoped.
		sort.Slice(parts, func(i, j int) bool {
			if kindRank(parts[i].Kind) != kindRank(parts[j].Kind) {
				return kindRank(parts[i].Kind) > kindRank(parts[j].Kind)
			}
			return parts[i].All && !parts[j].All
		})
		for i := 0; i < len(parts) && len(parts) > 1; {
			rest := append(append([]store.SourceGrant{}, parts[:i]...), parts[i+1:]...)
			if covers(unionScope(rest), cat, rels, named) {
				parts = rest
				continue
			}
			i++
		}
		refs := make([]store.GrantRef, len(parts))
		for i, g := range parts {
			refs[i] = store.RefOf(g)
		}
		sort.Slice(refs, func(i, j int) bool { return refs[i].Kind+refs[i].Value < refs[j].Kind+refs[j].Value })
		return refs, nil
	}
	if w.Admin {
		return []store.GrantRef{{Kind: store.GrantRole}}, nil
	}
	s, _ := ScopeFor(w, grants)
	outside, through := AdmitFor(s, cat).Allowed(rels, named)
	return nil, &NotCoveredError{Outside: outside, Through: through, Scope: s}
}

// NamedGrant is the grant a query's as: names, for w: the role (for an admin only), or a grant of
// the source of a kind in use that w is in, or any such grant for an admin. Whether it covers the
// query is for the kind to say.
func NamedGrant(w Who, grants []store.SourceGrant, as string) (g store.SourceGrant, role bool, err error) {
	kind, value, _ := strings.Cut(as, ":")
	if kind == store.GrantRole {
		if !w.Admin {
			return g, false, errors.New("as: role is for an admin's deploy only")
		}
		return g, true, nil
	}
	for _, g := range grants {
		if g.Kind != kind || g.Value != value {
			continue
		}
		if !KindUsable(g.Kind) {
			return g, false, fmt.Errorf("as: %s is a grant this server takes no new query under", as)
		}
		if !w.Admin && !w.matches(g) {
			return g, false, fmt.Errorf("as: %s is a grant you are not in", as)
		}
		return g, false, nil
	}
	return g, false, fmt.Errorf("as: %s names no grant on this source", as)
}

// Candidates is the grants w may bind a new query to: those that name them, and for an admin every
// grant of a kind in use. A kind this server does not know, or one that is not active, takes no
// new query.
func Candidates(w Who, grants []store.SourceGrant) []store.SourceGrant {
	var mine []store.SourceGrant
	for _, g := range grants {
		if (w.Admin && KindUsable(g.Kind)) || w.matches(g) {
			mine = append(mine, g)
		}
	}
	return mine
}

// GrantRank orders the kinds of grantee when two grants cover a query alike: the lower rank wins.
func GrantRank(kind string) int { return kindRank(kind) }

// ForAnyDrop is the grants a public drop may bind to: those not kept to restricted and private drops.
func ForAnyDrop(grants []store.SourceGrant) []store.SourceGrant {
	out := make([]store.SourceGrant, 0, len(grants))
	for _, g := range grants {
		if g.Visibility != store.GrantVisibilityRestricted {
			out = append(out, g)
		}
	}
	return out
}

// boundGrants is the grants of a binding found on the source; the role is none.
func boundGrants(bound []store.GrantRef, grants []store.SourceGrant) []store.SourceGrant {
	var out []store.SourceGrant
	for _, b := range bound {
		for _, g := range grants {
			if b.Names(g) {
				out = append(out, g)
			}
		}
	}
	return out
}

// Holds reports whether a query bound to bound waits for an admin: the policy of any of its grants
// holds new queries (extend.go). A query bound to the role, an admin's, does not.
func Holds(bound []store.GrantRef, grants []store.SourceGrant) bool {
	for _, g := range boundGrants(bound, grants) {
		if holds(g.Policy) {
			return true
		}
	}
	return false
}

// RestrictedBound is the grants of a binding kept to restricted and private drops.
func RestrictedBound(bound []store.GrantRef, grants []store.SourceGrant) []store.GrantRef {
	var out []store.GrantRef
	for _, g := range boundGrants(bound, grants) {
		if g.Visibility == store.GrantVisibilityRestricted {
			out = append(out, store.RefOf(g))
		}
	}
	return out
}

// RefsWords is a binding as words name it: kind:value, several joined with " + ".
func RefsWords(refs []store.GrantRef) string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.Kind
		if r.Value != "" {
			out[i] += ":" + r.Value
		}
	}
	return strings.Join(out, " + ")
}

// BoundGrantsExist reports whether every grant of a binding is still on the source (the role always
// is), which decides a query whose grant was removed without a catalog.
func BoundGrantsExist(bound []store.GrantRef, grants []store.SourceGrant) bool {
	for _, b := range bound {
		if b.Kind == store.GrantRole {
			continue
		}
		found := false
		for _, g := range grants {
			if b.Names(g) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Covers reports whether a query bound to bound may still run under today's grants: the role always
// may; otherwise every bound grant must still exist and their union cover what it reads and names.
func Covers(bound []store.GrantRef, grants []store.SourceGrant, cat Catalog, rels, named Relations) bool {
	outside, through, gone := Uncovered(bound, grants, cat, rels, named)
	return !gone && len(outside) == 0 && len(through) == 0
}

// Uncovered is what a binding does not cover: the relations read outside its grants' scope, and the
// relations named that its grants admit only through a view. gone is a binding with a grant no
// longer on the source, or no binding at all; the role covers everything.
func Uncovered(bound []store.GrantRef, grants []store.SourceGrant, cat Catalog, rels, named Relations) (outside, through Relations, gone bool) {
	if len(bound) == 0 {
		return nil, nil, true
	}
	var gs []store.SourceGrant
	for _, b := range bound {
		if b.Kind == store.GrantRole {
			return nil, nil, false
		}
		found := false
		for _, g := range grants {
			if b.Names(g) {
				gs = append(gs, g)
				found = true
				break
			}
		}
		if !found {
			return nil, nil, true
		}
	}
	outside, through = AdmitFor(unionScope(gs), cat).Allowed(rels, named)
	return outside, through, false
}
