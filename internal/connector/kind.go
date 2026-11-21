package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"time"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Kind is one shape of source: what a query of its sources may say, how it is checked when a
// version is written, and how it runs. sql is registered here; another kind registers itself from
// its own package's init, as a driver does. Nothing outside a kind knows what its sources talk to.
type Kind interface {
	Name() string
	// Owns reports whether a source with this driver name is of this kind.
	Owns(driver string) bool
	// ValidateSource checks a source's driver and config before it is saved.
	// stored is the config the source carries now, nil for a new one: a rule this build does not
	// have may stay on the source that already has it.
	ValidateSource(driver string, cfg, stored json.RawMessage) error
	// ValidateSecret checks a credential typed for a source.
	ValidateSecret(driver string, secret []byte) error
	// SecretRequired is whether a new source of this kind needs a credential.
	SecretRequired() bool
	// ValidateDef refuses a query that carries fields its source's kind does not take.
	ValidateDef(def QueryDef) error
	// Check checks one query of a version being written and returns its row, hashed and bound.
	Check(ctx context.Context, c *Checker, in CheckInput) (store.DropQuery, error)
	// Holds is whether a newly recorded query waits for an admin.
	Holds(q store.DropQuery, src *store.ConnectorSource) bool
	// RestrictedOnly is whether q may only serve a restricted or private drop.
	RestrictedOnly(q store.DropQuery, src *store.ConnectorSource) bool
	// Args turns a request's values into a run's arguments, the visitor's values filled in. A value
	// the query's parameters do not admit is a *ParamError.
	Args(q *store.DropQuery, src *store.ConnectorSource, values url.Values, v Viewer, now time.Time) ([]any, error)
	// Run executes one request and returns the encoded answer: a JSON object without its closing
	// brace's fetchedAt and cachedUntil members, which the caller adds. Run counts the run.
	Run(ctx context.Context, rt *Runtime, req RunRequest) ([]byte, error)
}

// CheckInput is one query of a version being written, and who writes it.
type CheckInput struct {
	Principal  auth.Principal
	Who        Who
	DropID     string
	Visibility string
	Def        QueryDef
	Source     *store.ConnectorSource
}

// kinds is filled from init and only read after, so it takes no lock.
var kinds = map[string]Kind{}

// RegisterKind adds a kind; a name registered twice panics.
func RegisterKind(k Kind) {
	if _, dup := kinds[k.Name()]; dup {
		panic("connector: kind " + k.Name() + " is already registered")
	}
	kinds[k.Name()] = k
}

// LookupKind returns the registered kind named name.
func LookupKind(name string) (Kind, bool) {
	k, ok := kinds[name]
	return k, ok
}

// KindOf is the kind of a stored source.
func KindOf(src *store.ConnectorSource) (Kind, error) {
	k, ok := kinds[src.Kind]
	if !ok {
		return nil, fmt.Errorf("connector: source %s is of kind %q, which this build does not have", src.Name, src.Kind)
	}
	return k, nil
}

// KindForDriver is the kind that owns a driver name, for a source being created.
func KindForDriver(driver string) (Kind, bool) {
	names := make([]string, 0, len(kinds))
	for n := range kinds {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if kinds[n].Owns(driver) {
			return kinds[n], true
		}
	}
	return nil, false
}

// SourceDrivers is every driver name a source may have, sorted: the registered drivers and the
// names other kinds own.
func SourceDrivers() []string {
	out := DriverNames()
	for _, k := range kinds {
		if n, ok := k.(interface{ DriverNames() []string }); ok {
			out = append(out, n.DriverNames()...)
		}
	}
	sort.Strings(out)
	return out
}

func init() { RegisterKind(sqlKind{}) }

// OwnAccessKind is a kind whose queries a visitor may run on their own connection to the source.
type OwnAccessKind interface {
	// OwnAccessAllowed is whether q may run at all on a visitor's own connection: what the source
	// itself forbids, it forbids for everyone.
	OwnAccessAllowed(q *store.DropQuery, src *store.ConnectorSource) bool
}

// OwnAccessAllowed reports whether src's kind lets a visitor run q on their own connection.
func OwnAccessAllowed(q *store.DropQuery, src *store.ConnectorSource) bool {
	k, err := KindOf(src)
	if err != nil {
		return false
	}
	own, ok := k.(OwnAccessKind)
	return ok && own.OwnAccessAllowed(q, src)
}

// NoSignIn is a kind some of whose sources ask nobody to sign in.
type NoSignIn interface {
	// NoSignIn is whether src asks nobody to sign in: its queries run with no credential and are
	// bound to no one.
	NoSignIn(src *store.ConnectorSource) bool
}

// SourceNeedsNoSignIn reports whether src asks nobody to sign in.
func SourceNeedsNoSignIn(src *store.ConnectorSource) bool {
	k, err := KindOf(src)
	if err != nil {
		return false
	}
	n, ok := k.(NoSignIn)
	return ok && n.NoSignIn(src)
}
