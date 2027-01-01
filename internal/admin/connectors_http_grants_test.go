package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

func pathScope(entries ...string) []store.ScopeEntry {
	out := []store.ScopeEntry{}
	for i := 0; i+1 < len(entries); i += 2 {
		out = append(out, store.ScopeEntry{Method: entries[i], Path: entries[i+1]})
	}
	return out
}

// httpSource is a source over the test API with these grants.
func (e *httpEnv) httpSource(t *testing.T, name string, grants ...store.SourceGrant) *store.ConnectorSource {
	t.Helper()
	in := httpInput(name, e.api.URL, nil)
	in.Grants = grants
	src, err := e.svc.CreateSource(context.Background(), admin, in)
	require.NoError(t, err)
	return src
}

// serveCall gives a new drop a live version with one approved call on src, checked and bound as a
// publish by w would, and returns the drop and the call's hash.
func (e *httpEnv) serveCall(t *testing.T, src *store.ConnectorSource, slug string, w connector.Who, method, path string) (*store.Drop, store.DropQuery) {
	t.Helper()
	ctx := context.Background()
	now, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	k, err := connector.KindOf(now)
	require.NoError(t, err)
	q, err := k.Check(ctx, nil, connector.CheckInput{Principal: auth.Principal{UserID: "ALICE", Email: w.Email, Admin: w.Admin}, Who: w, DropID: "-",
		Visibility: store.VisibilityRestricted, Source: now, Def: connector.QueryDef{Name: "q", Source: now.Name, HTTP: &connector.HTTPDef{Method: method, Path: path}}})
	require.NoError(t, err)
	d := &store.Drop{Type: store.TypeSite, ID: ulid.Make().String(), Slug: slug, OwnerID: "ALICE", Visibility: store.VisibilityRestricted, CreatedAt: T, UpdatedAt: T}
	require.NoError(t, e.db.Drops().Create(ctx, d))
	dep := &store.Deploy{ID: ulid.Make().String(), DropID: d.ID, Status: store.DeployReady, Source: "api", CreatedBy: "ALICE", CreatedAt: T}
	require.NoError(t, e.db.Deploys().Create(ctx, dep))
	require.NoError(t, e.db.Connectors().PutDeployQueries(ctx, dep.ID, []store.DropQuery{q}))
	_, err = e.db.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: d.ID, SourceID: src.ID, SQLHash: q.SQLHash, State: store.QueryApproved, FirstName: "q", DecidedAt: T})
	require.NoError(t, err)
	_, err = e.db.Drops().SetCurrentDeploy(ctx, d.ID, dep.ID, d.CurrentDeployID, T)
	require.NoError(t, err)
	return d, q
}

// grantsOf is an update that changes only the grants, at the version src was read at.
func (e *httpEnv) grantsOf(t *testing.T, src *store.ConnectorSource, g ...store.SourceGrant) SourceInput {
	t.Helper()
	now, err := e.db.Connectors().GetSource(context.Background(), src.ID)
	require.NoError(t, err)
	if g == nil {
		g = []store.SourceGrant{} // no grants at all, which nil would read as "keep them"
	}
	return SourceInput{Name: now.Name, Driver: now.Driver, Config: now.Config, Grants: g, GrantsVersion: now.GrantsVersion}
}

var (
	everyoneItems = store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("GET", "/items")}
	bob           = connector.Who{Email: "bob@example.com"}
)

func TestHTTPGrantSave(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src := e.httpSource(t, "api", everyoneItems, store.SourceGrant{Kind: store.GrantEmail, Value: "Bob@Example.com", All: true})
	require.Len(t, src.Grants, 2)
	got, err := e.db.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	byKind := map[string]store.SourceGrant{}
	for _, g := range got.Grants {
		byKind[g.Kind] = g
	}
	require.Equal(t, pathScope("GET", "/items"), byKind[store.GrantEveryone].Scope)
	require.True(t, byKind[store.GrantEmail].All)
	require.Equal(t, "bob@example.com", byKind[store.GrantEmail].Value, "stored canonical, as on any source")

	for want, g := range map[string]store.SourceGrant{
		"names a method and a path": {Kind: store.GrantEveryone, Scope: []store.ScopeEntry{{Schema: "marketing"}}},
		"The method is GET or POST": {Kind: store.GrantEveryone, Scope: pathScope("PUT", "/items")},
		"cannot be used":            {Kind: store.GrantEveryone, Scope: pathScope("GET", "/a/../b")},
	} {
		_, _, err := e.svc.UpdateSource(ctx, admin, src.ID, e.grantsOf(t, src, g))
		require.Contains(t, inputMsg(t, err), want)
	}

	// And the other way: a database's grant names no path.
	db, err := e.svc.CreateSource(ctx, admin, input("warehouse"))
	require.NoError(t, err)
	in := withGrants(db, store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("GET", "/items")})
	_, _, err = e.svc.UpdateSource(ctx, admin, db.ID, in)
	require.Error(t, err)
}

