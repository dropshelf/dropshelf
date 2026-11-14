package cli

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	srvconfig "github.com/dropshelf/dropshelf/internal/config"
)

// dropshelf share, the dashboard's Who can view in the CLI (design 2026-11-14 section 2).

// The visibility sentences are the sharing panel's own (design section 2).
func TestShareSaysWhatThePanelSays(t *testing.T) {
	require.Equal(t, "every member can open it. Invite people to let them edit.", visibilityHelp["public"])
}

func TestShareParsesAddressLists(t *testing.T) {
	require.Equal(t, []string{"a@x.no", "b@x.no", "c@x.no"}, parseAddresses([]string{"a@x.no,b@x.no", "C@x.no"}))
	require.Equal(t, []string{"a@x.no"}, parseAddresses([]string{"a@x.no", "A@X.NO"}))
	require.Empty(t, parseAddresses([]string{" , "}))
}

// shared is a drop "lunch" owned by Alice, signed in as her, on an instance that allows private drops.
func shared(t *testing.T) (*realServer, *tenv) {
	t.Helper()
	s := newRealServer(t, func(c *srvconfig.Config) { c.Visibility.AllowPrivate = true })
	s.addDrop(s.alice(), "lunch", map[string]string{"index.html": "x"})
	s.bob()
	e := newTEnv(t)
	s.signIn(e, s.alice())
	return s, e
}

func TestShareShowsWhoCanOpen(t *testing.T) {
	s, e := shared(t)
	require.Equal(t, ExitOK, e.run("share", "--visibility", "restricted", "-d", "lunch"), e.err.String())
	s.addEditor(s.alice(), "lunch", "bob@example.com")
	require.Equal(t, ExitOK, e.run("share", "ola@example.com", "-d", "lunch"), e.err.String())
	require.Equal(t, ExitOK, e.run("share", "-d", "lunch"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "lunch is Restricted: only the people below, and admins, can open it.")
	require.Regexp(t, `Alice \(you\)\s+Owner`, out)
	require.Regexp(t, `Bob\s+Can edit`, out)
	require.Regexp(t, `ola@example\.com\s+Can view\s+\(not signed in yet\)`, out)
}

func TestShareAddsAndChangesRoles(t *testing.T) {
	_, e := shared(t)
	require.Equal(t, ExitOK, e.run("share", "--visibility", "restricted", "-d", "lunch"), e.err.String())
	require.Equal(t, ExitOK, e.run("share", "kari@example.com", "ola@example.com", "--can", "edit", "-d", "lunch"), e.err.String())
	require.Regexp(t, `kari@example\.com\s+Can edit`, e.out.String())
	require.Equal(t, ExitOK, e.run("share", "kari@example.com", "--can", "view", "-d", "lunch"), e.err.String())
	require.Regexp(t, `kari@example\.com\s+Can view`, e.out.String())
	require.Equal(t, ExitOK, e.run("share", "per@example.com", "-d", "lunch"), e.err.String())
	require.Regexp(t, `per@example\.com\s+Can view`, e.out.String(), "a restricted drop's default is Can view")

	require.Equal(t, ExitOK, e.run("share", "--visibility", "public", "-d", "lunch"), e.err.String())
	require.Equal(t, ExitOK, e.run("share", "liv@example.com", "-d", "lunch"), e.err.String())
	require.Regexp(t, `liv@example\.com\s+Can edit`, e.out.String(), "a public drop's default is Can edit")
	require.Equal(t, ExitOK, e.run("share", "sam@example.com", "--can", "view", "-d", "lunch"), e.err.String())
	require.Contains(t, e.out.String(), "Every member can view already.")
}

func TestShareRemoves(t *testing.T) {
	_, e := shared(t)
	require.Equal(t, ExitOK, e.run("share", "ola@example.com", "kari@example.com", "-d", "lunch"), e.err.String())
	require.Equal(t, ExitOK, e.run("share", "--remove", "ola@example.com", "-d", "lunch"), e.err.String())
	require.NotContains(t, e.out.String(), "ola@example.com")
	require.Contains(t, e.out.String(), "kari@example.com")
	require.Equal(t, ExitOK, e.run("share", "--visibility", "restricted", "per@example.com", "-d", "lunch"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "Restricted")
	require.Regexp(t, `per@example\.com\s+Can view`, out, "visibility is applied first, so the default follows it")
}

func TestShareOnAPrivateDrop(t *testing.T) {
	_, e := shared(t)
	require.Equal(t, ExitOK, e.run("share", "ola@example.com", "-d", "lunch"), e.err.String())
	require.Equal(t, ExitOK, e.run("share", "--visibility", "private", "-d", "lunch"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "lunch is Private: only you and admins can open it.")
	require.Contains(t, out, "Kept for when it is Restricted or Public:")
	require.Contains(t, out, "ola@example.com")
	require.Equal(t, ExitOK, e.run("share", "kari@example.com", "-d", "lunch"), e.err.String())
	require.Contains(t, e.out.String()+e.err.String(), "access once it is Restricted or Public")
}

func TestShareByAnEditorIsRefused(t *testing.T) {
	s, _ := shared(t)
	s.addEditor(s.alice(), "lunch", "bob@example.com")
	bob := newTEnv(t)
	s.signIn(bob, s.bob())
	require.Equal(t, ExitFailure, bob.run("share", "kari@example.com", "-d", "lunch"))
	require.Contains(t, bob.err.String(), "only the owner or an admin can change who has access to lunch.")
}

func TestShareJSON(t *testing.T) {
	_, e := shared(t)
	require.Equal(t, ExitOK, e.run("share", "ola@example.com", "-d", "lunch", "--json"), e.err.String())
	var out map[string]any
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &out))
	require.Contains(t, out, "visibility")
	require.Contains(t, out, "owner")
	require.Len(t, out["people"], 1)
}

func TestSetVisibilityPointsToShare(t *testing.T) {
	_, e := shared(t)
	require.Equal(t, ExitUsage, e.run("set", "--visibility", "public", "-d", "lunch"))
	require.Contains(t, e.err.String(), "dropshelf share --visibility")
}

// Re-adding someone without --can keeps their role, as the server does when no role is sent.
func TestShareReAddingKeepsTheRole(t *testing.T) {
	s, e := shared(t)
	require.Equal(t, ExitOK, e.run("share", "--visibility", "restricted", "-d", "lunch"), e.err.String())
	s.addEditor(s.alice(), "lunch", "bob@example.com")
	require.Equal(t, ExitOK, e.run("share", "bob@example.com", "-d", "lunch"), e.err.String())
	require.Regexp(t, `Bob\s+Can edit`, e.out.String(), "an editor re-added without --can stays an editor")
}
