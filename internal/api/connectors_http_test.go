package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind"
	"github.com/dropshelf/dropshelf/internal/connector/httpkind/apitest"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

const apiToken = "mark-token-mark-token"

// httpAPI is a fixture with listed queries on, deploys that check their queries file as a real one
// does, a test API, and a source over it named api that alice holds a grant on: GET /items,
// GET /status/*, GET /wrapped and POST /echo.
type httpAPI struct {
	*fixture
	api      *apitest.API
	sourceID string
}

func newHTTPAPI(t *testing.T) *httpAPI {
	t.Helper()
	f := newFixture(t)
	withListed(t, f)
	h := &httpAPI{fixture: f, api: apitest.New(t)}
	httpkind.Setup(httpkind.Options{Sealer: f.deps.Admin.Connectors.Sealer(),
		Client: &httpkind.Client{Rule: apitest.Rule{}, AllowHTTP: true, AllowPrivate: true, MaxResponseBytes: 64 << 10, Version: "test"}})
	t.Cleanup(func() { httpkind.Setup(httpkind.Options{}) })
	f.svc.Queries = &connector.Checker{Store: f.st, Runtime: f.deps.Admin.Connectors, Groups: func(ctx context.Context, id string) ([]string, error) {
		u, err := f.st.Users().Get(ctx, id)
		if err != nil {
			return nil, err
		}
		return u.Groups, nil
	}}
	body, _ := json.Marshal(map[string]any{"name": "api", "driver": "http", "secret": apiToken,
		"config": map[string]any{"baseUrl": h.api.URL, "auth": "bearer", "private": true, "note": "Issues only.", "docs": "https://docs.example.com/api", "checkPath": "/items"},
		"grants": []map[string]any{{"kind": "email", "value": "alice@example.com", "all": false, "scope": []map[string]string{
			{"method": "GET", "path": "/items"}, {"method": "GET", "path": "/status/*"}, {"method": "GET", "path": "/wrapped"}, {"method": "POST", "path": "/echo"}}}}})
	rr, out := f.do(t, call{method: "POST", path: "/api/v1/admin/connectors", user: "admin", body: string(body)})
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	h.sourceID = out["id"].(string)
	return h
}

const issuesFile = `queries:
  issues:
    source: api
    path: /items
    fields: [title]
    listed: true
    description: The open issues.
  mine:
    source: api
    path: /items
    query: { who: "{{viewer_email}}" }
  broken:
    source: api
    path: /status/500
    listed: true
    description: A call the API fails.
`