func TestHTTPGrantNarrowedBlocksAndRestores(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src := e.httpSource(t, "api", everyoneItems)
	d, q := e.serveCall(t, src, "board", bob, "GET", "/items")
	before := len(e.sent)

	_, impact, err := e.svc.UpdateSource(ctx, admin, src.ID, e.grantsOf(t, src, store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("GET", "/other")}))
	require.NoError(t, err)
	require.NotNil(t, impact)
	require.Equal(t, 1, impact.Blocked)
	require.Zero(t, impact.Unchecked, "a call is always decided")
	a := e.state(t, d.ID, src.ID, q.SQLHash)
	require.Equal(t, store.QueryBlocked, a.State)
	require.Equal(t, "runs under everyone, which no longer covers GET /items", a.Reason)
	// Its cached answers go with it.
	found := false
	for _, inv := range e.sent[before:] {
		found = found || (inv.SourceID == src.ID && inv.SQLHash == q.SQLHash)
	}
	require.True(t, found, "the blocked call's answers are dropped from the cache")

	_, impact, err = e.svc.UpdateSource(ctx, admin, src.ID, e.grantsOf(t, src, store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("GET", "/other", "GET", "/items")}))
	require.NoError(t, err)
	require.Equal(t, 1, impact.Restored)
	require.Equal(t, store.QueryApproved, e.state(t, d.ID, src.ID, q.SQLHash).State)
}

func TestHTTPGrantsImpact(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src := e.httpSource(t, "api", everyoneItems)
	d, q := e.serveCall(t, src, "board", bob, "GET", "/items")
	impact, err := e.svc.GrantsImpact(ctx, src.ID, []store.SourceGrant{{Kind: store.GrantEveryone, Scope: pathScope("GET", "/other")}})
	require.NoError(t, err)
	require.Equal(t, 1, impact.Blocked, "the dry run says what saving would block")
	require.Equal(t, store.QueryApproved, e.state(t, d.ID, src.ID, q.SQLHash).State, "and writes nothing")
}

func TestHTTPGrantRemoved(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	src := e.httpSource(t, "api", everyoneItems)
	d, q := e.serveCall(t, src, "board", bob, "GET", "/items")
	_, _, err := e.svc.UpdateSource(ctx, admin, src.ID, e.grantsOf(t, src))
	require.NoError(t, err)
	a := e.state(t, d.ID, src.ID, q.SQLHash)
	require.Equal(t, store.QueryBlocked, a.State)
	require.Equal(t, "runs under everyone, which was removed", a.Reason)
}

func TestSourcesForHTTP(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	in := httpInput("api", e.api.URL, map[string]any{"note": "Issues only.", "docs": "https://docs.example.com/api"})
	in.Grants = []store.SourceGrant{{Kind: store.GrantEmail, Value: "bob@example.com", Scope: pathScope("GET", "/items", "POST", "/search")}}
	_, err := e.svc.CreateSource(ctx, admin, in)
	require.NoError(t, err)

	got, err := e.svc.SourcesFor(ctx, auth.Principal{UserID: "BOB", Email: "bob@example.com"}, nil)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "api", got[0].Source.Name)
	require.Equal(t, pathScope("GET", "/items", "POST", "/search"), got[0].Scope.Entries)
	require.Equal(t, e.api.URL, got[0].About.Address)
	require.Equal(t, "Issues only.", got[0].About.Note)
	require.Equal(t, "https://docs.example.com/api", got[0].About.Docs)

	none, err := e.svc.SourcesFor(ctx, auth.Principal{UserID: "ALICE", Email: "alice@example.com"}, nil)
	require.NoError(t, err)
	require.Empty(t, none, "a member no grant names is not offered it")

	all, err := e.svc.SourcesFor(ctx, auth.Principal{UserID: "ADMIN", Email: "admin@example.com", Admin: true}, nil)
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.True(t, all[0].Scope.All)
}

var bobP2 = auth.Principal{UserID: "BOB", Email: "bob@example.com"}

