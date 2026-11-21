package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind/mcptest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// callFixture is a published drop, a test MCP server, a source over it, and the fixture's owner U
// connected to it as "owner".
type callFixture struct {
	*fixture
	srv *mcptest.Server
	src *store.ConnectorSource
	c   *mcpkind.Client
}

func newCallFixture(t *testing.T) *callFixture {
	t.Helper()
	f := newFixture(t, nil, 5<<20).withPlatform(true)
	f.publish(t, "dash", map[string]string{"index.html": ""})
	srv := mcptest.New()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { srv.Handler().ServeHTTP(w, r) }))
	t.Cleanup(hs.Close)
	srv.Base = hs.URL
	hs.Config.Handler = srv.Handler()
	rt, err := connector.NewRuntime(connector.RuntimeConfig{CacheBytes: 1 << 20, RunsPerMinutePerDrop: 1000, Secrets: []string{"0123456789abcdef0123456789abcdef"}},
		f.st.Connectors(), f.nowFn, nil, nil)
	require.NoError(t, err)
	t.Cleanup(rt.Close)
	f.plat.Connectors = rt
	c := &mcpkind.Client{Store: f.st, Sealer: rt.Sealer(), Now: f.nowFn, AllowHTTP: true}
	mcpkind.Setup(mcpkind.Options{Client: c, PublicURL: "https://dropshelf.example.com", AllowHTTP: true})
	t.Cleanup(func() { mcpkind.Setup(mcpkind.Options{}) })
	cfg, err := json.Marshal(mcpkind.Config{URL: srv.URL(), Auth: mcpkind.AuthToken, Tools: []string{"sales_by_day", "whoami", "words", "slow", "big", "fails"}})
	require.NoError(t, err)
	src := &store.ConnectorSource{ID: ulid.Make().String(), Name: "company-mcp", Kind: "mcp", Driver: mcpkind.Driver, Config: cfg,
		CacheDefault: 15 * time.Minute, CacheMin: time.Minute, Timeout: 5 * time.Second, MaxRows: 1, MaxBytes: 1 << 20, MaxConcurrent: 2,
		CreatedBy: "U", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Connectors().CreateSource(context.Background(), src))
	cf := &callFixture{fixture: f, srv: srv, src: src, c: c}
	cf.connect("U", "owner")
	return cf
}

func (f *callFixture) connect(userID, subject string) {
	f.t.Helper()
	f.srv.AddToken("tok-"+subject, subject)
	require.NoError(f.t, f.c.UseToken(context.Background(), f.src, userID, "tok-"+subject))
}

// call stores an approved call on the live version, bound to no one, as publishing does.
func (f *callFixture) call(name, tool, args string, params ...connector.Param) {
	f.t.Helper()
	ctx := context.Background()
	if params == nil {
		params = []connector.Param{}
	}
	uses, err := mcpkind.Scan(json.RawMessage(args), params)
	require.NoError(f.t, err)
	raw, err := json.Marshal(params)
	require.NoError(f.t, err)
	hash := mcpkind.Hash(f.src.ID, tool, json.RawMessage(args), params)
	require.NoError(f.t, f.st.Connectors().PutDeployQueries(ctx, f.live.ID, []store.DropQuery{{Name: name, SourceID: f.src.ID, Tool: tool,
		Args: json.RawMessage(args), SQLHash: hash, Params: raw, ViewerParams: uses.Viewer, BoundTo: []store.GrantRef{}}}))
	_, err = f.st.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: hash,
		State: store.QueryApproved, FirstName: name, DecidedAt: f.now})
	require.NoError(f.t, err)
}

// setState puts the call named name in an approval state.
func (f *callFixture) setState(name, state, reason string) {
	f.t.Helper()
	ctx := context.Background()
	q, err := f.st.Connectors().DeployQuery(ctx, f.live.ID, name)
	require.NoError(f.t, err)
	prior := ""
	if state == store.QueryBlocked {
		prior = store.QueryApproved
	}
	require.NoError(f.t, f.st.Connectors().SetApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: q.SQLHash,
		State: state, PriorState: prior, Reason: reason, FirstName: name, DecidedAt: f.now}))
}

