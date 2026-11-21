package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind/mcptest"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

// mcpEnv is a connector environment with a test MCP server, the client over it, and the admin
// connected to a source named company-mcp that allows two tools.
type mcpEnv struct {
	*connEnv
	srv *mcptest.Server
	c   *mcpkind.Client
	src *store.ConnectorSource
}

var (
	adminA = admin
	aliceA = Actor{Kind: obs.ActorUser, UserID: "ALICE", Source: obs.SourceAPI}
	bobA   = Actor{Kind: obs.ActorUser, UserID: "BOB", Source: obs.SourceAPI}
	adminP = auth.Principal{UserID: "ADMIN", Email: "admin@example.com", Admin: true}
	aliceP = auth.Principal{UserID: "ALICE", Email: "alice@example.com"}
	bobP   = auth.Principal{UserID: "BOB", Email: "bob@example.com"}
)

func newMCPEnv(t *testing.T) *mcpEnv {
	t.Helper()
	e := &mcpEnv{connEnv: newConnEnv(t), srv: mcptest.New()}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.srv.Handler().ServeHTTP(w, r) }))
	t.Cleanup(hs.Close)
	e.srv.Base = hs.URL
	hs.Config.Handler = e.srv.Handler()
	e.c = &mcpkind.Client{Store: e.db, Sealer: e.rt.Sealer(), Now: e.svc.Now, AllowHTTP: true, OnLost: e.svc.ConnectionLost}
	mcpkind.Setup(mcpkind.Options{Client: e.c, PublicURL: "https://dropshelf.example.com", AllowHTTP: true})
	t.Cleanup(func() { mcpkind.Setup(mcpkind.Options{}) })
	e.svc.MCP, e.svc.PublicURL = e.c, "https://dropshelf.example.com"
	for token, subject := range map[string]string{"tok-admin": "admin", "tok-alice": "alice", "tok-bob": "bob"} {
		e.srv.AddToken(token, subject)
	}
	ctx := context.Background()
	src, err := e.svc.CreateSource(ctx, admin, e.mcpInput("company-mcp"))
	require.NoError(t, err)
	require.NoError(t, e.svc.ConnectWithToken(ctx, adminA, "company-mcp", "tok-admin"))
	in := e.mcpInput("company-mcp", "sales_by_day", "whoami")
	src, _, err = e.svc.UpdateSource(ctx, admin, src.ID, in)
	require.NoError(t, err)
	e.src = src
	return e
}

func (e *mcpEnv) mcpInput(name string, tools ...string) SourceInput {
	if tools == nil {
		tools = []string{}
	}
	cfg, _ := json.Marshal(map[string]any{"url": e.srv.URL(), "auth": "token", "tools": tools})
	return SourceInput{Name: name, Driver: mcpkind.Driver, Config: cfg}
}

// publish records a version of a new drop owned by owner with one call, as a deploy would.
func (e *mcpEnv) publish(t *testing.T, owner auth.Principal, slug, tool string) *store.Drop {
	t.Helper()
	return e.publishFile(t, owner, slug, "queries:\n  q: { source: company-mcp, tool: "+tool+" }\n")
}

// publishFile is publish for a queries file of the caller's own.
func (e *mcpEnv) publishFile(t *testing.T, owner auth.Principal, slug, file string) *store.Drop {
	t.Helper()
	ctx := context.Background()
	d := e.drop(t, owner.UserID, slug)
	checker := &connector.Checker{Store: e.db, Runtime: e.rt}
	qs, err := checker.Check(ctx, owner, d.ID, d.Visibility, []byte(file))
	require.NoError(t, err)
	dep := &store.Deploy{ID: ulid.Make().String(), DropID: d.ID, Status: store.DeployReady, Source: "api", CreatedBy: owner.UserID, CreatedAt: T}
	require.NoError(t, e.db.Deploys().Create(ctx, dep))
	require.NoError(t, e.db.Tx(ctx, func(tx store.Store) error {
		_, err := checker.Record(ctx, tx, d.ID, dep.ID, owner.UserID, qs, T)
		return err
	}))
	return d
}

// liveDeploy makes the drop's one recorded version its live one, as going live does.
func (e *mcpEnv) liveDeploy(t *testing.T, d *store.Drop) string {
	t.Helper()
	ctx := context.Background()
	deps, err := e.db.Deploys().ListByDrop(ctx, d.ID)
	require.NoError(t, err)
	require.NotEmpty(t, deps)
	_, err = e.db.Drops().SetCurrentDeploy(ctx, d.ID, deps[0].ID, nil, T)
	require.NoError(t, err)
	return deps[0].ID
}

func (e *mcpEnv) state(t *testing.T, d *store.Drop) (state, reason string) {
	t.Helper()
	qs, err := e.db.Connectors().ServedByDrop(context.Background(), d.ID)
	require.NoError(t, err)
	require.Len(t, qs, 1)
	return qs[0].State, qs[0].Reason
}

