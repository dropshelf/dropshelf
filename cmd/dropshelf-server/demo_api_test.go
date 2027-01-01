package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func demoAPIGet(t *testing.T, hs *httptest.Server, method, path, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, string(b)
}

// The demo API answers its one token and nobody else, as an API behind a company credential does.
func TestDemoAPITakesItsToken(t *testing.T) {
	hs := httptest.NewServer(demoAPIHandler("demo-api"))
	defer hs.Close()
	code, body := demoAPIGet(t, hs, "GET", "/v1/services", "demo-api", "")
	require.Equal(t, http.StatusOK, code, body)
	for _, token := range []string{"", "wrong"} {
		code, body = demoAPIGet(t, hs, "GET", "/v1/services", token, "")
		require.Equal(t, http.StatusUnauthorized, code)
		require.JSONEq(t, `{"error":"unauthorized","message":"Send the API token as a bearer token."}`, body)
	}
}

func TestDemoAPIServesServicesAndTheirIncidents(t *testing.T) {
	hs := httptest.NewServer(demoAPIHandler("demo-api"))
	defer hs.Close()
	code, body := demoAPIGet(t, hs, "GET", "/v1/services", "demo-api", "")
	require.Equal(t, http.StatusOK, code)
	var services []map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &services))
	require.Len(t, services, 6)
	var ids []string
	for _, s := range services {
		ids = append(ids, s["id"].(string))
		for _, key := range []string{"id", "name", "state", "uptime", "latency_ms", "region", "owner"} {
			require.Contains(t, s, key, s["id"])
		}
		require.Contains(t, []string{"operational", "degraded", "down"}, s["state"])
	}
	require.Equal(t, []string{"pairing", "playback", "search", "sign-in", "payments", "catalogue"}, ids)

	code, body = demoAPIGet(t, hs, "GET", "/v1/services/pairing/incidents", "demo-api", "")
	require.Equal(t, http.StatusOK, code)
	var incidents []map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &incidents))
	require.Len(t, incidents, 3)
	for _, key := range []string{"id", "title", "status", "started_at", "minutes", "summary"} {
		require.Contains(t, incidents[0], key)
	}
	code, body = demoAPIGet(t, hs, "GET", "/v1/services/pairing/incidents?status=resolved", "demo-api", "")
	require.Equal(t, http.StatusOK, code)
	require.NoError(t, json.Unmarshal([]byte(body), &incidents))
	require.Len(t, incidents, 2)

	// What only the team behind the service should read: there, so a grant that leaves it out shows.
	code, body = demoAPIGet(t, hs, "GET", "/v1/services/pairing/oncall", "demo-api", "")
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, body, "phone")

	code, body = demoAPIGet(t, hs, "GET", "/v1/services/nope/incidents", "demo-api", "")
	require.Equal(t, http.StatusNotFound, code)
	require.JSONEq(t, `{"error":"not_found","message":"No such service."}`, body)
	code, _ = demoAPIGet(t, hs, "GET", "/v1/other", "demo-api", "")
	require.Equal(t, http.StatusNotFound, code)
	code, _ = demoAPIGet(t, hs, "DELETE", "/v1/services", "demo-api", "")
	require.Equal(t, http.StatusMethodNotAllowed, code)
}

// A search is a read the API takes as a POST, as many do.
func TestDemoAPISearches(t *testing.T) {
	hs := httptest.NewServer(demoAPIHandler("demo-api"))
	defer hs.Close()
	code, body := demoAPIGet(t, hs, "POST", "/v1/search", "demo-api", `{"q":"pairing"}`)
	require.Equal(t, http.StatusOK, code, body)
	var out struct {
		Total int
		Items []map[string]any
	}
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	require.Equal(t, len(out.Items), out.Total)
	require.NotEmpty(t, out.Items)
	for _, it := range out.Items {
		require.Contains(t, strings.ToLower(it["title"].(string)+" "+it["summary"].(string)+" "+it["service"].(string)), "pairing")
	}
	code, _ = demoAPIGet(t, hs, "POST", "/v1/search", "demo-api", `not json`)
	require.Equal(t, http.StatusBadRequest, code)
	code, _ = demoAPIGet(t, hs, "GET", "/v1/search", "demo-api", "")
	require.Equal(t, http.StatusMethodNotAllowed, code)
}

