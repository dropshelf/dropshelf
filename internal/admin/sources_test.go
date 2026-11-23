package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
	"github.com/dropshelf/dropshelf/internal/store"
)

// A source kept to restricted and private drops refuses a change to everyone while the drop's live
// version calls it, as a grant with that rule does.
func TestRestrictedMCPSourceRefusesEveryone(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	d := e.publish(t, aliceP, "sales", "whoami")
	e.liveDeploy(t, d)
	require.NoError(t, e.db.Drops().SetVisibility(ctx, d.ID, store.VisibilityRestricted, T))
	dep := e.liveDeploy(t, d)
	_ = dep
	in := e.mcpInput("company-mcp", "sales_by_day", "whoami")
	in.Config = []byte(`{"url":"` + e.srv.URL() + `","auth":"token","tools":["sales_by_day","whoami"],"drops":"restricted"}`)
	_, _, err := e.svc.UpdateSource(ctx, admin, e.src.ID, in)
	require.NoError(t, err)
	err = e.svc.SetVisibility(ctx, admin, "sales", store.VisibilityPublic)
	var rg *RestrictedGrantError
	require.True(t, errors.As(err, &rg), "got %v", err)
	require.Equal(t, []string{"company-mcp"}, rg.Sources)
}

// Two servers behind one host are two servers: a token for one is not the other's.
func TestSameServerComparesThePath(t *testing.T) {
	a := mcpkind.Config{URL: "https://gw.example.com/mcp/tickets", Auth: mcpkind.AuthToken}
	b := mcpkind.Config{URL: "https://gw.example.com/mcp/wiki", Auth: mcpkind.AuthToken}
	require.False(t, sameServer(a, b))
	b.URL = "https://GW.example.com:443/mcp/tickets/"
	require.True(t, sameServer(a, b), "the same address written another way")
}

// Connecting and disconnecting leave an event line each, and none carries a token.
func TestConnectionEvents(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, bobA, "company-mcp", "tok-bob"))
	require.NoError(t, e.svc.Disconnect(ctx, bobA, "company-mcp"))

	seen := map[string]bool{}
	for _, ev := range e.events(t) {
		name, _ := ev["event"].(string)
		seen[name] = true
		line, _ := json.Marshal(ev)
		require.NotContains(t, string(line), "tok-", "no event carries a token")
	}
	for _, want := range []string{"connector.connection.create", "connector.connection.delete"} {
		require.True(t, seen[want], "no %s event", want)
	}
}

// The sources a drop's calls sign its visitor in to, each with that visitor's own connection.
func TestDropSourcesListsMyConnections(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	d := e.publish(t, aliceP, "sales", "whoami")
	e.liveDeploy(t, d)
	d, err := e.db.Drops().GetBySlug(ctx, "sales")
	require.NoError(t, err)

	got, err := e.svc.DropSources(ctx, aliceP, d)
	require.NoError(t, err)
	require.Equal(t, []DropAccessSource{{Name: "company-mcp", Connected: true}}, got)
	got, err = e.svc.DropSources(ctx, bobP, d)
	require.NoError(t, err)
	require.Equal(t, []DropAccessSource{{Name: "company-mcp", Connected: false}}, got, "each visitor sees their own connection")
}

// A source whose config before the change cannot be read, or that was another kind, is a source
// whose server cannot be vouched for: its connections go.
func TestMovedServerWhenTheOldConfigCannotVouch(t *testing.T) {
	mcp := func(url string) *store.ConnectorSource {
		return &store.ConnectorSource{Kind: "mcp", Driver: mcpkind.Driver, Config: json.RawMessage(`{"url":"` + url + `","auth":"token","tools":[]}`)}
	}
	require.False(t, movedServer(mcp("https://a.example.com/mcp"), mcp("https://a.example.com/mcp")))
	require.True(t, movedServer(mcp("https://a.example.com/mcp"), mcp("https://b.example.com/mcp")))
	unreadable := &store.ConnectorSource{Kind: "mcp", Driver: mcpkind.Driver, Config: json.RawMessage(`{"host":"db","database":"x"}`)}
	require.True(t, movedServer(unreadable, mcp("https://a.example.com/mcp")))
	require.True(t, movedServer(mcp("https://a.example.com/mcp"), &store.ConnectorSource{Kind: kindSQL, Driver: "postgres", Config: json.RawMessage(`{}`)}),
		"an MCP source turned into a database keeps no member's token")
	require.False(t, movedServer(&store.ConnectorSource{Kind: kindSQL, Driver: "postgres"}, &store.ConnectorSource{Kind: kindSQL, Driver: "postgres"}))
}

