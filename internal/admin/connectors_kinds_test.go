package admin

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// futureSource stores a source of a kind this build does not have, as a newer release would have
// written it. CreateSource refuses a driver it does not know, so the row goes through the store.
func futureSource(t *testing.T, e *connEnv, name string) *store.ConnectorSource {
	t.Helper()
	src := &store.ConnectorSource{ID: ulid.Make().String(), Name: name, Kind: "future", Driver: "future", Config: json.RawMessage(`{"x":1}`),
		CacheDefault: time.Minute, CacheMin: time.Second, Timeout: time.Second, MaxRows: 100, MaxBytes: 1 << 20, MaxConcurrent: 4,
		CreatedBy: "ADMIN", CreatedAt: T, UpdatedAt: T}
	require.NoError(t, e.db.Connectors().CreateSource(context.Background(), src))
	return src
}

// serveOn gives a drop a live version with one approved query on src, and returns the drop and the
// query's hash.
func serveOn(t *testing.T, e *connEnv, src *store.ConnectorSource, slug string) (*store.Drop, string) {
	t.Helper()
	ctx := context.Background()
	d := &store.Drop{Type: store.TypeSite, ID: ulid.Make().String(), Slug: slug, OwnerID: "ALICE", Visibility: store.VisibilityPublic, CreatedAt: T, UpdatedAt: T}
	require.NoError(t, e.db.Drops().Create(ctx, d))
	dep := &store.Deploy{ID: ulid.Make().String(), DropID: d.ID, Status: store.DeployReady, Source: "api", CreatedBy: "ALICE", CreatedAt: T}
	require.NoError(t, e.db.Deploys().Create(ctx, dep))
	hash := "hash-" + slug
	require.NoError(t, e.db.Connectors().PutDeployQueries(ctx, dep.ID, []store.DropQuery{{Name: "q", SourceID: src.ID, Tool: "read", Args: json.RawMessage(`{}`),
		SQLHash: hash, Params: json.RawMessage(`[]`)}}))
	_, err := e.db.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: d.ID, SourceID: src.ID, SQLHash: hash, State: store.QueryApproved, FirstName: "q", DecidedAt: T})
	require.NoError(t, err)
	_, err = e.db.Drops().SetCurrentDeploy(ctx, d.ID, dep.ID, d.CurrentDeployID, T)
	require.NoError(t, err)
	return d, hash
}

// An MCP source decides for itself what each member may see, so a save that sends it grants is
// refused, with the words it has always been refused with.
func TestGrantsOnASourceThatTakesNone(t *testing.T) {
	e := newMCPEnv(t)
	in := e.mcpInput("company-mcp", "sales_by_day", "whoami")
	in.Grants = []store.SourceGrant{{Kind: store.GrantEveryone, All: true}}
	_, _, err := e.svc.UpdateSource(context.Background(), admin, e.src.ID, in)
	var ie *InputError
	require.ErrorAs(t, err, &ie)
	require.Equal(t, "An MCP source takes no grants: the server decides what each member may see.", ie.Msg)
}

// A source of a kind this build does not have is another release's to decide: a re-check writes
// nothing about its queries.
func TestRecheckLeavesAnUnknownKindAlone(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	src := futureSource(t, e, "vault")
	d, hash := serveOn(t, e, src, "vault-board")

	impact, err := e.svc.Recheck(ctx, admin, src.ID)
	require.NoError(t, err)
	require.Equal(t, Impact{}, impact)
	require.Equal(t, store.QueryApproved, e.state(t, d.ID, src.ID, hash).State)

	e.svc.ServingChanged(d.ID)
	e.svc.WaitRechecks()
	require.Equal(t, store.QueryApproved, e.state(t, d.ID, src.ID, hash).State)
}

func TestSourcesForLeavesOutAnUnknownKind(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	_, err := e.svc.CreateSource(ctx, admin, input("warehouse"))
	require.NoError(t, err)
	futureSource(t, e.connEnv, "vault")

	kari := auth.Principal{UserID: "KARI", Email: "kari@example.com"}
	got, err := e.svc.SourcesFor(ctx, kari, nil)
	require.NoError(t, err)
	names := []string{}
	for _, ms := range got {
		names = append(names, ms.Source.Name)
	}
	require.ElementsMatch(t, []string{"warehouse", "company-mcp"}, names, "the source of an unknown kind is left out")
}