func TestTryGet(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	held := everyoneItems
	held.Policy = "held"
	e.httpSource(t, "api", held)

	ans, err := e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "GET", Path: "/items", Fields: []string{"title"}}, nil)
	require.NoError(t, err, "a GET try runs whatever the grant's policy, as a try of a statement does")
	require.JSONEq(t, `{"result":[{"title":"first"},{"title":"second"},{"title":"third"}]}`, string(ans.Body))
	require.Equal(t, "Bearer "+httpToken, e.api.Last().Header.Get("Authorization"))

	_, err = e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "GET", Path: "/wrapped"}, nil)
	var ce *connector.CheckError
	require.ErrorAs(t, err, &ce)
	require.Contains(t, ce.Msg, "calls GET /wrapped, which your grants on source api do not cover; they cover GET /items")

	_, err = e.svc.RunAdHocCall(ctx, tryActor(auth.Principal{UserID: "ALICE", Email: "alice@example.com"}), auth.Principal{UserID: "ALICE", Email: "alice@example.com"}, nil, "nope", connector.HTTPDef{Method: "GET", Path: "/items"}, nil)
	require.ErrorIs(t, err, store.ErrNotFound)

	// A try is sent as it is written: it declares nothing to fill.
	_, err = e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "GET", Path: "/items", Query: json.RawMessage(`{"q":"{{name}}"}`)}, nil)
	require.Error(t, err)

	// A database is tried with a statement.
	_, err = e.svc.CreateSource(ctx, admin, input("warehouse"))
	require.NoError(t, err)
	_, err = e.svc.RunAdHocCall(ctx, tryActor(adminP), adminP, nil, "warehouse", connector.HTTPDef{Method: "GET", Path: "/items"}, nil)
	require.Error(t, err)
}

// tryActor is p as the API names the caller of a try.
func tryActor(p auth.Principal) Actor {
	return Actor{Kind: obs.ActorUser, UserID: p.UserID, Source: obs.SourceAPI}
}

func tryEvents(t *testing.T, e *httpEnv) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, ev := range e.events(t) {
		line, _ := json.Marshal(ev)
		if strings.Contains(string(line), "connector.call.try") {
			out = append(out, ev)
		}
	}
	return out
}

func TestTryPost(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	open := store.SourceGrant{Kind: store.GrantEmail, Value: "bob@example.com", Scope: pathScope("POST", "/echo")}
	held := store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("POST", "/echo", "POST", "/search"), Policy: "held"}
	e.httpSource(t, "api", open, held)

	body := json.RawMessage(`{"jql":"project = OPS"}`)
	_, err := e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "POST", Path: "/echo", Body: body}, nil)
	require.NoError(t, err, "a grant of theirs that serves at once covers it")
	require.Equal(t, "POST", e.api.Last().Method)
	evs := tryEvents(t, e)
	require.Len(t, evs, 1, "a POST that is tried leaves a line")
	line, _ := json.Marshal(evs[0])
	require.Contains(t, string(line), `"api"`)
	require.Contains(t, string(line), `"POST"`)
	require.Contains(t, string(line), `"/echo"`)
	require.NotContains(t, string(line), "OPS", "never the body")

	before := e.api.Count()
	_, err = e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "POST", Path: "/search", Body: body}, nil)
	require.Equal(t, "A POST to /search waits for an admin under your grant: declare the call in queries.yaml and publish it.", inputMsg(t, err))
	require.Equal(t, before, e.api.Count(), "nothing was sent")
	require.Len(t, tryEvents(t, e), 1)

	// An admin's own powers reach a GET anywhere, and a POST only where a grant lists it.
	_, err = e.svc.RunAdHocCall(ctx, tryActor(adminP), adminP, nil, "api", connector.HTTPDef{Method: "POST", Path: "/graphql", Body: body}, nil)
	var ce *connector.CheckError
	require.ErrorAs(t, err, &ce)

	// A GET try leaves no line.
	e.httpSource(t, "readable", everyoneItems)
	_, err = e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "readable", connector.HTTPDef{Method: "GET", Path: "/items"}, nil)
	require.NoError(t, err)
	require.Len(t, tryEvents(t, e), 1)
}

func TestTryShowsTheUpstreamDetail(t *testing.T) {
	e := newHTTPEnv(t)
	e.httpSource(t, "api", store.SourceGrant{Kind: store.GrantEveryone, All: true})
	_, err := e.svc.RunAdHocCall(context.Background(), tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "GET", Path: "/status/404"}, nil)
	var ue *connector.UpstreamError
	require.True(t, errors.As(err, &ue), "%v", err)
	require.Equal(t, 404, ue.Status)
	require.True(t, strings.HasPrefix(ue.Detail, `{"message":"the api says no`), "the person trying holds the grant, and reads what the API said")
	require.LessOrEqual(t, len([]rune(ue.Detail)), 300)
}

