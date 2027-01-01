package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind/apitest"
	"github.com/dropshelf/dropshelf/internal/store"
)

const pageToken = "mark-token-mark-token"

// apiFixture is a published drop, a test API, and a source over it named api that everyone may
// call with GET.
func apiFixture(t *testing.T) (*fixture, *apitest.API, *store.ConnectorSource) {
	t.Helper()
	f, _ := connectFixture(t)
	api := apitest.New(t)
	rt := f.plat.Connectors
	httpkind.Setup(httpkind.Options{Sealer: rt.Sealer(),
		Client: &httpkind.Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "test"}})
	t.Cleanup(func() { httpkind.Setup(httpkind.Options{}) })
	sealed, err := rt.Sealer().Seal([]byte(pageToken))
	require.NoError(t, err)
	cfg, err := json.Marshal(map[string]any{"baseUrl": api.URL, "auth": "bearer", "private": true})
	require.NoError(t, err)
	src := &store.ConnectorSource{ID: ulid.Make().String(), Name: "api", Kind: httpkind.Kind, Driver: httpkind.Driver, Config: cfg, SecretSealed: sealed,
		Grants:       []store.SourceGrant{{ID: "G1", Kind: store.GrantEveryone, All: true}},
		CacheDefault: 15 * time.Minute, CacheMin: time.Minute, Timeout: 10 * time.Second, MaxRows: 1000, MaxBytes: 1 << 20, MaxConcurrent: 2,
		CreatedBy: "U", CreatedAt: f.now, UpdatedAt: f.now}
	require.NoError(t, f.st.Connectors().CreateSource(context.Background(), src))
	return f, api, src
}

// storeCall stores an approved call on the live version, checked and bound as a publish would.
func (f *fixture) storeCall(t *testing.T, src *store.ConnectorSource, name string, def connector.HTTPDef) {
	t.Helper()
	ctx := context.Background()
	k, err := connector.KindOf(src)
	require.NoError(t, err)
	w := connector.Who{Email: "alice@example.com"}
	q, err := k.Check(ctx, nil, connector.CheckInput{Principal: auth.Principal{UserID: "ALICE", Email: w.Email}, Who: w, DropID: f.drop.ID,
		Visibility: store.VisibilityRestricted, Source: src, Def: connector.QueryDef{Name: name, Source: src.Name, HTTP: &def}})
	require.NoError(t, err)
	require.NoError(t, f.st.Connectors().PutDeployQueries(ctx, f.live.ID, []store.DropQuery{q}))
	_, err = f.st.Connectors().EnsureApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: src.ID, SQLHash: q.SQLHash, State: store.QueryApproved,
		FirstName: name, DecidedAt: f.now})
	require.NoError(t, err)
}

func TestPageRunsACall(t *testing.T) {
	f, api, src := apiFixture(t)
	f.storeCall(t, src, "issues", connector.HTTPDef{Method: "GET", Path: "/items", Fields: []string{"title"}})

	rr := f.platform("GET", "dash", "/_dropshelf/connect/api/issues", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "no-store", rr.Header().Get("Cache-Control"))
	var a struct {
		Result      []map[string]any `json:"result"`
		FetchedAt   time.Time        `json:"fetchedAt"`
		CachedUntil time.Time        `json:"cachedUntil"`
	}
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &a))
	require.Equal(t, []map[string]any{{"title": "first"}, {"title": "second"}, {"title": "third"}}, a.Result)
	require.True(t, a.CachedUntil.Equal(a.FetchedAt.Add(15*time.Minute)), "the source's default cache time")
	require.Equal(t, "Bearer "+pageToken, api.Last().Header.Get("Authorization"))
	require.NotContains(t, rr.Body.String(), pageToken)

	rr = f.platform("GET", "dash", "/_dropshelf/connect/api/issues", "BOB", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, 1, api.Count(), "the second visitor is served the answer that is kept")
}

