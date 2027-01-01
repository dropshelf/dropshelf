package connector

import (
	"context"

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
	var s Scope
	ok, all := w.Admin, w.Admin
	for _, g := range grants {
		// An admin may bind any grant, so theirs is every grant's.
		if !w.Admin && !w.matches(g) {
			continue
		}
		ok = true
		all = all || g.All
		s.Entries = append(s.Entries, g.Scope...)
	}
	if !all {
		return s, ok
	}
	// Everything admits every table of a database and every GET of an API, so only what names
	// another method is still worth saying beside it.
	var beyond []store.ScopeEntry
	for _, e := range s.Entries {
		if e.Method != "" && e.Method != MethodGet {
			beyond = append(beyond, e)
		}
	}
	return Scope{All: true, Entries: beyond}, true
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

// Call is one run of a drop's call for one visitor. VisitorID is "" for a visitor who is not
// signed in.
type Call struct {
	DropID    string
	Source    *store.ConnectorSource
	Query     *store.DropQuery
	VisitorID string
}

// RunAs is whose connection serves a call, and the word the answer's access field carries. Member
// is "" when the call runs on nobody's connection.
type RunAs struct {
	Member string
	Access string
}

// AccessResolver answers whose connection serves one call. It reads through st, the store it is
// given.
type AccessResolver func(ctx context.Context, st store.Store, c Call) (RunAs, error)

var accessResolver AccessResolver = OwnAccess

// RegisterAccess replaces the access resolver. It is called from init, before any request; nil
// restores OwnAccess. A resolver may run a call on another member's connection; the built-in one
// runs it on the visitor's own.
func RegisterAccess(r AccessResolver) {
	if r == nil {
		r = OwnAccess
	}
	accessResolver = r
}

// ResolveAccess answers whose connection serves c, as the registered resolver decides. Every call
// a drop makes on a source that signs members in asks here.
func ResolveAccess(ctx context.Context, st store.Store, c Call) (RunAs, error) {
	return accessResolver(ctx, st, c)
}

// OwnAccess is the built-in resolver: a call runs on the visitor's own connection, and on a server
// that asks nobody to sign in with no credential at all.
func OwnAccess(_ context.Context, _ store.Store, c Call) (RunAs, error) {
	if SourceNeedsNoSignIn(c.Source) {
		return RunAs{Access: "none"}, nil
	}
	return RunAs{Member: c.VisitorID, Access: "viewer"}, nil
}