// Whose grant covers a POST is the caller's own question: someone under only a grant that holds
// does not post through another person's grant that serves at once.
func TestTryPostIsHeldByTheCallersOwnGrants(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	alicesOpen := store.SourceGrant{Kind: store.GrantEmail, Value: "alice@example.com", Scope: pathScope("POST", "/echo")}
	bobsHeld := store.SourceGrant{Kind: store.GrantEmail, Value: "bob@example.com", Scope: pathScope("POST", "/echo"), Policy: "held"}
	e.httpSource(t, "api", alicesOpen, bobsHeld)
	_, err := e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "POST", Path: "/echo", Body: json.RawMessage(`{"a":1}`)}, nil)
	require.Contains(t, inputMsg(t, err), "waits for an admin under your grant")
	require.Zero(t, e.api.Count(), "nothing was sent")
	require.Empty(t, tryEvents(t, e), "and nothing that did not run is recorded")

	// The most exact grant holds, a wider one of theirs serves at once: the try runs.
	exactHeld := store.SourceGrant{Kind: store.GrantEmail, Value: "bob@example.com", Scope: pathScope("POST", "/echo"), Policy: "held"}
	wideOpen := store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("POST", "/**")}
	e.httpSource(t, "wide", exactHeld, wideOpen)
	_, err = e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "wide", connector.HTTPDef{Method: "POST", Path: "/echo", Body: json.RawMessage(`{"a":1}`)}, nil)
	require.NoError(t, err)
}

func TestTryOnASourceTheCallerMayNotUse(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	e.httpSource(t, "api", store.SourceGrant{Kind: store.GrantEmail, Value: "alice@example.com", All: true})
	_, err := e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "GET", Path: "/items"}, nil)
	require.ErrorIs(t, err, store.ErrNotFound, "as if the source did not exist")
	require.Zero(t, e.api.Count())

	// Whatever kind it is: a stranger learns nothing of a database by trying a call on it.
	_, err = e.svc.CreateSource(ctx, admin, input("warehouse"))
	require.NoError(t, err)
	_, err = e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "warehouse", connector.HTTPDef{Method: "GET", Path: "/items"}, nil)
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestTryIsNeverCachedAndIsHeldToACallsRules(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	e.httpSource(t, "api", store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("GET", "/items", "POST", "/echo")})
	for range 2 {
		_, err := e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "GET", Path: "/items"}, nil)
		require.NoError(t, err)
	}
	require.Equal(t, 2, e.api.Count(), "each try asks the API")

	for name, call := range map[string]connector.HTTPDef{
		"a body with a GET":     {Method: "GET", Path: "/items", Body: json.RawMessage(`{"a":1}`)},
		"a null query value":    {Method: "GET", Path: "/items", Query: json.RawMessage(`{"owner":null}`)},
		"a nested query value":  {Method: "GET", Path: "/items", Query: json.RawMessage(`{"a":{"b":1}}`)},
		"another method":        {Method: "DELETE", Path: "/items"},
		"a query not a mapping": {Method: "GET", Path: "/items", Query: json.RawMessage(`[1]`)},
	} {
		before := e.api.Count()
		_, err := e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", call, nil)
		var ce *connector.CheckError
		require.ErrorAs(t, err, &ce, name)
		require.Equal(t, before, e.api.Count(), "%s: nothing was sent", name)
	}
}

// A try that never left, because the drop's budget or the source was spent, leaves no line.
func TestTryEventIsForACallThatWasSent(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	e.httpSource(t, "api", store.SourceGrant{Kind: store.GrantEveryone, Scope: pathScope("POST", "/echo", "POST", "/status/500")})
	sent := 0
	for range 130 {
		_, err := e.svc.RunAdHocCall(ctx, tryActor(bobP2), bobP2, nil, "api", connector.HTTPDef{Method: "POST", Path: "/echo", Body: json.RawMessage(`{"a":1}`)}, nil)
		if err == nil {
			sent++
		}
	}
	require.Equal(t, e.api.Count(), sent)
	require.Less(t, sent, 130, "the budget for tries was spent along the way")
	require.Len(t, tryEvents(t, e), sent, "one line for each call that was sent, and none for those that were not")
}