func TestPageErrorHidesTheUpstreamBody(t *testing.T) {
	f, _, src := apiFixture(t)
	f.storeCall(t, src, "broken", connector.HTTPDef{Method: "GET", Path: "/status/500"})
	f.storeCall(t, src, "gone", connector.HTTPDef{Method: "GET", Path: "/status/404"})
	f.storeCall(t, src, "locked", connector.HTTPDef{Method: "GET", Path: "/status/401"})
	for name, want := range map[string]struct {
		status int
		code   string
	}{"broken": {http.StatusBadGateway, "upstream_failed"}, "gone": {http.StatusBadGateway, "upstream_refused"}, "locked": {http.StatusBadGateway, "credential_refused"}} {
		// The drop's owner is told no more than any visitor: what the API said can name what it holds.
		for _, user := range []string{"BOB", "ALICE"} {
			rr := f.platform("GET", "dash", "/_dropshelf/connect/api/"+name, user, "", nil)
			require.Equal(t, want.status, rr.Code, "%s: %s", name, rr.Body.String())
			var p map[string]any
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p))
			require.Equal(t, want.code, p["code"], name)
			require.NotContains(t, rr.Body.String(), "the api says no", "%s as %s: no byte of what the API said", name, user)
			require.NotContains(t, rr.Body.String(), pageToken)
		}
	}
}

func TestPageCachesPerVisitor(t *testing.T) {
	f, api, src := apiFixture(t)
	f.storeCall(t, src, "mine", connector.HTTPDef{Method: "GET", Path: "/items", Query: json.RawMessage(`{"who":"{{viewer_email}}"}`)})
	for user, email := range map[string]string{"ALICE": "alice@example.com", "BOB": "bob@example.com"} {
		for range 2 {
			rr := f.platform("GET", "dash", "/_dropshelf/connect/api/mine", user, "", nil)
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		}
		require.Equal(t, "who="+url.QueryEscape(email), api.Last().RawQuery, "each visitor's call carries their own address")
	}
	require.Equal(t, 2, api.Count(), "one call for each visitor, and each is served their own kept answer")

	// A visitor cannot name the value themselves.
	rr := f.platform("GET", "dash", "/_dropshelf/connect/api/mine?viewer_email=carol%40example.com", "BOB", "", nil)
	require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
	require.Equal(t, 2, api.Count())
}

func TestPageDoesNotRunACallThatWaits(t *testing.T) {
	f, api, src := apiFixture(t)
	f.storeCall(t, src, "issues", connector.HTTPDef{Method: "GET", Path: "/items"})
	ctx := context.Background()
	qs, err := f.st.Connectors().DeployQueries(ctx, f.live.ID)
	require.NoError(t, err)
	for _, q := range qs {
		if q.Name != "issues" {
			continue
		}
		require.NoError(t, f.st.Connectors().SetApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: src.ID, SQLHash: q.SQLHash, State: store.QueryBlocked,
			Reason: "the grant it ran under was narrowed", FirstName: "issues", DecidedAt: f.now}))
	}
	rr := f.platform("GET", "dash", "/_dropshelf/connect/api/issues", "ALICE", "", nil)
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	require.Zero(t, api.Count(), "nothing is sent for a call that is blocked")
}