func TestMemberListingShowsAnHTTPSource(t *testing.T) {
	h := newHTTPAPI(t)
	rr, out := h.do(t, call{method: "GET", path: "/api/v1/connectors", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	srcs := out["sources"].([]any)
	require.Len(t, srcs, 1)
	s := srcs[0].(map[string]any)
	require.Equal(t, "api", s["name"])
	require.Equal(t, "http", s["kind"])
	require.Equal(t, h.api.URL, s["baseUrl"])
	require.Equal(t, "Issues only.", s["note"])
	require.Equal(t, "https://docs.example.com/api", s["docs"])
	scope := s["scope"].(map[string]any)["scope"].([]any)
	require.Len(t, scope, 4)
	require.Equal(t, map[string]any{"method": "GET", "path": "/items"}, scope[0])
	require.Nil(t, s["connected"], "nobody connects to a source with a credential of its own")
	require.NotContains(t, rr.Body.String(), apiToken)

	rr, out = h.do(t, call{method: "GET", path: "/api/v1/connectors/api", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "http", out["kind"])
	require.Equal(t, h.api.URL, out["baseUrl"])
	require.Len(t, out["scope"].(map[string]any)["scope"], 4)
}

func TestMemberListingHidesAnHTTPSourceWithoutAGrant(t *testing.T) {
	h := newHTTPAPI(t)
	rr, out := h.do(t, call{method: "GET", path: "/api/v1/connectors", user: "bob"})
	require.Equal(t, http.StatusOK, rr.Code)
	require.Empty(t, out["sources"])
	rr, _ = h.do(t, call{method: "GET", path: "/api/v1/connectors/api", user: "bob"})
	require.Equal(t, http.StatusNotFound, rr.Code)
	rr, _ = h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "bob", body: `{"path":"/items"}`, contentType: "application/json"})
	require.Equal(t, http.StatusNotFound, rr.Code)
	require.Zero(t, h.api.Count())
}

func TestRunCall(t *testing.T) {
	h := newHTTPAPI(t)
	run := func(body string) (int, map[string]any, string) {
		rr, out := h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "alice", body: body, contentType: "application/json"})
		return rr.Code, out, rr.Body.String()
	}
	code, out, raw := run(`{"path":"/items","fields":["title"]}`)
	require.Equal(t, http.StatusOK, code, raw)
	require.Equal(t, []any{map[string]any{"title": "first"}, map[string]any{"title": "second"}, map[string]any{"title": "third"}}, out["result"])
	require.NotEmpty(t, out["fetchedAt"])

	code, out, raw = run(`{"path":"/wrapped","pick":"data.items","fields":["id"]}`)
	require.Equal(t, http.StatusOK, code, raw)
	require.Len(t, out["result"], 3)

	code, _, raw = run(`{"method":"POST","path":"/echo","query":{"a":[1,2]},"body":{"jql":"x"}}`)
	require.Equal(t, http.StatusOK, code, raw)
	require.Equal(t, "POST", h.api.Last().Method)
	require.Equal(t, "a=1&a=2", h.api.Last().RawQuery)
	require.JSONEq(t, `{"jql":"x"}`, h.api.Last().Body)

	code, out, _ = run(`{"path":"/other"}`)
	require.Equal(t, http.StatusBadRequest, code)
	require.Contains(t, out["detail"], "calls GET /other, which your grants on source api do not cover")

	code, out, _ = run(`{"path":"/status/404"}`)
	require.Equal(t, http.StatusBadGateway, code)
	require.Equal(t, "upstream_refused", out["code"])
	require.Contains(t, out["detail"], "refused the call (404)")
	require.Contains(t, out["detail"], "the api says no", "the person trying reads what the API said")

	for _, bad := range []string{`{}`, `{"sql":"SELECT 1"}`, `{"path":"/items","tool":"x"}`, `{"path":"/items","method":"DELETE"}`, `{"path":"/items","nope":1}`} {
		code, _, raw = run(bad)
		require.Equal(t, http.StatusBadRequest, code, "%s: %s", bad, raw)
	}
}

