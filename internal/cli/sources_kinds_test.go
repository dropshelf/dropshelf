package cli

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
	"github.com/dropshelf/dropshelf/internal/client"
)

// kindsServer is an instance that lists a database, an MCP server the member is connected to, and a
// source of a kind this CLI does not know, as a newer instance would.
func kindsServer(t *testing.T) (*clitest.Server, *tenv) {
	t.Helper()
	s := clitest.New(t)
	s.Sources = []clitest.Source{{Name: "tracker", Connected: true, Tools: []string{"list_issues"}}, {Name: "vault", Kind: "future"}}
	e := newTEnv(t)
	require.Equal(t, ExitOK, e.run("login", s.URL), e.err.String())
	e.out.Reset()
	return s, e
}

func TestSourcesListsAnUnknownKind(t *testing.T) {
	_, e := kindsServer(t)
	require.Equal(t, ExitOK, e.run("sources"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "warehouse")
	require.Contains(t, out, "tracker")
	require.Regexp(t, `vault\s+future\b`, out, "its kind is the instance's own name for it")
	require.NotRegexp(t, `vault\s+MCP server`, out)
	require.NotContains(t, out, "Not connected to vault")
	require.NotContains(t, out, "connections connect vault")
}

func TestSourcesShowAnUnknownKind(t *testing.T) {
	_, e := kindsServer(t)
	require.Equal(t, ExitOK, e.run("sources", "show", "vault"), e.err.String())
	out := e.out.String()
	require.Contains(t, out, "vault is a source of kind future, which this version of the CLI does not know: run dropshelf upgrade.")
	require.NotContains(t, out, "MCP server")
	require.NotContains(t, out, "tool")
}

func TestSourcesRunAnUnknownKind(t *testing.T) {
	_, e := kindsServer(t)
	require.Equal(t, ExitUsage, e.run("sources", "run", "vault", "x"), "nothing this CLI can send would be understood")
	require.Contains(t, e.err.String(), "vault is a source of kind future, which this version of the CLI cannot run: run dropshelf upgrade")
	require.NotContains(t, e.err.String(), "no source vault")
}

// The hint after signing in counts an unknown kind as a source and never as one to connect to.
func TestSourcesHintDoesNotAskToConnectToAnUnknownKind(t *testing.T) {
	s := clitest.New(t)
	s.Sources = []clitest.Source{{Name: "vault", Kind: "future"}}
	e := newTEnv(t)
	require.Equal(t, ExitOK, e.run("login", s.URL), e.err.String())
	require.NotContains(t, e.out.String(), "vault needs you to connect")
}

// An instance that has nothing to describe such a source with answers a refusal. The CLI still says
// what the source is and what to do, and does not pass the refusal on as its own.
func TestSourcesShowAnUnknownKindTheInstanceCannotDescribe(t *testing.T) {
	s, e := kindsServer(t)
	s.Sources[1].NoDetail = true
	require.Equal(t, ExitOK, e.run("sources", "show", "vault"), e.err.String())
	require.Contains(t, e.out.String(), "vault is a source of kind future, which this version of the CLI does not know: run dropshelf upgrade.")
	require.NotContains(t, e.err.String(), "catalog")
}

func TestListedKindNamesAnUnknownKind(t *testing.T) {
	require.Equal(t, "database", listedKind(client.ListedQuery{Kind: "sql"}))
	require.Equal(t, "MCP server", listedKind(client.ListedQuery{Kind: "mcp"}))
	require.Equal(t, "future source", listedKind(client.ListedQuery{Kind: "future"}))
}

// A source that is down is said to be down, whatever its kind: only a refusal to describe it is
// answered with what to do about the kind.
func TestSourcesShowAnUnknownKindThatIsDown(t *testing.T) {
	s, e := kindsServer(t)
	s.Sources[1].Down = true
	require.NotEqual(t, ExitOK, e.run("sources", "show", "vault"), "a failure is not printed as an answer")
	require.NotContains(t, e.out.String(), "run dropshelf upgrade")
	require.Contains(t, e.err.String(), "cannot be reached")
}
