package httpkind

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind/apitest"
	"github.com/dropshelf/dropshelf/internal/store"
)

type noStats struct{}

func (noStats) AddStats(context.Context, []store.QueryStat) error         { return nil }
func (noStats) DeleteStatsBefore(context.Context, time.Time) (int, error) { return 0, nil }

// setup gives the kind a client that may reach the test API and a runtime to run in, and returns
// a source over the API with its token sealed.
func setup(t *testing.T, api *apitest.API, grants ...store.SourceGrant) (*connector.Runtime, *store.ConnectorSource) {
	t.Helper()
	rt, err := connector.NewRuntime(connector.RuntimeConfig{CacheBytes: 1 << 20, RunsPerMinutePerDrop: 100, Secrets: []string{"0123456789abcdef0123456789abcdef"}},
		noStats{}, time.Now, nil, nil)
	require.NoError(t, err)
	t.Cleanup(rt.Close)
	Setup(Options{Client: testClient(), Sealer: rt.Sealer()})
	t.Cleanup(func() { Setup(Options{}) })
	base := "https://api.example.com"
	if api != nil {
		base = api.URL
	}
	cfg, err := json.Marshal(Config{BaseURL: base, Auth: AuthBearer, Private: true})
	require.NoError(t, err)
	sealed, err := rt.Sealer().Seal([]byte("tok"))
	require.NoError(t, err)
	return rt, &store.ConnectorSource{ID: "S1", Name: "gitlab", Kind: Kind, Driver: Driver, Config: cfg, SecretSealed: sealed, Grants: grants,
		CacheDefault: time.Minute, CacheMin: 30 * time.Second, Timeout: 2 * time.Second, MaxRows: 1, MaxBytes: 4 << 10, MaxConcurrent: 2, UpdatedAt: time.Now()}
}

func theKind(t *testing.T) connector.Kind {
	t.Helper()
	k, ok := connector.LookupKind(Kind)
	require.True(t, ok)
	return k
}

func input(w connector.Who, src *store.ConnectorSource, visibility string, def connector.QueryDef) connector.CheckInput {
	def.Source = src.Name
	return connector.CheckInput{Principal: auth.Principal{UserID: "U1", Email: w.Email, Admin: w.Admin}, Who: w, DropID: "D1", Visibility: visibility, Def: def, Source: src}
}

func call(name, method, path string) connector.QueryDef {
	return connector.QueryDef{Name: name, HTTP: &connector.HTTPDef{Method: method, Path: path}}
}

func TestKindIsRegistered(t *testing.T) {
	k := theKind(t)
	require.Equal(t, "http", k.Name())
	require.True(t, k.Owns("http"))
	require.False(t, k.Owns("postgres"))
	got, ok := connector.KindForDriver("http")
	require.True(t, ok)
	require.Equal(t, "http", got.Name())
	require.Contains(t, connector.SourceDrivers(), "http")

	require.NoError(t, k.ValidateSource("http", json.RawMessage(`{"baseUrl":"https://api.example.com","auth":"bearer"}`), nil))
	require.Error(t, k.ValidateSource("http", json.RawMessage(`{"baseUrl":"http://api.example.com","auth":"bearer"}`), nil), "https unless the instance allows otherwise")
	require.NoError(t, k.ValidateSecret("http", []byte("tok")))
	require.Error(t, k.ValidateSecret("http", []byte("")))
	require.Error(t, k.ValidateSecret("http", []byte("a\r\nX-Evil: 1")), "a credential cannot carry a line break into a header")

	require.Error(t, k.ValidateDef(connector.QueryDef{Name: "q", Source: "gitlab", SQL: "SELECT 1"}))
	require.Error(t, k.ValidateDef(connector.QueryDef{Name: "q", Source: "gitlab", Tool: "whoami"}))
	require.NoError(t, k.ValidateDef(call("q", "GET", "/items")))
}

