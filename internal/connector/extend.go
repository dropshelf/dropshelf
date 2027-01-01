package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// The connector's extension points: the kinds of grantee a grant may name, the policies a grant may
// carry, and the parameters filled from the visitor. Each is a registry that this package fills with
// its own entries in init; a package that adds one registers it from its own init, before any request.

// GrantKind is one kind of grantee a source's grant may name.
type GrantKind struct {
	Name string
	// Form is how a query's as: names a grant of this kind, such as email:<address> or everyone.
	Form string
	// Describe names the grantee in an error, such as "a person (email)".
	Describe string
	// Rank orders the kinds when a query binds: of two grants that cover a query equally, the lower
	// rank wins.
	Rank int
	// HasValue is whether a grant of this kind names someone.
	HasValue bool
	// Canonical returns the value as grants store it, or an error that says what is wrong with it.
	Canonical func(value string) (string, error)
	// Match reports whether a grant of this kind with this value names w.
	Match func(w Who, value string) bool
	// Active reports whether the kind is in use. An inactive kind's grants name nobody and take no
	// new query, and no new grant of it is accepted; grants already saved keep their queries, which
	// are bound by grant id. Nil means always active.
	Active func() bool
}

// Policy is one rule a grant carries for the queries that run under it.
type Policy struct {
	Name string
	// Describe says what the policy does, for the agent tools and errors.
	Describe string
	// Holds is whether a new query under a grant with this policy waits for an admin rather than
	// serving at once.
	Holds bool
	// OnHold runs inside the deploy's transaction for each query that starts to wait under the
	// policy. It may be nil.
	OnHold func(ctx context.Context, tx store.Store, h Held) error
}

// Held is a query that starts to wait under a policy that holds.
type Held struct {
	DropID     string
	DeployerID string
	Source     store.ConnectorSource
	Query      store.DropQuery
	Now        time.Time
}

// ViewerParam is a parameter filled from the signed-in visitor rather than declared by a queries file.
type ViewerParam struct {
	Name string
	// List is whether the value is a list of strings. A list binds as a text array on a numbered
	// driver (Postgres, = ANY(:name)) and as a JSON array string on a positional one (Snowflake,
	// PARSE_JSON(:name)).
	List bool
	// Value is the visitor's value: a string, or a []string for a list.
	Value func(v Viewer) any
	// Active is whether a new deploy may use the parameter; nil is always. A query already deployed
	// with it keeps its value while serving, as a binding to an inactive grant kind keeps running.
	Active func() bool
}

// Viewer is the visitor a query runs for. User is their row, nil for a visitor without one.
type Viewer struct {
	UserID string
	Email  string
	User   *store.User
}

var (
	grantKinds   = map[string]GrantKind{}
	policies     = map[string]Policy{}
	viewerParams = map[string]ViewerParam{}
)

// RegisterGrantKind adds a kind of grantee. The registries are filled from init and only read after,
// so they take no lock; a name registered twice panics.
func RegisterGrantKind(k GrantKind) {
	if _, dup := grantKinds[k.Name]; dup {
		panic("connector: grant kind " + k.Name + " is already registered")
	}
	if k.HasValue && k.Canonical == nil {
		panic("connector: grant kind " + k.Name + " names someone but has no Canonical")
	}
	grantKinds[k.Name] = k
}

// RegisterPolicy adds a grant policy; a name registered twice panics.
func RegisterPolicy(p Policy) {
	if _, dup := policies[p.Name]; dup {
		panic("connector: policy " + p.Name + " is already registered")
	}
	policies[p.Name] = p
}

// RegisterViewerParam adds a parameter filled from the visitor. Its name starts with viewer_; a name
// registered twice panics.
func RegisterViewerParam(p ViewerParam) {
	if !isViewerParam(p.Name) {
		panic("connector: visitor parameter " + p.Name + " does not start with viewer_")
	}
	if _, dup := viewerParams[p.Name]; dup {
		panic("connector: visitor parameter " + p.Name + " is already registered")
	}
	viewerParams[p.Name] = p
}

// KindUsable reports whether a grant kind is registered and active.
func KindUsable(kind string) bool {
	k, ok := grantKinds[kind]
	return ok && (k.Active == nil || k.Active())
}

// LookupGrantKind returns the registered kind named name.
func LookupGrantKind(name string) (GrantKind, bool) {
	k, ok := grantKinds[name]
	return k, ok
}

// LookupPolicy returns the registered policy named name.
func LookupPolicy(name string) (Policy, bool) {
	p, ok := policies[name]
	return p, ok
}

// GrantKindNames are the registered kinds, by rank.
func GrantKindNames() []string {
	ks := make([]GrantKind, 0, len(grantKinds))
	for _, k := range grantKinds {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool {
		return ks[i].Rank < ks[j].Rank || ks[i].Rank == ks[j].Rank && ks[i].Name < ks[j].Name
	})
	out := make([]string, len(ks))
	for i, k := range ks {
		out[i] = k.Name
	}
	return out
}