// A grant that stops covering a call stops the call at once, whatever its recorded state still
// says: the re-check that writes the state comes after the grant's change, and may fail. The answer
// that was kept is not served either.
func TestPageDoesNotServeACallItsGrantNoLongerCovers(t *testing.T) {
	f, api, src := apiFixture(t)
	ctx := context.Background()
	f.storeCall(t, src, "issues", connector.HTTPDef{Method: "GET", Path: "/items"})
	rr := f.platform("GET", "dash", "/_dropshelf/connect/api/issues", "ALICE", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, 1, api.Count())

	// The grant is narrowed in the store alone, as when the re-check after a save did not run.
	now, err := f.st.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	_, err = f.st.Connectors().SetGrants(ctx, src.ID, []store.SourceGrant{{ID: "G1", Kind: store.GrantEveryone, Scope: []store.ScopeEntry{{Method: "GET", Path: "/other"}}}}, now.GrantsVersion)
	require.NoError(t, err)
	for _, user := range []string{"ALICE", "BOB"} {
		rr = f.platform("GET", "dash", "/_dropshelf/connect/api/issues", user, "", nil)
		require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
		require.Contains(t, rr.Body.String(), `"code":"blocked"`)
	}
	require.Equal(t, 1, api.Count(), "nothing was sent, and the kept answer was not served")

	// The grant removed altogether is the same.
	now, err = f.st.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	_, err = f.st.Connectors().SetGrants(ctx, src.ID, nil, now.GrantsVersion)
	require.NoError(t, err)
	rr = f.platform("GET", "dash", "/_dropshelf/connect/api/issues", "ALICE", "", nil)
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	require.Equal(t, 1, api.Count())
}

// A call that waits for an admin may be run by the drop's editor on the version's preview address
// when it only reads. A POST carries a body nobody has seen: while it waits it is sent for nobody.
func TestAWaitingPostRunsForNobody(t *testing.T) {
	f, api, src := apiFixture(t)
	ctx := context.Background()
	now, err := f.st.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	_, err = f.st.Connectors().SetGrants(ctx, src.ID, []store.SourceGrant{{ID: "G1", Kind: store.GrantEveryone, Scope: []store.ScopeEntry{{Method: "GET", Path: "/items"}, {Method: "POST", Path: "/echo"}}}}, now.GrantsVersion)
	require.NoError(t, err)
	src, err = f.st.Connectors().GetSource(ctx, src.ID)
	require.NoError(t, err)
	f.storeCall(t, src, "read", connector.HTTPDef{Method: "GET", Path: "/items"})
	f.storeCall(t, src, "search", connector.HTTPDef{Method: "POST", Path: "/echo", Body: json.RawMessage(`{"q":"x"}`)})
	qs, err := f.st.Connectors().DeployQueries(ctx, f.live.ID)
	require.NoError(t, err)
	for _, q := range qs {
		require.NoError(t, f.st.Connectors().SetApproval(ctx, &store.QueryApproval{DropID: f.drop.ID, SourceID: src.ID, SQLHash: q.SQLHash, State: store.QueryPending, FirstName: q.Name, DecidedAt: f.now}))
	}

	rr := f.platformOnVersion("GET", "dash", f.live.Version, "/_dropshelf/connect/api/read", "U", "", nil)
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, 1, api.Count())
	rr = f.platformOnVersion("GET", "dash", f.live.Version, "/_dropshelf/connect/api/search", "U", "", nil)
	require.Equal(t, http.StatusForbidden, rr.Code, rr.Body.String())
	require.Contains(t, rr.Body.String(), `"code":"pending"`)
	require.Equal(t, 1, api.Count(), "the POST was not sent")
	// A visitor is told the same of both.
	rr = f.platform("GET", "dash", "/_dropshelf/connect/api/read", "ALICE", "", nil)
	require.Equal(t, http.StatusForbidden, rr.Code)
}

// An answer this server stopped reading passed the server's limit, not the source's, which is the
// larger one here and was never reached: the words name the limit that was.
func TestPageSaysWhichLimitAnAnswerPassed(t *testing.T) {
	f, _, src := apiFixture(t)
	f.storeCall(t, src, "big", connector.HTTPDef{Method: "GET", Path: "/large/100000"})
	rr := f.platform("GET", "dash", "/_dropshelf/connect/api/big", "ALICE", "", nil)
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	var p map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p))
	require.Equal(t, "too_large", p["code"])
	require.Equal(t, "Query big's answer is larger than the 65536 bytes this server reads of one answer from an API; ask the API for less.", p["detail"])
}