func TestCheck(t *testing.T) {
	_, src := setup(t, nil, gEveryone, gCrew)
	k := theKind(t)
	ctx := context.Background()

	d := call("open_issues", "GET", "/p/{{project}}/issues")
	d.HTTP.Query = json.RawMessage(`{"state":"opened","who":"{{viewer_email}}"}`)
	d.HTTP.Fields = []string{"title"}
	d.Params = []connector.Param{{Name: "project", Type: connector.ParamInt}}
	d.Cache = 5 * time.Minute
	q, err := k.Check(ctx, nil, input(bo, src, store.VisibilityRestricted, d))
	require.NoError(t, err)
	require.Equal(t, "open_issues", q.Name)
	require.Equal(t, "S1", q.SourceID)
	require.Empty(t, q.SQL)
	require.Empty(t, q.Tool)
	var stored connector.HTTPDef
	require.NoError(t, json.Unmarshal(q.Request, &stored))
	require.Equal(t, *d.HTTP, stored)
	require.Equal(t, Hash("S1", *d.HTTP, d.Params), q.SQLHash)
	require.Equal(t, []store.GrantRef{store.RefOf(gEveryone)}, q.BoundTo)
	require.Equal(t, []string{"viewer_email"}, q.ViewerParams)
	require.JSONEq(t, `[{"name":"project","type":"int"}]`, string(q.Params))
	require.Equal(t, 5*time.Minute, *q.Cache)
	require.False(t, k.Holds(q, src))

	for want, in := range map[string]connector.CheckInput{
		"which you may not use":         input(connector.Who{Email: "nobody@example.com"}, &store.ConnectorSource{ID: "S2", Name: "gitlab", Kind: Kind, Driver: Driver, Config: src.Config, CacheMin: time.Second, Grants: []store.SourceGrant{gAnnaAll}}, store.VisibilityRestricted, call("q", "GET", "/p/1/issues")),
		"below source gitlab's minimum": input(bo, src, store.VisibilityRestricted, func() connector.QueryDef { d := call("q", "GET", "/p/1/issues"); d.Cache = time.Second; return d }()),
		"calls GET /p/{{project}}/pipelines, which your grants on source gitlab do not cover; they cover GET /p/*/issues": input(bo, src, store.VisibilityRestricted,
			func() connector.QueryDef {
				d := call("q", "GET", "/p/{{project}}/pipelines")
				d.Params = []connector.Param{{Name: "project", Type: connector.ParamInt}}
				return d
			}()),
		"{{nope}}": input(bo, src, store.VisibilityRestricted, call("q", "GET", "/p/{{nope}}/issues")),
		"free string": input(pia, src, store.VisibilityRestricted, func() connector.QueryDef {
			d := call("q", "POST", "/graphql")
			d.HTTP.Body = json.RawMessage(`{"query":"{ user(name: \"{{name}}\") { id } }"}`)
			d.Params = []connector.Param{{Name: "name", Type: connector.ParamString}}
			return d
		}()),
		"a listed call is a GET": input(pia, src, store.VisibilityRestricted, func() connector.QueryDef {
			d := call("q", "POST", "/graphql")
			d.Listed, d.Description = true, "x"
			return d
		}()),
		"pick": input(bo, src, store.VisibilityRestricted, func() connector.QueryDef { d := call("q", "GET", "/p/1/issues"); d.HTTP.Pick = "a..b"; return d }()),
		"path": input(bo, src, store.VisibilityRestricted, call("q", "GET", "/p/../admin")),
	} {
		_, err := k.Check(ctx, nil, in)
		require.Error(t, err, want)
		var ce *connector.CheckError
		require.ErrorAs(t, err, &ce, want)
		require.Equal(t, "q", ce.Query, want)
		require.Contains(t, err.Error(), want)
	}

	// A call under a grant whose policy holds waits for an admin.
	held, err := k.Check(ctx, nil, input(pia, src, store.VisibilityRestricted, call("gql", "POST", "/graphql")))
	require.NoError(t, err)
	require.Equal(t, []store.GrantRef{store.RefOf(gCrew)}, held.BoundTo)
	require.True(t, k.Holds(held, src))
	require.Empty(t, held.ViewerParams)
	require.NotNil(t, held.ViewerParams, "stored as an empty list, never as nothing")
}

