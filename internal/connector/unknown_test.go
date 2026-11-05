package connector

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Rows another version of dropshelf may have written: a grant of a kind this one does not know, a
// grant with a policy it does not know, and a stored query naming a visitor parameter it does not
// fill. Each keeps what it already serves and takes nothing new.

func TestAGrantOfAnUnknownKindNamesNobodyAndTakesNoNewQuery(t *testing.T) {
	unknown := store.SourceGrant{ID: "GU", Kind: "unknownkind", Value: "sales", All: true, Policy: store.PolicyOpen}
	grants := []store.SourceGrant{unknown}
	w := Who{Email: "kari@example.com", Groups: []string{"sales"}}
	require.False(t, w.matches(unknown))
	_, ok := ScopeFor(w, grants)
	require.False(t, ok, "no scope through a kind nobody registered")

	admin := Who{Email: "admin@example.com", Admin: true}
	got, err := Bind(admin, grants, grantsCat, Relations{signupsRel}, Relations{signupsRel}, "")
	require.NoError(t, err)
	require.Equal(t, []store.GrantRef{{Kind: store.GrantRole}}, got, "an admin's deploy falls to the role, never to the unknown grant")
	_, err = Bind(admin, grants, grantsCat, Relations{signupsRel}, Relations{signupsRel}, "unknownkind:sales")
	require.Error(t, err, "as: cannot name it either")

	_, err = CanonicalGrant("unknownkind", "sales")
	require.Error(t, err, "and no new grant of it is accepted")
}

func TestAnUnknownPolicyHolds(t *testing.T) {
	grants := []store.SourceGrant{{ID: "G1", Kind: store.GrantEveryone, Policy: "unknownpolicy"}}
	require.True(t, Holds([]store.GrantRef{{ID: "G1", Kind: store.GrantEveryone}}, grants))
	grants[0].Policy = store.PolicyOpen
	require.False(t, Holds([]store.GrantRef{{ID: "G1", Kind: store.GrantEveryone}}, grants))
}

func TestAnUnknownVisitorParameterStillServesAndIsRefusedAtDeploy(t *testing.T) {
	q := def("SELECT 1 WHERE region = :viewer_unknown AND owner = :viewer_email")
	p, _, err := Prepare(q, BindNumbered, nil)
	require.NoError(t, err, "a stored query that names one prepares")
	require.Equal(t, []string{"viewer_unknown", "viewer_email"}, p.ViewerParams)
	args := FillViewer(p, make([]any, len(p.Binds)), Viewer{UserID: "U1", Email: "k@example.com"}, BindNumbered)
	require.Equal(t, []any{nil, "k@example.com"}, args, "bound to nothing, so it matches no row")
	require.ErrorContains(t, viewerParamsServed("q", p), "viewer_unknown", "a new deploy is refused it")

	_, err = ParseQueryFile([]byte("queries:\n  q:\n    source: s\n    sql: SELECT 1\n    params:\n      viewer_anything: {type: string}\n"))
	require.ErrorContains(t, err, "viewer_anything", "the namespace is the visitor's, registered or not")
}

func TestAnInactiveVisitorParameterServesAndIsRefusedAtDeploy(t *testing.T) {
	on := false
	RegisterViewerParam(ViewerParam{Name: "viewer_shift", Value: func(Viewer) any { return "night" }, Active: func() bool { return on }})
	q := def("SELECT 1 WHERE shift = :viewer_shift")
	p, _, err := Prepare(q, BindNumbered, nil)
	require.NoError(t, err)
	args := FillViewer(p, make([]any, len(p.Binds)), Viewer{UserID: "U1"}, BindNumbered)
	require.Equal(t, []any{"night"}, args, "a query already deployed keeps its value")
	require.ErrorContains(t, viewerParamsServed("q", p), "viewer_shift", "a new deploy is refused it")
	require.NotContains(t, ViewerParamNames(), "viewer_shift", "and is not offered as one the server fills")
	on = true
	require.NoError(t, viewerParamsServed("q", p))
}