// PolicyNames are the registered policies, sorted, the open policy first.
func PolicyNames() []string {
	out := make([]string, 0, len(policies))
	for n := range policies {
		if n != store.PolicyOpen {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return append([]string{store.PolicyOpen}, out...)
}

// ViewerParamIsList reports whether the visitor parameter named name is filled with a list of
// strings rather than one value.
func ViewerParamIsList(name string) bool {
	p, ok := viewerParams[name]
	return ok && p.List
}

// ViewerParamNames are the visitor parameters a new deploy may use, sorted.
func ViewerParamNames() []string {
	out := make([]string, 0, len(viewerParams))
	for n, vp := range viewerParams {
		if vp.Active == nil || vp.Active() {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// PolicyWords describes the registered policies in one sentence, for the agent tools.
func PolicyWords() string {
	parts := make([]string, 0, len(policies))
	for _, n := range PolicyNames() {
		parts = append(parts, n+" "+policies[n].Describe)
	}
	return strings.Join(parts, "; ")
}

// grantForms lists how a query's as: may name a grant, for its error.
func grantForms() string {
	forms := []string{}
	for _, n := range GrantKindNames() {
		forms = append(forms, grantKinds[n].Form)
	}
	return strings.Join(append(forms, store.GrantRole), ", ")
}

// grantDescriptions lists who a grant may be for, for its error.
func grantDescriptions() string {
	ds := []string{}
	for _, n := range GrantKindNames() {
		ds = append(ds, grantKinds[n].Describe)
	}
	return strings.Join(ds, ", ")
}

// CanonicalGrant checks a grant's kind and value and returns the value as grants store it.
func CanonicalGrant(kind, value string) (string, error) {
	k, ok := grantKinds[kind]
	if !ok || !KindUsable(kind) {
		// The admin API returns this text as the problem's detail, so it is a sentence.
		return "", fmt.Errorf("A grant is for %s, not %q.", grantDescriptions(), kind) //nolint:staticcheck // shown to the admin as is
	}
	if !k.HasValue {
		if value != "" {
			return "", fmt.Errorf("The %s grant names nobody.", kind) //nolint:staticcheck // shown to the admin as is
		}
		return "", nil
	}
	return k.Canonical(value)
}

// holds reports whether a grant with this policy holds new queries. A policy no package registered
// holds them: it was set by another version of dropshelf, and waiting is the safe reading of a rule
// this one cannot apply.
func holds(policy string) bool {
	if policy == "" {
		return false
	}
	p, ok := policies[policy]
	return !ok || p.Holds
}

// onHold runs the policies' OnHold for a query that starts to wait.
func onHold(ctx context.Context, tx store.Store, h Held, bound []store.GrantRef, grants []store.SourceGrant) error {
	seen := map[string]bool{}
	for _, g := range boundGrants(bound, grants) {
		p, ok := policies[g.Policy]
		if !ok || !p.Holds || p.OnHold == nil || seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		if err := p.OnHold(ctx, tx, h); err != nil {
			return err
		}
	}
	return nil
}

// isViewerParam reports whether name is in the visitor's namespace: every name that starts with
// viewer_ is, registered or not, so a queries file can never declare one and a request never pass
// one. A stored query that names one this build does not fill still prepares and runs, with the
// parameter bound to nothing (viewerValue); only a new deploy is refused it (viewerParamsServed).
func isViewerParam(name string) bool { return strings.HasPrefix(name, "viewer_") }

// viewerParamsServed refuses a query that names a visitor parameter no package registered.
func viewerParamsServed(query string, p Prepared) error {
	for _, n := range p.ViewerParams {
		if vp, ok := viewerParams[n]; !ok || (vp.Active != nil && !vp.Active()) {
			return fmt.Errorf("query %s uses :%s, which this server does not fill; the visitor parameters are %s", query, n, strings.Join(ViewerParamNames(), ", "))
		}
	}
	return nil
}

// viewerValue is one visitor parameter's bind value in the driver's style.
func viewerValue(name string, v Viewer, style BindStyle) any {
	p, ok := viewerParams[name]
	if !ok {
		return nil
	}
	val := p.Value(v)
	if !p.List {
		return val
	}
	list, _ := val.([]string)
	if list == nil {
		list = []string{}
	}
	if style == BindNumbered {
		return list
	}
	b, _ := json.Marshal(list)
	return string(b)
}

func init() {
	RegisterGrantKind(GrantKind{Name: store.GrantEmail, Form: "email:<address>", Describe: "a person (email)", Rank: 0, HasValue: true,
		Canonical: func(value string) (string, error) {
			value = store.CanonicalEmail(value)
			if at := strings.Index(value, "@"); at < 1 || at == len(value)-1 || strings.ContainsAny(value, " \t") {
				return "", fmt.Errorf("A person's grant names their email address, not %q.", value) //nolint:staticcheck // shown to the admin as is
			}
			return value, nil
		},
		Match: func(w Who, value string) bool {
			email := store.CanonicalEmail(w.Email)
			return email != "" && store.CanonicalEmail(value) == email
		}})
	RegisterGrantKind(GrantKind{Name: store.GrantEveryone, Form: "everyone", Describe: "everyone", Rank: 2,
		Match: func(Who, string) bool { return true }})
	RegisterPolicy(Policy{Name: store.PolicyOpen, Describe: "serves a drop's queries at once"})
	RegisterViewerParam(ViewerParam{Name: "viewer_id", Value: func(v Viewer) any { return v.UserID }})
	RegisterViewerParam(ViewerParam{Name: "viewer_email", Value: func(v Viewer) any { return v.Email }})
}