func TestCheckPublicDropsAndRestrictedGrants(t *testing.T) {
	restricted := gEveryone
	restricted.Visibility = store.GrantVisibilityRestricted
	_, src := setup(t, nil, restricted)
	k := theKind(t)
	_, err := k.Check(context.Background(), nil, input(bo, src, store.VisibilityPublic, call("q", "GET", "/p/1/issues")))
	require.ErrorContains(t, err, "is for restricted or private drops only; restrict the drop first")
	q, err := k.Check(context.Background(), nil, input(bo, src, store.VisibilityRestricted, call("q", "GET", "/p/1/issues")))
	require.NoError(t, err)
	require.True(t, k.RestrictedOnly(q, src))
}

func TestArgsAndRun(t *testing.T) {
	api := apitest.New(t)
	rt, src := setup(t, api, gEveryone)
	k := theKind(t)
	ctx := context.Background()

	d := call("issues", "GET", "/p/{{project}}/issues")
	d.HTTP.Query = json.RawMessage(`{"who":"{{viewer_email}}"}`)
	d.HTTP.Fields = []string{"title"}
	d.Params = []connector.Param{{Name: "project", Type: connector.ParamInt}}
	q, err := k.Check(ctx, nil, input(bo, src, store.VisibilityRestricted, d))
	require.NoError(t, err)

	viewer := connector.Viewer{UserID: "V1", Email: "vera@example.com"}
	args, err := k.Args(&q, src, url.Values{"project": {"12"}}, viewer, time.Now())
	require.NoError(t, err)
	body, err := k.Run(ctx, rt, connector.RunRequest{Source: src, Query: &q, DropID: "D1", Args: args, ViewerID: "V1", Info: connector.RunInfo{DropSlug: "board", Query: "issues"}})
	require.NoError(t, err)
	require.JSONEq(t, `{"result":[{"title":"first"},{"title":"second"},{"title":"third"}]}`, string(body), "the answer, narrowed to the keys the call keeps")
	last := api.Last()
	require.Equal(t, "/p/12/issues", last.Path)
	require.Equal(t, "who=vera%40example.com", last.RawQuery, "the visitor's own value, filled by the server")
	require.Equal(t, "Bearer tok", last.Header.Get("Authorization"), "the sealed credential, opened for the call")

	_, err = k.Args(&q, src, url.Values{"project": {"twelve"}}, viewer, time.Now())
	var pe *connector.ParamError
	require.ErrorAs(t, err, &pe)
	_, err = k.Args(&q, src, url.Values{"project": {"12"}, "who": {"x"}}, viewer, time.Now())
	require.Error(t, err, "a page passes only what the call declares")

	// pick reaches into an envelope; an answer too large after narrowing is refused.
	w := call("wrapped", "GET", "/wrapped")
	w.HTTP.Pick = "data.items"
	w.HTTP.Fields = []string{"id"}
	src.Grants = []store.SourceGrant{gAnnaAll}
	wq, err := k.Check(ctx, nil, input(anna, src, store.VisibilityRestricted, w))
	require.NoError(t, err)
	args, err = k.Args(&wq, src, url.Values{}, viewer, time.Now())
	require.NoError(t, err)
	body, err = k.Run(ctx, rt, connector.RunRequest{Source: src, Query: &wq, DropID: "D1", Args: args})
	require.NoError(t, err)
	require.JSONEq(t, `{"result":[{"id":1},{"id":2},{"id":3}]}`, string(body))

	api.Items = strings.Repeat("x", 8<<10)
	big, err := k.Check(ctx, nil, input(anna, src, store.VisibilityRestricted, call("big", "GET", "/items")))
	require.NoError(t, err)
	args, err = k.Args(&big, src, url.Values{}, viewer, time.Now())
	require.NoError(t, err)
	_, err = k.Run(ctx, rt, connector.RunRequest{Source: src, Query: &big, DropID: "D1", Args: args})
	require.ErrorIs(t, err, connector.ErrTooLarge, "larger than the source allows, after narrowing")

	// A pick that finds nothing is the call's failure, said to its author.
	miss := call("miss", "GET", "/wrapped")
	miss.HTTP.Pick = "nope"
	mq, err := k.Check(ctx, nil, input(anna, src, store.VisibilityRestricted, miss))
	require.NoError(t, err)
	args, _ = k.Args(&mq, src, url.Values{}, viewer, time.Now())
	_, err = k.Run(ctx, rt, connector.RunRequest{Source: src, Query: &mq, DropID: "D1", Args: args})
	require.ErrorContains(t, err, "pick")

	// An API failure comes back as what it is.
	fail, err := k.Check(ctx, nil, input(anna, src, store.VisibilityRestricted, call("fail", "GET", "/status/500")))
	require.NoError(t, err)
	args, _ = k.Args(&fail, src, url.Values{}, viewer, time.Now())
	_, err = k.Run(ctx, rt, connector.RunRequest{Source: src, Query: &fail, DropID: "D1", Args: args})
	require.Equal(t, connector.FailedUpstream, connector.FailureOf(err))
}

