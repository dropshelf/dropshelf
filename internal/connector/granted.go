package connector

import (
	"context"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Granted is a kind whose sources take grants: who may use one, and what each may read.
type Granted interface {
	// ValidateScope checks what one grant admits, as the kind reads All and Scope. Its error is a
	// sentence for the admin.
	ValidateScope(g store.SourceGrant) error
	// Recheck decides each query a source serves under grants, today's or proposed ones.
	Recheck(ctx context.Context, rt *Runtime, src *store.ConnectorSource, grants []store.SourceGrant, qs []store.ServedQuery) Rechecked
}

// Rechecked is a re-check's verdicts. Stale is when the kind last read what it decided from, when
// it could not read it afresh.
type Rechecked struct {
	Verdicts []Verdict
	Stale    *time.Time
}

// Verdict is one served query under a set of grants. Unchecked is a query the kind could not
// decide just now, which stays closed and is tried again. Reason says why it is not OK, for the
// drop's managers and admins.
type Verdict struct {
	Query         store.ServedQuery
	OK, Unchecked bool
	Reason        string
}

// UncheckedPrefix begins the reason of a query blocked because it could not be checked.
const UncheckedPrefix = "could not be checked"

// GrantedOf is src's kind as one that takes grants; ok is false for a kind that takes none, and
// for a kind this build does not have.
func GrantedOf(src *store.ConnectorSource) (Granted, bool) {
	k, err := KindOf(src)
	if err != nil {
		return nil, false
	}
	g, ok := k.(Granted)
	return g, ok
}

// TakesGrants reports whether src's kind takes grants.
func TakesGrants(src *store.ConnectorSource) bool {
	_, ok := GrantedOf(src)
	return ok
}