func (f *callFixture) block(name, reason string) { f.setState(name, store.QueryBlocked, reason) }

func (f *callFixture) get(path, user string) *httptest.ResponseRecorder {
	return f.platform("GET", "dash", "/_dropshelf/connect/company-mcp/"+path, user, "", nil)
}

func problemOf(t *testing.T, rr *httptest.ResponseRecorder) (code, detail string) {
	t.Helper()
	var p struct{ Code, Detail string }
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p), rr.Body.String())
	return p.Code, p.Detail
}

// A visitor's call runs on their own connection, and the answer says so.
func TestRunCallOwnAccess(t *testing.T) {
	f := newCallFixture(t)
	f.connect("ALICE", "alice")
	f.call("by_day", "sales_by_day", `{"day":"{{day}}","op":"{{op}}"}`,
		connector.Param{Name: "day", Type: connector.ParamDate}, connector.Param{Name: "op", Type: connector.ParamEnum, Values: []string{"equals", "notEquals"}})
	rr := f.get("by_day?day=2026-11-01&op=equals", "ALICE")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var ans struct {
		Result struct {
			Rows  []map[string]any  `json:"rows"`
			Asked map[string]string `json:"asked"`
			As    string            `json:"as"`
		} `json:"result"`
		Access      string    `json:"access"`
		FetchedAt   time.Time `json:"fetchedAt"`
		CachedUntil time.Time `json:"cachedUntil"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &ans), rr.Body.String())
	require.Len(t, ans.Result.Rows, 2)
	require.Equal(t, map[string]string{"day": "2026-11-01", "op": "equals"}, ans.Result.Asked)
	require.Equal(t, "alice", ans.Result.As, "the call ran on the visitor's own connection")
	require.Equal(t, "viewer", ans.Access)
	require.False(t, ans.FetchedAt.IsZero())
	require.True(t, ans.CachedUntil.After(ans.FetchedAt))
}

// Each visitor gets the answer of their own connection, cached for them alone.
func TestEachViewerGetsTheirOwnCachedAnswer(t *testing.T) {
	f := newCallFixture(t)
	f.connect("ALICE", "alice")
	f.connect("BOB", "bob")
	f.call("me", "whoami", `{}`)
	for _, v := range []struct{ user, subject string }{{"ALICE", "alice"}, {"BOB", "bob"}, {"ALICE", "alice"}, {"BOB", "bob"}} {
		rr := f.get("me", v.user)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		require.Contains(t, rr.Body.String(), `"result":{"subject":"`+v.subject+`"}`)
	}
	require.Equal(t, 2, f.srv.Calls("whoami"), "one call per visitor, each then cached")
}

// A visitor who is not signed in is asked to sign in, and gets nobody's answer.
func TestAnonymousVisitorGetsNoMembersAnswer(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	rr := f.get("me", "")
	require.Equal(t, http.StatusUnauthorized, rr.Code, "the drop host asks a visitor to sign in before any call: "+rr.Body.String())
	require.NotContains(t, rr.Body.String(), "owner")
	require.Zero(t, f.srv.Calls("whoami"))
}

func TestRunCallViewerParamCachedPerVisitor(t *testing.T) {
	f := newCallFixture(t)
	f.connect("ALICE", "alice")
	f.connect("BOB", "bob")
	f.call("mine", "sales_by_day", `{"day":"{{viewer_email}}"}`)
	for user, email := range map[string]string{"ALICE": "alice@example.com", "BOB": "bob@example.com"} {
		rr := f.get("mine", user)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		require.Contains(t, rr.Body.String(), `"day":"`+email+`"`, "each visitor's own value reaches the tool")
	}
	require.Equal(t, 2, f.srv.Calls("sales_by_day"), "a call that names the visitor is answered per visitor")
}

func TestRunCallBadParameter(t *testing.T) {
	f := newCallFixture(t)
	f.call("by_day", "sales_by_day", `{"op":"{{op}}"}`, connector.Param{Name: "op", Type: connector.ParamEnum, Values: []string{"equals", "notEquals"}})
	for q, name := range map[string]string{"op=contains": "op", "": "op", "op=equals&x=1": "x", "op=equals&viewer_email=a%40b": "viewer_email"} {
		rr := f.get("by_day?"+q, "ALICE")
		require.Equal(t, http.StatusBadRequest, rr.Code, q)
		code, detail := problemOf(t, rr)
		require.Equal(t, "bad_parameter", code, q)
		require.Contains(t, detail, name, q)
	}
	require.Zero(t, f.srv.Calls("sales_by_day"), "a refused value never reaches the tool")
}

func TestRunTooLarge(t *testing.T) {
	f := newCallFixture(t)
	f.connect("ALICE", "alice")
	f.src.MaxBytes, f.src.UpdatedAt = 1000, f.now.Add(time.Second)
	require.NoError(t, f.st.Connectors().UpdateSource(context.Background(), f.src))
	f.call("big", "big", `{"n":5000}`)
	for range 2 {
		rr := f.get("big", "ALICE")
		require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
		code, _ := problemOf(t, rr)
		require.Equal(t, "too_large", code)
	}
	require.Equal(t, 2, f.srv.Calls("big"), "an answer over the limit is not cached")
}

func TestRunToolError(t *testing.T) {
	f := newCallFixture(t)
	f.connect("ALICE", "alice")
	f.call("fails", "fails", `{}`)
	rr := f.get("fails", "ALICE")
	require.Equal(t, http.StatusBadGateway, rr.Code)
	code, detail := problemOf(t, rr)
	require.Equal(t, "tool_error", code)
	require.NotContains(t, detail, "the warehouse is closed", "a visitor is not told the tool's words")
	rr = f.platformOnVersion("GET", "dash", f.live.Version, "/_dropshelf/connect/company-mcp/fails", "U", "", nil)
	require.Equal(t, http.StatusBadGateway, rr.Code)
	_, detail = problemOf(t, rr)
	require.Contains(t, detail, "the warehouse is closed", "a manager on the preview address is")
}

func TestRunTimeout(t *testing.T) {
	f := newCallFixture(t)
	f.connect("ALICE", "alice")
	f.src.Timeout, f.src.UpdatedAt = 200*time.Millisecond, f.now.Add(time.Second)
	require.NoError(t, f.st.Connectors().UpdateSource(context.Background(), f.src))
	f.call("slow", "slow", `{}`)
	rr := f.get("slow", "ALICE")
	require.Equal(t, http.StatusGatewayTimeout, rr.Code, rr.Body.String())
	code, _ := problemOf(t, rr)
	require.Equal(t, "timeout", code)
}

// The refusals a statement already had keep their status and gain a code a page can branch on.
func TestSQLRefusalsKeepStatusAndGainCode(t *testing.T) {
	f, src := connectFixture(t)
	f.query(t, f.live.ID, src, "p", "SELECT 1 AS one", store.QueryPending)
	f.query(t, f.live.ID, src, "d", "SELECT 2 AS two", store.QueryDenied)
	f.query(t, f.live.ID, src, "b", "SELECT 3 AS three", store.QueryBlocked)
	f.query(t, f.live.ID, src, "ok", "SELECT :n::int AS n", store.QueryApproved, connector.Param{Name: "n", Type: connector.ParamInt})
	for path, want := range map[string]struct {
		status int
		code   string
	}{"p": {403, "pending"}, "d": {403, "denied"}, "b": {403, "blocked"}, "ok?n=x": {400, "bad_parameter"}} {
		rr := f.platform("GET", "dash", "/_dropshelf/connect/sales/"+path, "ALICE", "", nil)
		require.Equal(t, want.status, rr.Code, path)
		code, _ := problemOf(t, rr)
		require.Equal(t, want.code, code, path)
	}
	f.plat.Runner = stubRunner{err: connector.ErrBusy}
	rr := f.platform("GET", "dash", "/_dropshelf/connect/sales/ok?n=1", "ALICE", "", nil)
	require.Equal(t, http.StatusServiceUnavailable, rr.Code)
	code, _ := problemOf(t, rr)
	require.Equal(t, "busy", code)
	rr = f.platform("GET", "dash", "/_dropshelf/connect/sales/ok?n=1", "ALICE", "", nil)
	require.NotContains(t, rr.Body.String(), `"access"`)
}

func accessOf(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var a struct{ Access string }
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &a), rr.Body.String())
	return a.Access
}

func TestOwnAccessNeedsConnection(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	rr := f.get("me", "ALICE")
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	code, detail := problemOf(t, rr)
	require.Equal(t, "connect_required", code)
	require.Contains(t, detail, "company-mcp")
	require.Zero(t, f.srv.Calls("whoami"), "nobody else's access is used in its place")
}

func TestOwnAccessNeedsReauth(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	f.connect("ALICE", "alice")
	f.connect("BOB", "bob")
	f.srv.Revoke("alice")
	rr := f.get("me", "ALICE")
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	code, _ := problemOf(t, rr)
	require.Equal(t, "reconnect_required", code)
	rr = f.get("me", "BOB")
	require.Equal(t, http.StatusOK, rr.Code, "one visitor's lost connection is theirs alone")
}

// A call blocked because its tool is no longer allowed is blocked for everyone, and one an admin
// denied or that waits for one is not a visitor's to run either.
func TestOwnAccessDoesNotRunWhatTheSourceForbids(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	f.connect("ALICE", "alice")
	cfg, err := json.Marshal(mcpkind.Config{URL: f.srv.URL(), Auth: mcpkind.AuthToken, Tools: []string{"sales_by_day"}})
	require.NoError(t, err)
	f.src.Config, f.src.UpdatedAt = cfg, f.now.Add(time.Second)
	require.NoError(t, f.st.Connectors().UpdateSource(context.Background(), f.src))
	f.block("me", "calls tool whoami, which source company-mcp no longer allows")
	rr := f.get("me", "ALICE")
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	require.Zero(t, f.srv.Calls("whoami"))

	f.setState("me", store.QueryDenied, "no")
	rr = f.get("me", "ALICE")
	require.Equal(t, http.StatusForbidden, rr.Code)
	code, _ := problemOf(t, rr)
	require.Equal(t, "denied", code)
}

// A stored call may carry a member binding and a member's confirmation from an older version of the
// data. Neither serves anyone else.
func TestOldPublisherBindingIsIgnored(t *testing.T) {
	f := newCallFixture(t)
	ctx := context.Background()
	hash := mcpkind.Hash(f.src.ID, "whoami", json.RawMessage(`{}`), []connector.Param{})
	require.NoError(t, f.st.Connectors().PutDeployQueries(ctx, f.live.ID, []store.DropQuery{{Name: "me", SourceID: f.src.ID, Tool: "whoami",
		Args: json.RawMessage(`{}`), SQLHash: hash, Params: json.RawMessage(`[]`), ViewerParams: []string{}, BoundTo: []store.GrantRef{{Kind: store.GrantMember, Value: "U"}}}}))
	_, err := f.st.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: f.src.ID, SQLHash: hash, State: store.QueryApproved, FirstName: "me", DecidedAt: f.now})
	require.NoError(t, err)
	require.NoError(t, f.st.Connectors().PutConsents(ctx, f.drop.ID, "U", []store.ConsentKey{{SourceID: f.src.ID, SQLHash: hash}}, f.now))

	rr := f.get("me", "BOB")
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	code, _ := problemOf(t, rr)
	require.Equal(t, "connect_required", code)
	require.Zero(t, f.srv.Calls("whoami"), "the publisher's connection serves nobody else")
	f.connect("BOB", "bob")
	rr = f.get("me", "BOB")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"subject":"bob"`)
}

