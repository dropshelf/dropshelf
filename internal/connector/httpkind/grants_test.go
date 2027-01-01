package httpkind

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// crewActive switches the stand-in grant kind on and off.
var crewActive atomic.Bool

func init() {
	crewActive.Store(true)
	// Stand-ins for what another package may register: a kind of grantee and a policy that holds.
	connector.RegisterGrantKind(connector.GrantKind{Name: "crew", Form: "crew:<name>", Describe: "a crew", Rank: 1, HasValue: true,
		Canonical: func(v string) (string, error) { return v, nil },
		Match:     func(w connector.Who, value string) bool { return slices.Contains(w.Groups, value) },
		Active:    crewActive.Load})
	connector.RegisterPolicy(connector.Policy{Name: "held", Describe: "waits for an admin", Holds: true})
}

func paths(entries ...string) []store.ScopeEntry {
	out := make([]store.ScopeEntry, 0, len(entries)/2)
	for i := 0; i+1 < len(entries); i += 2 {
		out = append(out, store.ScopeEntry{Method: entries[i], Path: entries[i+1]})
	}
	return out
}

var (
	gEveryone = store.SourceGrant{ID: "GE", Kind: store.GrantEveryone, Scope: paths("GET", "/p/*/issues"), Policy: store.PolicyOpen, Visibility: store.GrantVisibilityAny}
	gAnnaAll  = store.SourceGrant{ID: "GA", Kind: store.GrantEmail, Value: "anna@example.com", All: true, Policy: store.PolicyOpen, Visibility: store.GrantVisibilityAny}
	gCrew     = store.SourceGrant{ID: "GC", Kind: "crew", Value: "platform", Scope: paths("GET", "/p/**", "POST", "/graphql"), Policy: "held", Visibility: store.GrantVisibilityAny}
	gNarrow   = store.SourceGrant{ID: "GN", Kind: store.GrantEmail, Value: "anna@example.com", Scope: paths("GET", "/p/12/issues"), Policy: store.PolicyOpen, Visibility: store.GrantVisibilityAny}

	anna  = connector.Who{Email: "anna@example.com"}
	bo    = connector.Who{Email: "bo@example.com"}
	pia   = connector.Who{Email: "pia@example.com", Groups: []string{"platform"}}
	admin = connector.Who{Email: "admin@example.com", Admin: true}
)

func granted(t *testing.T) connector.Granted {
	t.Helper()
	g, ok := connector.GrantedOf(&store.ConnectorSource{Kind: Kind, Driver: Driver})
	require.True(t, ok, "a source that calls an API takes grants")
	return g
}

func TestValidateScope(t *testing.T) {
	g := granted(t)
	require.NoError(t, g.ValidateScope(gEveryone))
	require.NoError(t, g.ValidateScope(gAnnaAll))
	require.NoError(t, g.ValidateScope(gCrew))
	for want, grant := range map[string]store.SourceGrant{
		"every GET path or a list of paths, not both": {Kind: "everyone", All: true, Scope: paths("GET", "/a")},
		"Choose what everyone: may call":              {Kind: "everyone"},
		"names a method and a path, not a schema":     {Kind: "everyone", Scope: []store.ScopeEntry{{Schema: "sales"}}},
		"names a method and a path, not a schema ":    {Kind: "everyone", Scope: []store.ScopeEntry{{Method: "GET", Path: "/a", Table: "t"}}},
		"The method is GET or POST":                   {Kind: "everyone", Scope: paths("DELETE", "/a")},
		"The method is GET or POST ":                  {Kind: "everyone", Scope: paths("get", "/a")},
		"The path /a/../b cannot be used":             {Kind: "everyone", Scope: paths("GET", "/a/../b")},
		"The path a cannot be used":                   {Kind: "everyone", Scope: paths("GET", "a")},
		"is listed twice":                             {Kind: "everyone", Scope: paths("GET", "/a", "GET", "/a")},
	} {
		err := g.ValidateScope(grant)
		require.Error(t, err, want)
		require.Contains(t, err.Error(), trim(want), want)
	}
}

func trim(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}

func bound(t *testing.T, w connector.Who, grants []store.SourceGrant, method, path, as string) []store.GrantRef {
	t.Helper()
	refs, err := Bind(w, grants, method, callPath(t, path), as)
	require.NoError(t, err)
	require.Len(t, refs, 1, "a call runs under exactly one grant")
	return refs
}

