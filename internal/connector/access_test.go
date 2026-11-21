package connector

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/store"
)

func TestMayUse(t *testing.T) {
	src := &store.ConnectorSource{Grants: []store.SourceGrant{{Kind: store.GrantEmail, Value: "kari@example.com", All: true}, {Kind: "crew", Value: "sales", All: true}}}
	require.True(t, MayUse(WhoOf(auth.Principal{Email: "boss@example.com", Admin: true}, nil), src), "admins always")
	require.True(t, MayUse(WhoOf(auth.Principal{Email: "Kari@Example.com"}, nil), src), "email ignores case")
	require.True(t, MayUse(WhoOf(auth.Principal{Email: "ola@example.com"}, []string{"marketing", "sales"}), src))
	require.False(t, MayUse(WhoOf(auth.Principal{Email: "ola@example.com"}, []string{"Sales"}), src), "groups match exactly")
	require.False(t, MayUse(WhoOf(auth.Principal{Email: "ola@example.com"}, nil), src))
	require.False(t, MayUse(WhoOf(auth.Principal{Email: "kari@example.com"}, nil), &store.ConnectorSource{}), "nothing listed: admins only")
	require.True(t, MayUse(WhoOf(auth.Principal{Admin: true}, nil), &store.ConnectorSource{}))
}

func TestMatchingGrants(t *testing.T) {
	grants := []store.SourceGrant{{Kind: store.GrantEmail, Value: "kari@example.com", All: true}, {Kind: "crew", Value: "sales", All: true}, {Kind: "crew", Value: "hr", All: true}}
	got := MatchingGrants(WhoOf(auth.Principal{Email: "Kari@Example.com"}, []string{"sales"}), grants)
	require.Equal(t, grants[:2], got, "her own and her team's, not another team's")
	require.Equal(t, []store.SourceGrant{}, MatchingGrants(WhoOf(auth.Principal{Email: "boss@example.com", Admin: true}, nil), grants), "an admin no grant names has none")
}

// openKind is a kind whose sources ask nobody to sign in.
type openKind struct{ sqlKind }

func (openKind) Name() string                         { return "opentest" }
func (openKind) Owns(driver string) bool              { return driver == "opentest" }
func (openKind) NoSignIn(*store.ConnectorSource) bool { return true }

func init() { RegisterKind(openKind{}) }

func TestOwnAccessRunsOnTheVisitor(t *testing.T) {
	c := Call{DropID: "d1", Source: &store.ConnectorSource{Name: "company", Kind: "sql"}, Query: &store.DropQuery{Name: "me"}, VisitorID: "u-kari"}
	got, err := OwnAccess(context.Background(), nil, c)
	require.NoError(t, err)
	require.Equal(t, RunAs{Member: "u-kari", Access: "viewer"}, got)

	c.VisitorID = ""
	got, err = OwnAccess(context.Background(), nil, c)
	require.NoError(t, err)
	require.Equal(t, RunAs{Member: "", Access: "viewer"}, got, "a visitor who is not signed in runs on nobody's connection")
}

func TestOwnAccessOnOpenServerIsNone(t *testing.T) {
	c := Call{DropID: "d1", Source: &store.ConnectorSource{Name: "open", Kind: "opentest"}, Query: &store.DropQuery{Name: "me"}, VisitorID: "u-kari"}
	got, err := OwnAccess(context.Background(), nil, c)
	require.NoError(t, err)
	require.Equal(t, RunAs{Member: "", Access: "none"}, got)
}

func TestRegisterAccessReplacesAndNilRestores(t *testing.T) {
	t.Cleanup(func() { RegisterAccess(nil) })
	c := Call{DropID: "d1", Source: &store.ConnectorSource{Name: "company", Kind: "sql"}, Query: &store.DropQuery{Name: "me"}, VisitorID: "u-kari"}

	got, err := ResolveAccess(context.Background(), nil, c)
	require.NoError(t, err)
	require.Equal(t, RunAs{Member: "u-kari", Access: "viewer"}, got, "the built-in resolver answers until another is registered")

	var asked Call
	RegisterAccess(func(_ context.Context, _ store.Store, c Call) (RunAs, error) {
		asked = c
		return RunAs{Member: "u-ola", Access: "other"}, nil
	})
	got, err = ResolveAccess(context.Background(), nil, c)
	require.NoError(t, err)
	require.Equal(t, RunAs{Member: "u-ola", Access: "other"}, got)
	require.Equal(t, c, asked, "the resolver is given the call")

	RegisterAccess(nil)
	got, err = ResolveAccess(context.Background(), nil, c)
	require.NoError(t, err)
	require.Equal(t, RunAs{Member: "u-kari", Access: "viewer"}, got, "nil restores the built-in resolver")
}