func TestRunWithoutSetup(t *testing.T) {
	api := apitest.New(t)
	rt, src := setup(t, api, gAnnaAll)
	k := theKind(t)
	q, err := k.Check(context.Background(), nil, input(anna, src, store.VisibilityRestricted, call("q", "GET", "/items")))
	require.NoError(t, err)
	args, err := k.Args(&q, src, url.Values{}, connector.Viewer{}, time.Now())
	require.NoError(t, err)
	Setup(Options{})
	_, err = k.Run(context.Background(), rt, connector.RunRequest{Source: src, Query: &q, DropID: "D1", Args: args})
	require.Error(t, err, "a server that was given no client runs nothing")
	require.Zero(t, api.Count())
}

// A visitor's own value that is empty, because nobody is signed in or because this server does
// not fill it, is not sent as a blank or left out: many APIs read a missing filter as no filter,
// and would answer with everyone's rows.
func TestArgsRefusesAnEmptyVisitorValue(t *testing.T) {
	api := apitest.New(t)
	_, src := setup(t, api, gEveryone)
	k := theKind(t)
	d := call("mine", "GET", "/p/1/issues")
	d.HTTP.Query = json.RawMessage(`{"owner":"{{viewer_email}}"}`)
	q, err := k.Check(context.Background(), nil, input(bo, src, store.VisibilityRestricted, d))
	require.NoError(t, err)

	_, err = k.Args(&q, src, url.Values{}, connector.Viewer{}, time.Now())
	var pe *connector.ParamError
	require.ErrorAs(t, err, &pe, "a visitor who is not signed in")
	require.Equal(t, "viewer_email", pe.Name)

	// A parameter this server no longer fills: the row names it, nothing registers it.
	q.ViewerParams = []string{"viewer_gone"}
	q.Request = json.RawMessage(`{"method":"GET","path":"/p/1/issues","query":{"owner":"{{viewer_gone}}"}}`)
	_, err = k.Args(&q, src, url.Values{}, connector.Viewer{UserID: "V1", Email: "vera@example.com"}, time.Now())
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "viewer_gone", pe.Name)

	_, err = k.Args(&q, src, url.Values{"viewer_email": {"someone@else.example"}}, connector.Viewer{UserID: "V1", Email: "vera@example.com"}, time.Now())
	require.Error(t, err, "a page cannot pass a visitor's value for them")
	require.Zero(t, api.Count(), "no request went out")
}

type countingStats struct {
	mu   sync.Mutex
	rows []store.QueryStat
}

func (c *countingStats) AddStats(_ context.Context, rows []store.QueryStat) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows = append(c.rows, rows...)
	return nil
}
func (c *countingStats) DeleteStatsBefore(context.Context, time.Time) (int, error) { return 0, nil }

