package httpkind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// The kind's side of grants. A grant on a source that calls an API admits every GET path, or a
// list of methods and path patterns. A call is covered by one grant and bound to it.

// ValidateScope holds a grant to every GET path or a list of methods and paths.
func (kind) ValidateScope(g store.SourceGrant) error {
	key := g.Kind + ":" + g.Value
	switch {
	case g.All && len(g.Scope) > 0:
		return fmt.Errorf("%s may call every GET path or a list of paths, not both.", key) //nolint:staticcheck // shown to the admin as is
	case !g.All && len(g.Scope) == 0:
		return fmt.Errorf("Choose what %s may call: every GET path, or methods and paths.", key) //nolint:staticcheck // shown to the admin as is
	}
	seen := map[string]bool{}
	for _, e := range g.Scope {
		if e.Schema != "" || e.Table != "" || e.Database != "" {
			return errors.New("A grant on this source names a method and a path, not a schema or a table.") //nolint:staticcheck // shown to the admin as is
		}
		if e.Method != connector.MethodGet && e.Method != connector.MethodPost {
			return fmt.Errorf("The method is GET or POST, not %q.", e.Method) //nolint:staticcheck // shown to the admin as is
		}
		if _, err := ParsePattern(e.Path); err != nil {
			return fmt.Errorf("The path %s cannot be used: %v.", e.Path, err) //nolint:staticcheck // shown to the admin as is
		}
		if k := e.Method + " " + e.Path; seen[k] {
			return fmt.Errorf("%s is listed twice.", k) //nolint:staticcheck // shown to the admin as is
		} else {
			seen[k] = true
		}
	}
	return nil
}

// covering is how well a grant covers a call: ok when it does, and how many literal segments the
// pattern that does it has. A grant for every GET path covers any GET, with none.
func covering(g store.SourceGrant, method string, path CallPath) (literals int, ok bool) {
	if g.All {
		return 0, method == connector.MethodGet
	}
	best := -1
	for _, e := range g.Scope {
		if e.Method != method {
			continue
		}
		p, err := ParsePattern(e.Path)
		if err != nil || !p.Covers(path) {
			continue
		}
		best = max(best, p.Literals())
	}
	return best, best >= 0
}

// NotCovered is a call no grant of its publisher covers, with what their grants do cover.
type NotCovered struct {
	Method, Path string
	// All is a grant of theirs for every GET path; Scope is the paths their other grants list.
	All   bool
	Scope []store.ScopeEntry
}

func (e *NotCovered) Error() string { return e.On("") }

// On is the refusal with the source named: "... which your grants on source gitlab do not cover".
func (e *NotCovered) On(source string) string {
	on := ""
	if source != "" {
		on = " on source " + source
	}
	call := "calls " + e.Method + " " + e.Path
	var have []string
	if e.All {
		have = append(have, "every GET path")
	}
	for _, s := range e.Scope {
		have = append(have, s.Method+" "+s.Path)
	}
	if len(have) == 0 {
		return call + ", and you hold no grant" + on + " that covers a path"
	}
	return call + ", which your grants" + on + " do not cover; they cover " + strings.Join(have, ", ")
}

