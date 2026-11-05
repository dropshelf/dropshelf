package connector

import (
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Who is a person as grants see them: their email, the groups their last sign-in recorded (none
// unless the sign-in reads them), and whether they are an admin. It comes from a principal or from
// a user row.
type Who struct {
	Email  string
	Groups []string
	Admin  bool
}

// WhoOf is the caller of a request, with their stored groups.
func WhoOf(p auth.Principal, groups []string) Who {
	return Who{Email: p.Email, Groups: groups, Admin: p.Admin}
}

// matches reports whether g names w, as g's kind decides. A kind no package registered, or one that
// is not active, names nobody.
func (w Who) matches(g store.SourceGrant) bool {
	return KindUsable(g.Kind) && grantKinds[g.Kind].Match(w, g.Value)
}

// ScopeFor is w's scope on a source with these grants, for writing and trying SQL (grants addendum
// 2): the union of the grants that match them, all if any of those is all. An admin's scope is all.
// ok is false when no grant matches, which means w may not use the source.
func ScopeFor(w Who, grants []store.SourceGrant) (Scope, bool) {
	if w.Admin {
		return Scope{All: true}, true
	}
	var s Scope
	ok := false
	for _, g := range grants {
		if !w.matches(g) {
			continue
		}
		ok = true
		if g.All {
			return Scope{All: true}, true
		}
		s.Entries = append(s.Entries, g.Scope...)
	}
	return s, ok
}

// MatchingGrants is the grants that name w, which carry the rules a query of theirs runs under.
func MatchingGrants(w Who, grants []store.SourceGrant) []store.SourceGrant {
	out := []store.SourceGrant{}
	for _, g := range grants {
		if w.matches(g) {
			out = append(out, g)
		}
	}
	return out
}

// MayUse is whether w may use src at all: an admin, or someone a grant names.
func MayUse(w Who, src *store.ConnectorSource) bool {
	_, ok := ScopeFor(w, src.Grants)
	return ok
}