func TestPublishedCallsAndTheirRows(t *testing.T) {
	h := newHTTPAPI(t)
	h.publishQueries(t, "board", issuesFile)

	rr, out := h.do(t, call{method: "GET", path: "/api/v1/drops/board/queries", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var issues map[string]any
	for _, q := range out["queries"].([]any) {
		if q.(map[string]any)["name"] == "issues" {
			issues = q.(map[string]any)
		}
	}
	require.NotNil(t, issues)
	require.Equal(t, "approved", issues["state"])
	require.Equal(t, map[string]any{"method": "GET", "path": "/items", "fields": []any{"title"}}, issues["request"])
	require.Len(t, issues["boundTo"], 1, "a call runs under a grant, and says which")

	rr, out = h.do(t, call{method: "GET", path: "/api/v1/admin/queries", user: "admin"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	var row map[string]any
	for _, it := range out["items"].([]any) {
		if it.(map[string]any)["name"] == "issues" {
			row = it.(map[string]any)
		}
	}
	require.NotNil(t, row, "the admin's list has the call")
	require.Equal(t, "GET", row["request"].(map[string]any)["method"])
	require.Equal(t, "/items", row["request"].(map[string]any)["path"])
	require.Len(t, row["boundTo"], 1)
	require.NotContains(t, rr.Body.String(), apiToken)

	// A call no grant covers refuses the publish, naming the call.
	refusal := h.refusedPublish(t, "other", "queries:\n  x:\n    source: api\n    path: /secret\n")
	require.Contains(t, refusal, "query x calls GET /secret, which your grants on source api do not cover")
}

func TestListedCall(t *testing.T) {
	h := newHTTPAPI(t)
	h.publishQueries(t, "board", issuesFile)

	rr, out := h.do(t, call{method: "GET", path: "/api/v1/listed-queries?drop=board", user: "alice"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	kinds := map[string]string{}
	for _, q := range out["matches"].([]any) {
		m := q.(map[string]any)
		kinds[m["query"].(string)] = m["kind"].(string)
	}
	require.Equal(t, map[string]string{"issues": "http", "broken": "http"}, kinds, "a listed call is found, by its kind")

	code, ans, raw := h.ask(t, "alice", "board", "issues", `{}`)
	require.Equal(t, http.StatusOK, code, raw)
	require.Len(t, ans["result"], 3)

	// An API that fails an asked call is told as a page's visitor is told: which way, never its words.
	code, ans, raw = h.ask(t, "alice", "board", "broken", `{}`)
	require.Equal(t, http.StatusBadGateway, code, raw)
	require.Equal(t, "upstream_failed", ans["code"])
	require.NotContains(t, raw, "the api says no")

	// A POST cannot be listed.
	refusal := h.refusedPublish(t, "posts", "queries:\n  s:\n    source: api\n    method: POST\n    path: /echo\n    listed: true\n    description: Search.\n")
	require.Contains(t, refusal, "a listed call is a GET")
}

func TestAdminTestsAnHTTPSource(t *testing.T) {
	h := newHTTPAPI(t)
	rr, out := h.do(t, call{method: "POST", path: "/api/v1/admin/connectors/" + h.sourceID + "/test", user: "admin", body: "{}", contentType: "application/json"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, true, out["ok"])
	require.EqualValues(t, 200, out["status"])
	require.NotNil(t, out["tookMs"])
	require.Equal(t, "Bearer "+apiToken, h.api.Last().Header.Get("Authorization"))
}

func TestSecretIsNeverReturned(t *testing.T) {
	h := newHTTPAPI(t)
	stored, err := h.st.Connectors().GetSource(context.Background(), h.sourceID)
	require.NoError(t, err)
	require.NotEmpty(t, stored.SecretSealed)
	sealed := base64.StdEncoding.EncodeToString(stored.SecretSealed)
	for _, c := range []call{
		{method: "GET", path: "/api/v1/admin/connectors", user: "admin"},
		{method: "GET", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin"},
		{method: "PATCH", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin", body: `{"config":{"baseUrl":"` + h.api.URL + `","auth":"bearer","private":true,"note":"Changed."}}`},
		{method: "POST", path: "/api/v1/admin/connectors/" + h.sourceID + "/test", user: "admin", body: "{}", contentType: "application/json"},
		{method: "GET", path: "/api/v1/connectors", user: "alice"},
		{method: "GET", path: "/api/v1/connectors/api", user: "alice"},
	} {
		rr, _ := h.do(t, c)
		require.Less(t, rr.Code, 300, "%s %s: %s", c.method, c.path, rr.Body.String())
		require.NotContains(t, rr.Body.String(), apiToken, "%s %s", c.method, c.path)
		require.NotContains(t, rr.Body.String(), sealed, "%s %s: nor the sealed bytes, under any key", c.method, c.path)
		require.NotContains(t, rr.Body.String(), sealed[:24], "%s %s", c.method, c.path)
	}
}

// The person trying a call reads what a failing API said, and never the credential in it.
func TestRunCallKeepsTheCredentialOutOfAFailure(t *testing.T) {
	h := newHTTPAPI(t)
	rr, out := h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "alice", body: `{"path":"/status/400"}`, contentType: "application/json"})
	require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
	require.Contains(t, out["detail"], "the api says no")
	for _, path := range []string{"/escaped/400", "/reflect/400"} {
		rr, out = h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "admin", body: `{"path":"` + path + `"}`, contentType: "application/json"})
		require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
		require.Contains(t, out["detail"], "[credential]", path)
		require.NotContains(t, rr.Body.String(), "mark-token", path)
	}
}

// A number in a tried call is sent as it was written, however wide.
func TestRunCallKeepsNumbersAsWritten(t *testing.T) {
	h := newHTTPAPI(t)
	rr, _ := h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "alice", contentType: "application/json",
		body: `{"method":"POST","path":"/echo","query":{"id":9007199254740993},"body":{"id":9007199254740993,"html":"<b>&</b>"}}`})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, "id=9007199254740993", h.api.Last().RawQuery)
	require.JSONEq(t, `{"id":9007199254740993,"html":"<b>&</b>"}`, h.api.Last().Body)
	require.Contains(t, h.api.Last().Body, "9007199254740993")
}

// What does not fit the source's kind is refused, not dropped.
func TestRunRefusesWhatDoesNotFitTheKind(t *testing.T) {
	h := newHTTPAPI(t)
	sqlSource(t, h.fixture)
	for name, c := range map[string]struct{ source, body, want string }{
		"a call's path on a database":  {"sales", `{"sql":"SELECT 1 AS one","path":"/items"}`, "is a database"},
		"a call's query on a database": {"sales", `{"sql":"SELECT 1 AS one","query":{"a":1}}`, "is a database"},
		"params on an API":             {"api", `{"path":"/items","params":{"a":"1"}}`, "written out"},
		"a body over the limit":        {"api", `{"method":"POST","path":"/echo","body":{"a":"` + strings.Repeat("x", 70<<10) + `"}}`, "at most 64 KiB"},
	} {
		before := h.api.Count()
		rr, out := h.do(t, call{method: "POST", path: "/api/v1/connectors/" + c.source + "/run", user: "alice", body: c.body, contentType: "application/json"})
		require.Equal(t, http.StatusBadRequest, rr.Code, "%s: %s", name, rr.Body.String())
		require.Contains(t, out["detail"], c.want, name)
		require.Equal(t, before, h.api.Count(), name)
	}
	// An answer over a limit is said in an API's terms, and names the limit it passed: here the
	// server's own, on what it reads, which pick and fields come too late to help.
	rr, out := h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "admin", body: `{"path":"/large/100000"}`, contentType: "application/json"})
	require.Equal(t, http.StatusUnprocessableEntity, rr.Code, rr.Body.String())
	require.Equal(t, "The API answered with more than the 65536 bytes this server reads of one answer, which is counted before pick and fields. Ask the API for less, with its own paging or filters in query.", out["detail"])
}