// A resolver may answer another member's connection; the run then uses it, and the answer carries
// that resolver's word.
func TestResolverCanRunOnAnotherMember(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	connector.RegisterAccess(func(_ context.Context, _ store.Store, c connector.Call) (connector.RunAs, error) {
		return connector.RunAs{Member: "U", Access: "other"}, nil
	})
	t.Cleanup(func() { connector.RegisterAccess(nil) })
	rr := f.get("me", "BOB")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"subject":"owner"`)
	require.Equal(t, "other", accessOf(t, rr))
}

// A call that waits for an admin is not a visitor's to run on their own connection.
func TestOwnAccessDoesNotRunWhatAwaitsApproval(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	f.connect("ALICE", "alice")
	f.setState("me", store.QueryPending, "")
	rr := f.get("me", "ALICE")
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	code, _ := problemOf(t, rr)
	require.Equal(t, "pending", code)
	require.Zero(t, f.srv.Calls("whoami"))
}

// A manager on a preview may run what waits for an admin, on their own connection.
func TestPreviewRunsOnTheManagersOwnConnection(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	f.setState("me", store.QueryPending, "")
	rr := f.platformOnVersion("GET", "dash", f.live.Version, "/_dropshelf/connect/company-mcp/me", "U", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"subject":"owner"`)
}