func TestBind(t *testing.T) {
	grants := []store.SourceGrant{gEveryone, gAnnaAll, gCrew, gNarrow}

	require.Equal(t, "GE", bound(t, anna, grants, "GET", "/p/{{id}}/issues", "")[0].ID, "a scoped grant before one for every path")
	require.Equal(t, "GN", bound(t, anna, grants, "GET", "/p/12/issues", "")[0].ID, "the pattern that says more wins")
	require.Equal(t, "GA", bound(t, anna, grants, "GET", "/users/me", "")[0].ID, "every GET path covers what no pattern does")
	require.Equal(t, "GE", bound(t, bo, grants, "GET", "/p/3/issues", "")[0].ID)
	require.Equal(t, "GE", bound(t, pia, grants, "GET", "/p/3/issues", "")[0].ID, "the more exact pattern, whoever's it is")
	require.Equal(t, "GC", bound(t, pia, grants, "GET", "/p/3/pipelines", "")[0].ID)
	require.Equal(t, "GC", bound(t, pia, grants, "POST", "/graphql", "")[0].ID)

	// A POST needs its own entry: every GET path is not every path.
	_, err := Bind(anna, grants, "POST", callPath(t, "/graphql"), "")
	var nc *NotCovered
	require.True(t, errors.As(err, &nc), "%v", err)
	require.Equal(t, "POST", nc.Method)
	require.Equal(t, "/graphql", nc.Path)
	require.True(t, nc.All, "what they do hold is said")

	_, err = Bind(bo, grants, "GET", callPath(t, "/p/{{id}}/pipelines"), "")
	require.True(t, errors.As(err, &nc))
	require.Equal(t, paths("GET", "/p/*/issues"), nc.Scope)
	require.Equal(t, "calls GET /p/{{id}}/pipelines, which your grants do not cover; they cover GET /p/*/issues", nc.Error())

	// An admin with no covering grant runs a GET under the source's own credential, never a POST.
	require.Equal(t, store.GrantRole, bound(t, admin, []store.SourceGrant{gEveryone}, "GET", "/anything", "")[0].Kind)
	_, err = Bind(admin, []store.SourceGrant{gEveryone}, "POST", callPath(t, "/graphql"), "")
	require.True(t, errors.As(err, &nc))
	// An admin may bind any grant in use, as for a statement.
	require.Equal(t, "GC", bound(t, admin, grants, "POST", "/graphql", "")[0].ID)

	// as: names the grant.
	require.Equal(t, "GA", bound(t, anna, grants, "GET", "/p/12/issues", "email:anna@example.com")[0].ID)
	_, err = Bind(bo, grants, "GET", callPath(t, "/p/12/issues"), "email:anna@example.com")
	require.ErrorContains(t, err, "a grant you are not in")
	_, err = Bind(anna, grants, "GET", callPath(t, "/p/12/notes"), "everyone")
	require.True(t, errors.As(err, &nc), "as: a grant that does not cover the call")
	_, err = Bind(anna, grants, "GET", callPath(t, "/x"), "crew:nobody")
	require.ErrorContains(t, err, "names no grant")
	require.Equal(t, store.GrantRole, bound(t, admin, grants, "GET", "/x", "role")[0].Kind)
	_, err = Bind(admin, grants, "POST", callPath(t, "/graphql"), "role")
	require.ErrorContains(t, err, "as: role is for a GET")
	_, err = Bind(anna, grants, "GET", callPath(t, "/x"), "role")
	require.ErrorContains(t, err, "admin")

	// A kind of grantee that is not in use names nobody and takes no new call.
	crewActive.Store(false)
	t.Cleanup(func() { crewActive.Store(true) })
	_, err = Bind(pia, grants, "POST", callPath(t, "/graphql"), "")
	require.True(t, errors.As(err, &nc))
}

func servedCall(name string, refs []store.GrantRef, method, path string) store.ServedQuery {
	req, _ := json.Marshal(connector.HTTPDef{Method: method, Path: path})
	return store.ServedQuery{DropID: "D1", SourceID: "S1", SQLHash: name, Name: name, State: store.QueryApproved, Request: req, BoundTo: refs}
}