func TestMCPSourceCreateAndRefuseGrants(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.Equal(t, "mcp", e.src.Kind)
	require.Nil(t, e.src.SecretSealed, "an MCP source keeps no credential unless it has a client secret")

	in := e.mcpInput("with-grants")
	in.Grants = []store.SourceGrant{{Kind: store.GrantEveryone, All: true}}
	_, err := e.svc.CreateSource(ctx, admin, in)
	var ie *InputError
	require.True(t, errors.As(err, &ie), "got %v", err)
	require.Contains(t, ie.Error(), "grants")

	_, err = e.svc.CreateSource(ctx, admin, e.mcpInput("eager", "whoami"))
	require.True(t, errors.As(err, &ie), "got %v", err)
	require.Contains(t, ie.Error(), "connect", "tools are chosen once the admin has connected and can see them")
}

func TestToolsThatCannotBeAllowed(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	var ie *InputError
	_, _, err := e.svc.UpdateSource(ctx, admin, e.src.ID, e.mcpInput("company-mcp", "whoami", "create_note"))
	require.True(t, errors.As(err, &ie), "got %v", err)
	require.Contains(t, ie.Error(), "create_note")
	_, _, err = e.svc.UpdateSource(ctx, admin, e.src.ID, e.mcpInput("company-mcp", "whoami", "no_such_tool"))
	require.True(t, errors.As(err, &ie), "got %v", err)
	require.Contains(t, ie.Error(), "no_such_tool")
	_, _, err = e.svc.UpdateSource(ctx, admin, e.src.ID, e.mcpInput("company-mcp", "whoami", "unlabelled"))
	require.NoError(t, err, "a tool that says nothing about writing may be allowed: the admin vouches for it")

	// An admin with no connection cannot add tools, and can still take them away.
	_, _, err = e.svc.UpdateSource(ctx, Actor{Kind: admin.Kind, UserID: "ADMIN2", Source: admin.Source}, e.src.ID, e.mcpInput("company-mcp", "whoami", "sales_by_day"))
	require.True(t, errors.As(err, &ie), "got %v", err)
	require.Contains(t, ie.Error(), "connect")
	_, _, err = e.svc.UpdateSource(ctx, Actor{Kind: admin.Kind, UserID: "ADMIN2", Source: admin.Source}, e.src.ID, e.mcpInput("company-mcp", "whoami"))
	require.NoError(t, err)
}

func TestSourceToolsNeedsCallersConnection(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	_, err := e.svc.SourceTools(ctx, aliceP, "company-mcp")
	require.ErrorIs(t, err, connector.ErrNotConnected)
	tools, err := e.svc.SourceTools(ctx, adminP, "company-mcp")
	require.NoError(t, err)
	names := map[string]bool{}
	for _, tl := range tools {
		names[tl.Name] = true
	}
	require.True(t, names["sales_by_day"] && names["create_note"], "an admin sees every tool the server offers, to choose among them")
}

func TestConnectByTokenAndList(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	list, err := e.svc.Connections(ctx, aliceP)
	require.NoError(t, err)
	require.Len(t, list, 1, "every member sees every MCP source")
	require.Equal(t, "company-mcp", list[0].Source)
	require.Equal(t, "", list[0].State)
	require.Equal(t, "token", list[0].Auth)

	require.Error(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "not-a-token"))
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	list, err = e.svc.Connections(ctx, aliceP)
	require.NoError(t, err)
	require.Equal(t, store.ConnConnected, list[0].State)
	require.NotNil(t, list[0].ConnectedAt)

	_, err = e.svc.Connections(ctx, bobP)
	require.NoError(t, err)
	require.ErrorIs(t, e.svc.ConnectWithToken(ctx, aliceA, "no-such-source", "tok-alice"), store.ErrNotFound)
}

func TestRemovingAToolBlocksItsCalls(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	d := e.publish(t, aliceP, "sales", "whoami")
	_, _, err := e.svc.UpdateSource(ctx, admin, e.src.ID, e.mcpInput("company-mcp", "sales_by_day"))
	require.NoError(t, err)
	state, reason := e.state(t, d)
	require.Equal(t, store.QueryBlocked, state)
	require.Contains(t, reason, "whoami")
	_, _, err = e.svc.UpdateSource(ctx, admin, e.src.ID, e.mcpInput("company-mcp", "sales_by_day", "whoami"))
	require.NoError(t, err)
	state, _ = e.state(t, d)
	require.Equal(t, store.QueryApproved, state)
}

func TestDeniedCallStaysDenied(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	d := e.publish(t, aliceP, "sales", "whoami")
	qs, err := e.db.Connectors().ServedByDrop(ctx, d.ID)
	require.NoError(t, err)
	require.NoError(t, e.svc.Deny(ctx, admin, d.ID, e.src.ID, qs[0].SQLHash, "not this one"))
	require.NoError(t, e.svc.Disconnect(ctx, aliceA, "company-mcp"))
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	ap, err := e.db.Connectors().GetApproval(ctx, d.ID, e.src.ID, qs[0].SQLHash)
	require.NoError(t, err)
	require.Equal(t, store.QueryDenied, ap.State, "nothing a member does moves an admin's denial")
}