// Only an MCP source has members' connections to lose when it moves.
func TestMovedServerOnlyForMCP(t *testing.T) {
	future := func(cfg string) *store.ConnectorSource {
		return &store.ConnectorSource{Kind: "future", Config: json.RawMessage(cfg)}
	}
	mcp := &store.ConnectorSource{Kind: "mcp", Config: json.RawMessage(`{"url":"https://mcp.example.com/mcp","auth":"token","tools":[]}`)}
	sql := &store.ConnectorSource{Kind: "sql", Config: json.RawMessage(`{}`)}

	require.False(t, movedServer(future(`{"x":1}`), future(`{"x":2}`)), "neither has a member's connection")
	require.False(t, movedServer(sql, mcp), "a database has no member's connection to lose")
	require.True(t, movedServer(mcp, sql))
	// A row whose kind is not known may still hold connections another release made: becoming an
	// MCP source, or ceasing to be one, is another server, and they do not follow it there.
	require.True(t, movedServer(future(`{"x":1}`), mcp))
	require.True(t, movedServer(mcp, future(`{"x":1}`)))
	require.False(t, movedServer(mcp, mcp), "the same server")
}

// A kind that takes no grants is sent none.
func TestAKindThatTakesNoGrantsIsSentNone(t *testing.T) {
	kind, ok := connector.LookupKind("mcp")
	require.True(t, ok)
	_, err := validGrants(kind, []store.SourceGrant{{Kind: store.GrantEveryone, All: true}}, nil)
	var ie *InputError
	require.ErrorAs(t, err, &ie)
	require.Equal(t, "An MCP source takes no grants: the server decides what each member may see.", ie.Msg, "in its own words, wherever it is asked")
	got, err := validGrants(kind, nil, nil)
	require.NoError(t, err)
	require.Empty(t, got)

	e := newConnEnv(t)
	src := futureSource(t, e, "vault")
	_, err = e.svc.GrantsImpact(context.Background(), src.ID, []store.SourceGrant{{Kind: store.GrantEveryone, All: true}})
	require.ErrorAs(t, err, &ie)
	require.Equal(t, "A source of this kind takes no grants.", ie.Msg)
}

func TestSameGrantsComparesWholeEntries(t *testing.T) {
	a := []store.SourceGrant{{ID: "G1", Kind: "crew", Value: "sales", Scope: []store.ScopeEntry{{Schema: "sales", Table: "revenue"}, {Schema: "marketing"}}}}
	same := []store.SourceGrant{{ID: "G1", Kind: "crew", Value: "sales", Scope: []store.ScopeEntry{{Schema: "marketing"}, {Schema: "sales", Table: "revenue"}}}}
	other := []store.SourceGrant{{ID: "G1", Kind: "crew", Value: "sales", Scope: []store.ScopeEntry{{Schema: "sales", Table: "costs"}, {Schema: "marketing"}}}}
	require.True(t, sameGrants(a, same), "entries in another order are the same grant")
	require.False(t, sameGrants(a, other))
}

// A row of a kind this build does not have may hold connections another release made. Whatever it
// is turned into here, they do not come along: a token must never reach a server it was not given
// for, not even by way of a database in between.
func TestConnectionsDoNotSurviveAChangeOfKind(t *testing.T) {
	e := newConnEnv(t)
	ctx := context.Background()
	src := futureSource(t, e, "vault")
	require.NoError(t, e.db.Connectors().PutConnection(ctx, &store.Connection{SourceID: src.ID, UserID: "ALICE", State: store.ConnConnected,
		SecretSealed: []byte("sealed"), ConnectedAt: T}))
	n, err := e.db.Connectors().CountConnections(ctx, src.ID)
	require.NoError(t, err)
	require.Equal(t, 1, n)

	in := input("vault")
	in.Grants = nil
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err, "an admin turns it into a database")
	n, err = e.db.Connectors().CountConnections(ctx, src.ID)
	require.NoError(t, err)
	require.Zero(t, n, "the connections it held went with the change of kind")

	require.True(t, movedServer(&store.ConnectorSource{Kind: "future"}, &store.ConnectorSource{Kind: "sql"}))
	require.False(t, movedServer(&store.ConnectorSource{Kind: "sql"}, &store.ConnectorSource{Kind: "sql"}), "a database that stays one has none to lose")
}

// Turning a source of another kind into an MCP server is adding an MCP server: the tools its old
// configuration happened to name were never approved here, whatever that configuration looks like.
func TestAnotherKindsConfigurationApprovesNoTools(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	src := futureSource(t, e.connEnv, "vault")
	lookalike, err := json.Marshal(map[string]any{"url": e.srv.URL(), "auth": "token", "allow": "listed", "tools": []string{"create_note"}})
	require.NoError(t, err)
	src.Config = lookalike
	require.NoError(t, e.db.Connectors().UpdateSource(ctx, src))

	in := e.mcpInput("vault", "create_note")
	_, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.Error(t, err, "a tool that writes is not taken on the word of a configuration of another kind")
}