// Bind picks the one grant a call runs under, among those w may bind: the grant as: names when it
// is given; else the one that covers the call most exactly (a list of paths before every GET
// path, then the pattern with the most literal segments, then the kinds' rank, then the value);
// else, for an admin's GET, the role. A POST is never bound to the role or to every GET path: it
// runs where a grant lists its path.
func Bind(w connector.Who, grants []store.SourceGrant, method string, path CallPath, as string) ([]store.GrantRef, error) {
	if as != "" {
		g, role, err := connector.NamedGrant(w, grants, as)
		if err != nil {
			return nil, err
		}
		if role {
			if method != connector.MethodGet {
				return nil, errors.New("as: role is for a GET; a POST runs under a grant that lists its path")
			}
			return []store.GrantRef{{Kind: store.GrantRole}}, nil
		}
		if _, ok := covering(g, method, path); !ok {
			return nil, &NotCovered{Method: method, Path: path.String(), All: g.All, Scope: g.Scope}
		}
		return []store.GrantRef{store.RefOf(g)}, nil
	}
	mine := connector.Candidates(w, grants)
	type candidate struct {
		g        store.SourceGrant
		literals int
	}
	var covers []candidate
	for _, g := range mine {
		if n, ok := covering(g, method, path); ok {
			covers = append(covers, candidate{g, n})
		}
	}
	if len(covers) > 0 {
		sort.SliceStable(covers, func(i, j int) bool {
			a, b := covers[i], covers[j]
			if a.g.All != b.g.All {
				return !a.g.All
			}
			if a.literals != b.literals {
				return a.literals > b.literals
			}
			if ra, rb := connector.GrantRank(a.g.Kind), connector.GrantRank(b.g.Kind); ra != rb {
				return ra < rb
			}
			return a.g.Value < b.g.Value
		})
		return []store.GrantRef{store.RefOf(covers[0].g)}, nil
	}
	if w.Admin && method == connector.MethodGet {
		return []store.GrantRef{{Kind: store.GrantRole}}, nil
	}
	nc := &NotCovered{Method: method, Path: path.String()}
	// What they hold by name: an admin is told of the grants that name them, not of every grant.
	for _, g := range connector.MatchingGrants(w, grants) {
		if g.All {
			nc.All = true
		}
		nc.Scope = append(nc.Scope, g.Scope...)
	}
	return nil, nc
}

// Recheck decides each call a source serves under grants: it stays when the grant it was bound to
// is still there and still covers its method and path. Nothing is fetched to decide it, so a call
// is never left unchecked. A call recorded with no binding gets no verdict; one whose request
// cannot be read is closed.
func (kind) Recheck(_ context.Context, _ *connector.Runtime, _ *store.ConnectorSource, grants []store.SourceGrant, qs []store.ServedQuery) connector.Rechecked {
	out := connector.Rechecked{Verdicts: make([]connector.Verdict, 0, len(qs))}
	for _, q := range qs {
		if len(q.BoundTo) == 0 {
			continue
		}
		v := connector.Verdict{Query: q}
		v.OK, v.Reason = admitted(q.BoundTo, q.Request, grants)
		out.Verdicts = append(out.Verdicts, v)
	}
	return out
}

// StillCovers is whether the grant a call is bound to admits it on the source as it stands. A
// call's path is matched against patterns the source holds, so this asks the API nothing and is
// read on every serve: a narrowed or removed grant stops its calls before any re-check has run.
func (kind) StillCovers(q *store.DropQuery, src *store.ConnectorSource) bool {
	if len(q.BoundTo) == 0 {
		return true
	}
	ok, _ := admitted(q.BoundTo, q.Request, src.Grants)
	return ok
}

// admitted is whether the grants a call is bound to, as they are in grants, admit its request, and
// otherwise why not, in the words a blocked call carries.
func admitted(bound []store.GrantRef, request json.RawMessage, grants []store.SourceGrant) (bool, string) {
	words := "runs under " + connector.RefsWords(bound)
	var def connector.HTTPDef
	path, perr := CallPath{}, error(nil)
	if err := json.Unmarshal(request, &def); err != nil {
		perr = err
	} else {
		path, perr = ParseCallPath(def.Path)
	}
	switch {
	case perr != nil:
		return false, "its request cannot be read by this server"
	case !connector.BoundGrantsExist(bound, grants):
		return false, words + ", which was removed"
	}
	ok := true
	for _, b := range bound {
		if b.Kind == store.GrantRole {
			// The source's own credential, an admin's GET: never a POST. A failure found for
			// another ref of the binding stands.
			if def.Method != connector.MethodGet {
				ok = false
			}
			continue
		}
		for _, g := range grants {
			if !b.Names(g) {
				continue
			}
			if _, covers := covering(g, def.Method, path); !covers {
				ok = false
			}
		}
	}
	if !ok {
		return false, words + ", which no longer covers " + def.Method + " " + def.Path
	}
	return true, ""
}