// Describing an API says every path the caller may call, also beside a grant for everything.
func TestDescribeAnAPIWithEverythingAndMore(t *testing.T) {
	h := newHTTPAPI(t)
	_, src := h.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin"})
	body, _ := json.Marshal(map[string]any{"grantsVersion": src["grantsVersion"], "grants": []map[string]any{
		{"kind": "everyone", "all": true},
		{"kind": "email", "value": "alice@example.com", "all": false, "scope": []map[string]string{{"method": "POST", "path": "/echo"}}}}})
	rr, _ := h.do(t, call{method: "PATCH", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin", body: string(body)})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	for _, path := range []string{"/api/v1/connectors/api", "/api/v1/connectors"} {
		rr, _ = h.do(t, call{method: "GET", path: path, user: "alice"})
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		require.Contains(t, rr.Body.String(), `"scope":{"all":true,"scope":[{"method":"POST","path":"/echo"}]}`, path)
		rr, _ = h.do(t, call{method: "GET", path: path, user: "bob"})
		require.Contains(t, rr.Body.String(), `"scope":{"all":true}`, "%s: bob holds everything, and no POST", path)
	}
}

// A listed call that uses the asker's own address sends each asker theirs.
func TestListedCallUsesTheAskersOwnValues(t *testing.T) {
	h := newHTTPAPI(t)
	h.publishQueries(t, "board", "queries:\n  mine:\n    source: api\n    path: /items\n    query: { who: \"{{viewer_email}}\" }\n    listed: true\n    description: Your own issues.\n")
	for user, email := range map[string]string{"alice": "alice@example.com", "bob": "bob@example.com"} {
		code, _, raw := h.ask(t, user, "board", "mine", `{}`)
		require.Equal(t, http.StatusOK, code, raw)
		require.Equal(t, "who="+url.QueryEscape(email), h.api.Last().RawQuery, user)
	}
}

// Someone trying a call reads why nothing answered, where that is known.
func TestRunCallSaysWhyNothingAnswered(t *testing.T) {
	h := newHTTPAPI(t)
	_, src := h.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin"})
	body, _ := json.Marshal(map[string]any{"secret": apiToken, "config": map[string]any{"baseUrl": "http://127.0.0.1:1", "auth": "bearer", "private": true}})
	rr, _ := h.do(t, call{method: "PATCH", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin", body: string(body)})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	_ = src
	rr, out := h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "alice", body: `{"path":"/items"}`, contentType: "application/json"})
	require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
	require.Equal(t, "upstream_failed", out["code"])
	require.Contains(t, out["detail"], "could not be reached")
	require.Contains(t, out["detail"], "refused the connection")
}

// An admin who reads a call reads what is sent. A browser rounds a number wider than 2^53, so the
// query and the body also come as text, with every number as it was written.
func TestACallsRowCarriesItsQueryAndBodyAsText(t *testing.T) {
	h := newHTTPAPI(t)
	h.publishQueries(t, "board", "queries:\n  find:\n    source: api\n    method: POST\n    path: /echo\n    query: { id: 9007199254740993 }\n    body: { ids: [12345678901234567], html: \"<b>\" }\n")
	for path, list := range map[string]string{"/api/v1/drops/board/queries": "queries", "/api/v1/admin/queries": "items"} {
		rr, out := h.do(t, call{method: "GET", path: path, user: "admin"})
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		var req map[string]any
		for _, q := range out[list].([]any) {
			if q.(map[string]any)["name"] == "find" {
				req = q.(map[string]any)["request"].(map[string]any)
			}
		}
		require.NotNil(t, req, path)
		require.Equal(t, "POST", req["method"], path)
		require.Equal(t, "{\n  \"id\": 9007199254740993\n}", req["queryText"], path)
		require.Equal(t, "{\n  \"html\": \"<b>\",\n  \"ids\": [\n    12345678901234567\n  ]\n}", req["bodyText"], path)
	}
}

// A try's line says where it came from, as every other event does: the agent's tools when they
// sent it, with the request it arrived in.
func TestATriedPostSaysWhereItCameFrom(t *testing.T) {
	h := newHTTPAPI(t)
	var buf bytes.Buffer
	// A copy that writes its events where the test can read them, as eventFixture makes one.
	svc := *h.deps.Admin
	svc.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	h.deps.Admin = &svc
	h.h = New(h.deps)
	h.users["agent"] = &auth.Principal{UserID: "ALICE", Email: "alice@example.com", Name: "Alice", Kind: auth.KindToken}
	try := call{method: "POST", path: "/api/v1/connectors/api/run", user: "agent", body: `{"path":"/echo","method":"POST","body":{"a":1}}`, contentType: "application/json", noOrigin: true}
	tried := func() map[string]any {
		t.Helper()
		var found map[string]any
		for _, e := range events(&buf) {
			if e["event"] == "connector.call.try" {
				found = e
			}
		}
		require.NotNil(t, found, buf.String())
		return found
	}

	rr, _ := h.doWithHeaders(t, try, map[string]string{"Authorization": "Bearer odp_test", ClientHeader: MCPClientPrefix + "1.0.0", "User-Agent": "an-agent/1"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	e := tried()
	require.Equal(t, obs.SourceMCP, e["source"])
	require.Equal(t, "ALICE", e["actor"])
	require.Equal(t, "an-agent/1", e["ua"])

	buf.Reset()
	rr, _ = h.doWithHeaders(t, try, map[string]string{"Authorization": "Bearer odp_test"})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	require.Equal(t, obs.SourceAPI, tried()["source"])
}

// An asked call whose answer the server stopped reading says so: the source's limit was not the
// one it passed.
func TestAnAskedCallSaysWhichLimitItsAnswerPassed(t *testing.T) {
	h := newHTTPAPI(t)
	_, src := h.do(t, call{method: "GET", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin"})
	body, _ := json.Marshal(map[string]any{"grantsVersion": src["grantsVersion"], "grants": []map[string]any{{"kind": "everyone", "all": true}}})
	rr, _ := h.do(t, call{method: "PATCH", path: "/api/v1/admin/connectors/" + h.sourceID, user: "admin", body: string(body)})
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	h.publishQueries(t, "board", "queries:\n  big:\n    source: api\n    path: /large/100000\n    listed: true\n    description: More than is read.\n")

	code, ans, raw := h.ask(t, "alice", "board", "big", `{}`)
	require.Equal(t, http.StatusUnprocessableEntity, code, raw)
	require.Equal(t, "too_large", ans["code"])
	require.Equal(t, "Query big's answer is larger than this server reads of one answer from an API. Ask with narrower inputs.", ans["detail"])
}

// A pick that finds nothing fails a try with the code a page gets for it, so a client can tell it
// from the ways an API fails, each of which has a code of its own.
func TestATriedCallWhosePickFindsNothingHasACode(t *testing.T) {
	h := newHTTPAPI(t)
	rr, out := h.do(t, call{method: "POST", path: "/api/v1/connectors/api/run", user: "alice", body: `{"path":"/wrapped","pick":"nope.items"}`, contentType: "application/json"})
	require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
	require.Equal(t, "source_failed", out["code"])
	require.Contains(t, out["detail"], `pick: the answer has no key "nope"`)
}

// A call its grant no longer covers is served to nobody from the moment the grant changes, before
// any re-check has written that down. The drop's own list says the same, so its owner is not shown
// a call that runs while its visitors are told it is blocked.
func TestADropsListSaysACallItsGrantNoLongerCoversIsBlocked(t *testing.T) {
	h := newHTTPAPI(t)
	h.publishQueries(t, "board", issuesFile)
	state := func() any {
		t.Helper()
		rr, out := h.do(t, call{method: "GET", path: "/api/v1/drops/board/queries", user: "alice"})
		require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
		for _, q := range out["queries"].([]any) {
			if q.(map[string]any)["name"] == "issues" {
				return q.(map[string]any)["state"]
			}
		}
		t.Fatal("the list has no call named issues")
		return nil
	}
	require.Equal(t, "approved", state())

	// The grant is narrowed in the store alone: what a save leaves behind when its re-check fails.
	ctx := context.Background()
	src, err := h.st.Connectors().GetSource(ctx, h.sourceID)
	require.NoError(t, err)
	narrowed := src.Grants
	narrowed[0].Scope = []store.ScopeEntry{{Method: "GET", Path: "/wrapped"}}
	_, err = h.st.Connectors().SetGrants(ctx, src.ID, narrowed, src.GrantsVersion)
	require.NoError(t, err)
	require.Equal(t, "blocked", state())
}