func TestDemoAPIServerUsage(t *testing.T) {
	var out, errs bytes.Buffer
	require.Equal(t, 2, demoCommand([]string{"demo", "api-server", "extra"}, &out, &errs))
	require.Contains(t, errs.String(), "api-server")
}

const demoAPIConfig = `connectors: { enabled: true, secrets: ["0123456789abcdef0123456789abcdef"], http: { allowHTTP: true } }`

// With connectors on but no demo API named, the status demo says what to set rather than failing.
func TestDemoInstallSkipsTheStatusDemoWithoutAnAPI(t *testing.T) {
	t.Setenv(demoAPIEnv, "")
	cfg := demoConfig(t, true, demoAPIConfig)
	code, rep, errs := installDemos(t, cfg)
	require.Equal(t, 0, code, errs)
	l := rep.line(t, "demo-status")
	require.Equal(t, "skipped", l.Status)
	require.Equal(t, "no demo API: set DROPSHELF_DEMO_API_URL", l.Reason)
}

// With a demo API, the installer registers it as a source with a sealed token and a grant for
// everyone on the two paths the demo reads, and deploys the status demo on it.
func TestDemoInstallDeploysTheStatusDemoOnTheAPI(t *testing.T) {
	// An address inside a network, as the stack's API has: installing calls nothing, and a loopback
	// address is refused when a source is saved.
	const base = "http://10.255.0.9:8091"
	t.Setenv(demoAPIEnv, base)
	cfg := demoConfig(t, true, demoAPIConfig)
	code, rep, errs := installDemos(t, cfg)
	require.Equal(t, 0, code, "%s %+v", errs, rep.Drops)
	l := rep.line(t, "demo-status")
	require.Equal(t, "installed", l.Status, l.Reason)

	st := openDemoStore(t, cfg)
	ctx := context.Background()
	src, err := st.Connectors().GetSourceByName(ctx, "demo-api")
	require.NoError(t, err)
	require.Equal(t, "http", src.Kind)
	require.NotEmpty(t, src.SecretSealed, "the token is sealed")
	require.NotContains(t, string(src.Config), demoAPIToken)
	var c struct {
		BaseURL, Auth, CheckPath string
		Private                  bool
	}
	require.NoError(t, json.Unmarshal(src.Config, &c))
	require.Equal(t, base, c.BaseURL)
	require.Equal(t, "bearer", c.Auth)
	require.True(t, c.Private, "the stack's API is inside its own network")
	require.Equal(t, "/v1/services", c.CheckPath)
	require.Len(t, src.Grants, 1)
	require.Equal(t, "everyone", string(src.Grants[0].Kind))
	require.False(t, src.Grants[0].All)
	var paths []string
	for _, e := range src.Grants[0].Scope {
		paths = append(paths, e.Method+" "+e.Path)
	}
	require.Equal(t, []string{"GET /v1/services", "GET /v1/services/*/incidents"}, paths, "nothing more than the page reads: not the on-call list, not the search")

	drop, err := st.Drops().GetBySlug(ctx, "demo-status")
	require.NoError(t, err)
	qs, err := st.Connectors().DeployQueries(ctx, *drop.CurrentDeployID)
	require.NoError(t, err)
	require.Len(t, qs, 2)
	for _, dq := range qs {
		require.Len(t, dq.BoundTo, 1, "%s runs under the grant for everyone", dq.Name)
		require.Equal(t, "everyone", string(dq.BoundTo[0].Kind))
		require.NotEmpty(t, dq.Request, dq.Name)
		require.True(t, dq.Listed, dq.Name)
	}

	// Again: the source is there already and is reused.
	require.Equal(t, 0, run([]string{"rm", "demo-status", "--yes", "--config", cfg}, &bytes.Buffer{}, &bytes.Buffer{}))
	code, rep, errs = installDemos(t, cfg, "--again")
	require.Equal(t, 0, code, errs)
	require.Equal(t, "installed", rep.line(t, "demo-status").Status)
}