// Through the runtime, as a page's request goes: an answer that depends on the visitor is cached
// for that visitor only, and every run is counted once.
func TestRunThroughTheRuntime(t *testing.T) {
	api := apitest.New(t)
	stats := &countingStats{}
	rt, err := connector.NewRuntime(connector.RuntimeConfig{CacheBytes: 1 << 20, RunsPerMinutePerDrop: 100, Secrets: []string{"0123456789abcdef0123456789abcdef"}},
		stats, time.Now, nil, nil)
	require.NoError(t, err)
	t.Cleanup(rt.Close)
	_, src := setup(t, api, gEveryone)
	Setup(Options{Client: testClient(), Sealer: rt.Sealer()})
	sealed, err := rt.Sealer().Seal([]byte("tok"))
	require.NoError(t, err)
	src.SecretSealed, src.MaxConcurrent = sealed, 1
	k := theKind(t)
	ctx := context.Background()

	d := call("echo", "GET", "/p/1/issues")
	d.HTTP.Query = json.RawMessage(`{"who":"{{viewer_email}}"}`)
	q, err := k.Check(ctx, nil, input(bo, src, store.VisibilityRestricted, d))
	require.NoError(t, err)
	run := func(id, email string) error {
		args, err := k.Args(&q, src, url.Values{}, connector.Viewer{UserID: id, Email: email}, time.Now())
		require.NoError(t, err)
		_, err = rt.Run(ctx, connector.RunRequest{Source: src, Query: &q, DropID: "D1", Args: args, ViewerID: id, CacheFor: time.Minute,
			Info: connector.RunInfo{DropSlug: "board", Query: "echo"}})
		return err
	}
	require.NoError(t, run("V1", "vera@example.com"))
	require.NoError(t, run("V1", "vera@example.com"))
	require.Equal(t, 1, api.Count(), "the same visitor is served from the cache")
	require.NoError(t, run("V2", "walt@example.com"))
	require.Equal(t, 2, api.Count(), "another visitor gets an answer of their own")
	require.Equal(t, "who=walt%40example.com", api.Last().RawQuery)

	// A failure is counted, and the one slot is free again for the next run.
	fail, err := k.Check(ctx, nil, input(bo, src, store.VisibilityRestricted, call("fail", "GET", "/p/status/issues")))
	require.NoError(t, err)
	api.Items = nil
	for range 3 {
		args, _ := k.Args(&fail, src, url.Values{}, connector.Viewer{UserID: "V1"}, time.Now())
		_, err = rt.Run(ctx, connector.RunRequest{Source: src, Query: &fail, DropID: "D1", Args: args, CacheFor: time.Minute})
		require.NoError(t, err)
	}
	rt.Flush(ctx)
	stats.mu.Lock()
	defer stats.mu.Unlock()
	var runs, hits int64
	for _, r := range stats.rows {
		runs += r.Runs
		hits += r.CacheHits
	}
	require.Equal(t, int64(3), runs, "two calls for two visitors and one for the third query: each run counted once")
	require.Equal(t, int64(3), hits, "and each answer from the cache counted as that")
}

func TestRunCountsBytesAsTheyAreSent(t *testing.T) {
	api := apitest.New(t)
	rt, src := setup(t, api, gAnnaAll)
	k := theKind(t)
	// An answer full of characters a careless encoder would write six bytes each for.
	api.Items = strings.Repeat("<&>", 1000)
	q, err := k.Check(context.Background(), nil, input(anna, src, store.VisibilityRestricted, call("html", "GET", "/items")))
	require.NoError(t, err)
	args, _ := k.Args(&q, src, url.Values{}, connector.Viewer{}, time.Now())
	body, err := k.Run(context.Background(), rt, connector.RunRequest{Source: src, Query: &q, DropID: "D1", Args: args})
	require.NoError(t, err, "3000 characters fit in a source that allows 4 KiB")
	require.Contains(t, string(body), "<&>")
}

// A header's value is sent without the spaces around it, so a credential with some would be sent
// in another form than the one taken out of what the API says.
func TestValidateSecretRefusesSpacesAroundACredential(t *testing.T) {
	k := kind{}
	for _, bad := range []string{" token", "token ", "\ttoken", "to\nken"} {
		require.Error(t, k.ValidateSecret(Driver, []byte(bad)), "%q", bad)
	}
	require.NoError(t, k.ValidateSecret(Driver, []byte("a pass phrase with spaces inside")))
}