// A source saved with an access mode this build does not have runs every call on the visitor's own
// connection, as every source does.
func TestUnknownAccessModeRunsOnTheVisitorsOwn(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	cfg, err := json.Marshal(mcpkind.Config{URL: f.srv.URL(), Auth: mcpkind.AuthToken, Tools: []string{"whoami"}, Access: "a-mode-this-build-lacks"})
	require.NoError(t, err)
	f.src.Config, f.src.UpdatedAt = cfg, f.now.Add(time.Second)
	require.NoError(t, f.st.Connectors().UpdateSource(context.Background(), f.src))

	rr := f.get("me", "BOB")
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	code, _ := problemOf(t, rr)
	require.Equal(t, "connect_required", code)
	require.Zero(t, f.srv.Calls("whoami"))

	f.connect("ALICE", "alice")
	rr = f.get("me", "ALICE")
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"subject":"alice"`)
	require.Equal(t, "viewer", accessOf(t, rr))
}

// An admin unticks a tool. The re-check that marks its calls blocked may not have run yet, or may
// have failed: the run itself must not call a tool the source no longer allows, on anyone's connection.
func TestRunHoldsACallToTheSourcesToolList(t *testing.T) {
	f := newCallFixture(t)
	f.call("me", "whoami", `{}`)
	f.connect("ALICE", "alice")
	cfg, err := json.Marshal(mcpkind.Config{URL: f.srv.URL(), Auth: mcpkind.AuthToken, Tools: []string{"sales_by_day"}})
	require.NoError(t, err)
	f.src.Config, f.src.UpdatedAt = cfg, f.now.Add(time.Second)
	require.NoError(t, f.st.Connectors().UpdateSource(context.Background(), f.src))
	for _, who := range []string{"BOB", "ALICE"} {
		rr := f.get("me", who)
		require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
		code, _ := problemOf(t, rr)
		require.Equal(t, "blocked", code, who)
	}
	require.Zero(t, f.srv.Calls("whoami"))
}

// loose stores an approved call on the live version of a source of its own, bound to no one.
func (f *callFixture) loose(source *store.ConnectorSource, name, tool string) {
	f.t.Helper()
	ctx := context.Background()
	hash := mcpkind.Hash(source.ID, tool, json.RawMessage(`{}`), []connector.Param{})
	require.NoError(f.t, f.st.Connectors().PutDeployQueries(ctx, f.live.ID, []store.DropQuery{{Name: name, SourceID: source.ID, Tool: tool,
		Args: json.RawMessage(`{}`), SQLHash: hash, Params: json.RawMessage(`[]`), ViewerParams: []string{}, BoundTo: []store.GrantRef{}}}))
	_, err := f.st.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: source.ID, SQLHash: hash,
		State: store.QueryApproved, FirstName: name, DecidedAt: f.now})
	require.NoError(f.t, err)
}

func (f *callFixture) source(name string, cfg mcpkind.Config) *store.ConnectorSource {
	f.t.Helper()
	raw, err := json.Marshal(cfg)
	require.NoError(f.t, err)
	src := &store.ConnectorSource{ID: ulid.Make().String(), Name: name, Kind: "mcp", Driver: mcpkind.Driver, Config: raw,
		CacheDefault: 15 * time.Minute, CacheMin: time.Minute, Timeout: 5 * time.Second, MaxRows: 1, MaxBytes: 1 << 20, MaxConcurrent: 2,
		CreatedBy: "U", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(f.t, f.st.Connectors().CreateSource(context.Background(), src))
	return src
}

// A server that asks nobody to sign in answers every visitor the same, with no credential and with
// nobody connected to it.
func TestOpenServerRunsForEveryVisitor(t *testing.T) {
	f := newCallFixture(t)
	f.srv.Open = true
	open := f.source("open-mcp", mcpkind.Config{URL: f.srv.URL(), Auth: mcpkind.AuthNone, Tools: []string{}})
	f.loose(open, "me", "whoami")
	before := len(f.srv.Requests()) // the fixture's own connection to its other source
	for _, who := range []string{"BOB", "ALICE"} {
		rr := f.platform("GET", "dash", "/_dropshelf/connect/open-mcp/me", who, "", nil)
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		require.Contains(t, rr.Body.String(), `"subject":"anyone"`)
		require.Equal(t, "none", accessOf(t, rr))
	}
	require.Equal(t, 1, f.srv.Calls("whoami"), "one answer, shared")
	for _, r := range f.srv.Requests()[before:] {
		require.Empty(t, r.Authorization)
	}
}

// A source that takes every read-only tool does not run one that says it writes, whatever a drop's
// stored query names.
func TestReadOnlySourceRefusesAWritingToolAtRun(t *testing.T) {
	f := newCallFixture(t)
	any := f.source("any-read", mcpkind.Config{URL: f.srv.URL(), Auth: mcpkind.AuthToken, Tools: []string{}})
	require.NoError(t, f.c.UseToken(context.Background(), any, "U", "tok-owner"))
	ctx := context.Background()
	hash := mcpkind.Hash(any.ID, "create_note", json.RawMessage(`{}`), []connector.Param{})
	require.NoError(t, f.st.Connectors().PutDeployQueries(ctx, f.live.ID, []store.DropQuery{{Name: "note", SourceID: any.ID, Tool: "create_note",
		Args: json.RawMessage(`{}`), SQLHash: hash, Params: json.RawMessage(`[]`), ViewerParams: []string{}, BoundTo: []store.GrantRef{{Kind: store.GrantMember, Value: "U"}}}}))
	_, err := f.st.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: any.ID, SQLHash: hash, State: store.QueryApproved, FirstName: "note", DecidedAt: f.now})
	require.NoError(t, err)
	require.NoError(t, f.st.Connectors().PutConsents(ctx, f.drop.ID, "U", []store.ConsentKey{{SourceID: any.ID, SQLHash: hash}}, f.now))
	rr := f.platform("GET", "dash", "/_dropshelf/connect/any-read/note", "U", "", nil)
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	code, _ := problemOf(t, rr)
	require.Equal(t, "blocked", code)
	require.Zero(t, f.srv.Calls("create_note"))
}
