package connector

import (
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