func TestRunAdHocToolOnCallersConnection(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	_, err := e.svc.RunTool(ctx, aliceP, "company-mcp", "whoami", json.RawMessage(`{}`))
	require.ErrorIs(t, err, connector.ErrNotConnected)
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	out, err := e.svc.RunTool(ctx, aliceP, "company-mcp", "whoami", json.RawMessage(`{}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"subject":"alice"}`, string(out), "run on the caller's own connection, never the admin's")
	_, err = e.svc.RunTool(ctx, aliceP, "company-mcp", "create_note", json.RawMessage(`{}`))
	var ie *InputError
	require.True(t, errors.As(err, &ie), "a tool the source does not allow: %v", err)
}

func TestMCPSourcesAreListedForEveryMember(t *testing.T) {
	e := newMCPEnv(t)
	got, err := e.svc.SourcesFor(context.Background(), bobP, nil)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "company-mcp", got[0].Source.Name)
}

func TestTokenNeverInEvents(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	require.NoError(t, e.svc.Disconnect(ctx, aliceA, "company-mcp"))
	log := e.log.String()
	require.NotContains(t, log, "tok-alice")
	require.NotContains(t, log, "tok-admin")
	names := strings.Join(e.names(t), " ")
	require.Contains(t, names, "connector.connection.create")
	require.Contains(t, names, "connector.connection.delete")
}

// Rotating connectors.secrets reseals members' connections with the first key too, or they would
// stop opening when the old key is dropped.
func TestResealCoversConnections(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	old, err := connector.NewSealer([]string{"0123456789abcdef0123456789abcdef"})
	require.NoError(t, err)
	sealed, err := old.Seal([]byte(`{"accessToken":"tok-alice","static":true}`))
	require.NoError(t, err)
	require.NoError(t, e.db.Connectors().PutConnection(ctx, &store.Connection{SourceID: e.src.ID, UserID: "ALICE", SecretSealed: sealed,
		State: store.ConnConnected, ConnectedAt: T, LastUsedAt: T}))
	_, err = e.svc.Reseal(ctx, admin)
	require.NoError(t, err)
	got, err := e.db.Connectors().GetConnection(ctx, e.src.ID, "ALICE")
	require.NoError(t, err)
	onlyNew, err := connector.NewSealer([]string{"newnewnewnewnewnewnewnewnewnewne"})
	require.NoError(t, err)
	opened, err := onlyNew.Open(got.SecretSealed)
	require.NoError(t, err, "sealed with the first key now")
	require.Contains(t, string(opened), "tok-alice")
	require.NotContains(t, e.log.String(), "tok-alice")
}

// An admin points a source at another address. Tokens members were given for the old server must
// never be sent to the new one, and tools trusted on the old one say nothing about the new: every
// connection is dropped and the tools are cleared; each visitor connects to the new server.
func TestChangingASourcesAddressDropsItsConnections(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	e.publish(t, aliceP, "sales", "whoami")

	var mu sync.Mutex
	var seen []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	defer other.Close()
	moved, _ := json.Marshal(map[string]any{"url": other.URL + "/mcp", "auth": "token", "tools": []string{"sales_by_day", "whoami"}})
	_, _, err := e.svc.UpdateSource(ctx, admin, e.src.ID, SourceInput{Name: "company-mcp", Driver: mcpkind.Driver, Config: moved})
	var ie *InputError
	require.True(t, errors.As(err, &ie), "an address and tools cannot change together: %v", err)
	require.Contains(t, ie.Error(), "tools")

	moved, _ = json.Marshal(map[string]any{"url": other.URL + "/mcp", "auth": "token", "tools": []string{}})
	src, _, err := e.svc.UpdateSource(ctx, admin, e.src.ID, SourceInput{Name: "company-mcp", Driver: mcpkind.Driver, Config: moved})
	require.NoError(t, err)
	cfg, err := mcpkind.StoredConfig(src.Config)
	require.NoError(t, err)
	require.Empty(t, cfg.Tools)
	n, err := e.db.Connectors().CountConnections(ctx, e.src.ID)
	require.NoError(t, err)
	require.Zero(t, n, "every member's connection to the old address is gone")

	_, err = e.c.Call(ctx, src, "ALICE", "whoami", json.RawMessage(`{}`), 1<<20)
	require.ErrorIs(t, err, connector.ErrNotConnected)
	_, err = e.svc.SourceTools(ctx, adminP, "company-mcp")
	require.ErrorIs(t, err, connector.ErrNotConnected, "the cached list of the old server's tools is gone too")
	mu.Lock()
	defer mu.Unlock()
	require.Empty(t, seen, "no request, and so no token, reached the new address")
}

// A lookup that fails says nothing about the member: it must not block their calls.
func TestATransientFailureDoesNotBlock(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.ConnectWithToken(ctx, aliceA, "company-mcp", "tok-alice"))
	d := e.publish(t, aliceP, "sales", "whoami")
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_, err := e.svc.recheck(cctx, admin, e.src.ID, "", nil)
	require.Error(t, err)
	state, _ := e.state(t, d)
	require.Equal(t, store.QueryApproved, state)
}