func TestRecheck(t *testing.T) {
	g := granted(t)
	src := &store.ConnectorSource{ID: "S1", Name: "gitlab", Kind: Kind, Driver: Driver}
	issues := servedCall("issues", []store.GrantRef{store.RefOf(gEveryone)}, "GET", "/p/{{id}}/issues")

	got := g.Recheck(context.Background(), nil, src, []store.SourceGrant{gEveryone}, []store.ServedQuery{issues})
	require.Nil(t, got.Stale, "nothing is read to decide a call, so nothing is ever stale")
	require.Len(t, got.Verdicts, 1)
	require.True(t, got.Verdicts[0].OK)

	narrowed := gEveryone
	narrowed.Scope = paths("GET", "/other")
	v := g.Recheck(context.Background(), nil, src, []store.SourceGrant{narrowed}, []store.ServedQuery{issues}).Verdicts[0]
	require.False(t, v.OK)
	require.False(t, v.Unchecked, "a call is always decided")
	require.Equal(t, "runs under everyone, which no longer covers GET /p/{{id}}/issues", v.Reason)

	v = g.Recheck(context.Background(), nil, src, []store.SourceGrant{gAnnaAll}, []store.ServedQuery{issues}).Verdicts[0]
	require.False(t, v.OK)
	require.Equal(t, "runs under everyone, which was removed", v.Reason)

	role := servedCall("admin", []store.GrantRef{{Kind: store.GrantRole}}, "GET", "/anything")
	require.True(t, g.Recheck(context.Background(), nil, src, nil, []store.ServedQuery{role}).Verdicts[0].OK)

	// A grant for every GET path that becomes a list no longer covers a call it does not list.
	all := servedCall("me", []store.GrantRef{store.RefOf(gAnnaAll)}, "GET", "/users/me")
	listed := gAnnaAll
	listed.All, listed.Scope = false, paths("GET", "/p/*")
	require.False(t, g.Recheck(context.Background(), nil, src, []store.SourceGrant{listed}, []store.ServedQuery{all}).Verdicts[0].OK)

	unbound := servedCall("old", nil, "GET", "/x")
	broken := servedCall("broken", []store.GrantRef{store.RefOf(gEveryone)}, "GET", "/x")
	broken.Request = json.RawMessage(`not json`)
	none := g.Recheck(context.Background(), nil, src, []store.SourceGrant{gEveryone}, []store.ServedQuery{unbound, broken})
	require.Len(t, none.Verdicts, 1, "a row with no binding gets no verdict; one that cannot be read is closed")
	require.False(t, none.Verdicts[0].OK)
}

func TestBindTieBreaks(t *testing.T) {
	wide := store.SourceGrant{ID: "GW", Kind: store.GrantEveryone, Scope: paths("GET", "/**")}
	require.Equal(t, "GW", bound(t, anna, []store.SourceGrant{gAnnaAll, wide}, "GET", "/users/me", "")[0].ID, "a list of paths before every GET path, however wide the list")

	same := func(id, kind, value string) store.SourceGrant {
		return store.SourceGrant{ID: id, Kind: kind, Value: value, Scope: paths("GET", "/p/*")}
	}
	both := connector.Who{Email: "anna@example.com", Groups: []string{"a", "b"}}
	grants := []store.SourceGrant{same("G3", store.GrantEveryone, ""), same("G2b", "crew", "b"), same("G2a", "crew", "a"), same("G1", store.GrantEmail, "anna@example.com")}
	require.Equal(t, "G1", bound(t, both, grants, "GET", "/p/1", "")[0].ID, "a person's own grant first")
	require.Equal(t, "G2a", bound(t, both, grants[:3], "GET", "/p/1", "")[0].ID, "then by kind, then by name")
	require.Equal(t, "G3", bound(t, bo, grants, "GET", "/p/1", "")[0].ID)

	crewActive.Store(false)
	t.Cleanup(func() { crewActive.Store(true) })
	_, err := Bind(admin, []store.SourceGrant{same("G2a", "crew", "a")}, "GET", callPath(t, "/p/1"), "crew:a")
	require.ErrorContains(t, err, "takes no new query", "a kind that is not in use is not bound by name, by an admin either")
}

func TestRecheckNeverKeepsAPostUnderTheRole(t *testing.T) {
	g := granted(t)
	src := &store.ConnectorSource{ID: "S1", Name: "gitlab", Kind: Kind, Driver: Driver}
	post := servedCall("post", []store.GrantRef{{Kind: store.GrantRole}}, "POST", "/graphql")
	require.False(t, g.Recheck(context.Background(), nil, src, nil, []store.ServedQuery{post}).Verdicts[0].OK)
	// A binding of more than one ref is not made today; were one, a ref that does not cover is not
	// made good by another that does.
	mixed := servedCall("mixed", []store.GrantRef{store.RefOf(gEveryone), {Kind: store.GrantRole}}, "GET", "/other")
	require.False(t, g.Recheck(context.Background(), nil, src, []store.SourceGrant{gEveryone}, []store.ServedQuery{mixed}).Verdicts[0].OK)
}