// A server that asks nobody to sign in has no connections, nothing to connect to and nothing a
// re-check could find wanting.
func TestOpenServerNeedsNoOne(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	e.srv.Open = true
	in := e.mcpInput("open-mcp")
	in.Config = []byte(strings.Replace(string(in.Config), `"auth":"token"`, `"auth":"none"`, 1))
	_, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)
	d := e.publishFile(t, aliceP, "sales", "queries:\n  me: { source: open-mcp, tool: whoami }\n")
	e.liveDeploy(t, d)
	e.svc.ServingChanged(d.ID)
	e.svc.WaitRechecks()
	qs, err := e.db.Connectors().ServedByDrop(ctx, d.ID)
	require.NoError(t, err)
	require.Len(t, qs, 1)
	require.Equal(t, store.QueryApproved, qs[0].State, qs[0].Reason)
	require.Empty(t, qs[0].BoundTo)

	conns, err := e.svc.Connections(ctx, aliceP)
	require.NoError(t, err)
	for _, c := range conns {
		require.NotEqual(t, "open-mcp", c.Source, "there is nothing to connect to")
	}
	require.Error(t, e.svc.ConnectWithToken(ctx, aliceA, "open-mcp", "tok-alice"))
	d, err = e.db.Drops().GetBySlug(ctx, "sales")
	require.NoError(t, err)
	_, err = e.svc.DropSources(ctx, bobP, d)
	require.ErrorIs(t, err, ErrNoSignIn)
}

// A source that stops asking anyone to sign in serves its drops as they are: the queries a member
// published keep running, with no credential, and nobody is asked to do anything.
func TestSourceThatBecomesOpenKeepsItsDropsRunning(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	d := e.publish(t, aliceP, "sales", "whoami")
	e.liveDeploy(t, d)
	in := e.mcpInput("company-mcp")
	in.Config = []byte(strings.Replace(string(in.Config), `"auth":"token"`, `"auth":"none","allow":"readonly"`, 1))
	_, _, err := e.svc.UpdateSource(ctx, admin, e.src.ID, in)
	require.NoError(t, err)
	e.svc.WaitRechecks()
	state, reason := e.state(t, d)
	require.Equal(t, store.QueryApproved, state, reason)
}

// A member's confirmations were for the server the source named then: moving the source to another
// server forgets them.
func TestMovedSourceForgetsConfirmations(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	d := e.publish(t, aliceP, "sales", "whoami")
	qs, err := e.db.Connectors().ServedByDrop(ctx, d.ID)
	require.NoError(t, err)
	require.NoError(t, e.db.Connectors().PutConsents(ctx, d.ID, "ALICE", []store.ConsentKey{{SourceID: qs[0].SourceID, SQLHash: qs[0].SQLHash}}, T))

	in := e.mcpInput("company-mcp")
	in.Config = []byte(strings.Replace(string(in.Config), "/mcp\"", "/mcp/other\"", 1))
	_, _, err = e.svc.UpdateSource(ctx, admin, e.src.ID, in)
	require.NoError(t, err)
	got, err := e.db.Connectors().QueryConsents(ctx, d.ID)
	require.NoError(t, err)
	require.Empty(t, got)
}

// Connecting and disconnecting clear the answers cached for that member's connection, and nobody
// else's.
func TestConnectionChangesClearOnlyThatMembersAnswers(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	var got []connector.Invalidation
	e.svc.Invalidate = func(_ context.Context, inv connector.Invalidation) error {
		got = append(got, inv)
		return nil
	}
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	require.NoError(t, e.svc.Disconnect(ctx, aliceA, "company-mcp"))
	want := connector.Invalidation{SourceID: e.src.ID, Member: "ALICE"}
	require.Equal(t, []connector.Invalidation{want, want}, got)
}

// A registered serving hook runs after the built-in re-check, once per change of what a drop serves:
// by the time it runs, a call the source no longer allows is already blocked.
func TestServingHooksRunAfterTheRecheck(t *testing.T) {
	e := newMCPEnv(t)
	d := e.publish(t, aliceP, "sales", "whoami")
	e.liveDeploy(t, d)
	in := e.mcpInput("company-mcp", "sales_by_day")
	in.Config = []byte(strings.Replace(string(in.Config), `"auth":"token"`, `"auth":"token","allow":"listed"`, 1))
	_, _, err := e.svc.UpdateSource(context.Background(), admin, e.src.ID, in)
	require.NoError(t, err)
	e.svc.WaitRechecks()
	// Approved again behind the re-check's back: only a re-check that runs before the hook blocks it.
	qs, err := e.db.Connectors().ServedByDrop(context.Background(), d.ID)
	require.NoError(t, err)
	require.Len(t, qs, 1)
	require.NoError(t, e.db.Connectors().SetApproval(context.Background(), &store.QueryApproval{DropID: d.ID, SourceID: qs[0].SourceID, SQLHash: qs[0].SQLHash,
		State: store.QueryApproved, FirstName: qs[0].Name, DecidedAt: T}))
	saw := make(chan string, 1)
	n := len(servingHooks)
	RegisterServingHook(func(ctx context.Context, s *Service, dropID string) {
		qs, err := s.Store.Connectors().ServedByDrop(ctx, dropID)
		if err == nil && len(qs) == 1 {
			saw <- qs[0].State
			return
		}
		saw <- "unread"
	})
	t.Cleanup(func() { servingHooks = servingHooks[:n] })
	e.svc.ServingChanged(d.ID)
	e.svc.WaitRechecks()
	require.Equal(t, store.QueryBlocked, <-saw)
}
