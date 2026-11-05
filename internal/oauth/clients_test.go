package oauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/config"
)

// docServer serves client metadata documents over TLS and counts what it was asked for.
type docServer struct {
	srv    *httptest.Server
	hits   atomic.Int32
	status atomic.Int32
	cache  string
	edit   func(id string, doc map[string]any)
	raw    string
}

func newDocServer(t *testing.T) *docServer {
	d := &docServer{}
	d.status.Store(http.StatusOK)
	d.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.hits.Add(1)
		if r.URL.Path == "/redirect.json" {
			http.Redirect(w, r, "/clients/a.json", http.StatusFound)
			return
		}
		if s := int(d.status.Load()); s != http.StatusOK {
			w.WriteHeader(s)
			return
		}
		if d.cache != "" {
			w.Header().Set("Cache-Control", d.cache)
		}
		if d.raw != "" {
			_, _ = w.Write([]byte(d.raw))
			return
		}
		id := d.srv.URL + r.URL.Path
		doc := map[string]any{"client_id": id, "client_name": "Test Client", "redirect_uris": []string{"http://127.0.0.1/callback"},
			"token_endpoint_auth_method": "none"}
		if d.edit != nil {
			d.edit(id, doc)
		}
		_ = json.NewEncoder(w).Encode(doc)
	}))
	t.Cleanup(d.srv.Close)
	return d
}

func (d *docServer) clients(c *clock) *Clients {
	return NewClients([]config.OAuthClient{{IDPrefix: d.srv.URL + "/clients/"}, {ID: d.srv.URL + "/redirect.json"}}, d.srv.Client(), c.now, nil, nil)
}

func TestClientsAllowlist(t *testing.T) {
	c := NewClients([]config.OAuthClient{
		{ID: "https://claude.ai/oauth/claude-code-client-metadata"},
		{IDPrefix: "https://chatgpt.com/oauth/codex/"},
	}, nil, time.Now, nil, nil)
	for id, want := range map[string]bool{
		"https://claude.ai/oauth/claude-code-client-metadata":   true,
		"https://chatgpt.com/oauth/codex/client.json":           true,
		"https://chatgpt.com/oauth/codex/abc123/client.json":    true,
		"https://claude.ai/oauth/claude-code-client-metadata/x": false,
		"https://chatgpt.com/oauth/codex/":                      false, // the prefix itself
		"https://chatgpt.com/oauth/codex/dir/":                  false,
		"https://chatgpt.com/oauth/codex/../evil.json":          false,
		"https://chatgpt.com/oauth/codex/%2e%2e/evil.json":      false,
		"https://chatgpt.com/oauth/codexevil.json":              false,
		"http://chatgpt.com/oauth/codex/client.json":            false,
		"https://chatgpt.com/oauth/codex/client.json?x=1":       false,
		"https://user@chatgpt.com/oauth/codex/client.json":      false,
		"https://chatgpt.com.evil/oauth/codex/client.json":      false,
	} {
		_, got := c.allowed(id)
		require.Equal(t, want, got, id)
	}
}

func TestClientsFetchesValidatesAndCaches(t *testing.T) {
	d := newDocServer(t)
	c := &clock{t: time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)}
	cl := d.clients(c)
	id := d.srv.URL + "/clients/a.json"

	got, err := cl.Get(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, "Test Client", got.Name)
	require.Equal(t, []string{"http://127.0.0.1/callback"}, got.RedirectURIs)
	_, err = cl.Get(context.Background(), id)
	require.NoError(t, err)
	require.EqualValues(t, 1, d.hits.Load(), "a fresh document is served from the cache")

	c.add(defaultCacheTTL + time.Second)
	_, err = cl.Get(context.Background(), id)
	require.NoError(t, err)
	require.EqualValues(t, 2, d.hits.Load(), "an hour later it is fetched again")

	// The vendor goes down: the cached copy carries on for a day, then sign-in stops.
	d.status.Store(http.StatusServiceUnavailable)
	c.add(defaultCacheTTL + time.Second)
	_, err = cl.Get(context.Background(), id)
	require.NoError(t, err, "a failed refetch falls back to the copy it has")
	c.add(staleFor)
	_, err = cl.Get(context.Background(), id)
	require.ErrorIs(t, err, errClientUnavailable, "but not for ever")

	_, err = cl.Get(context.Background(), "https://elsewhere.example/clients/a.json")
	require.ErrorIs(t, err, errClientNotAllowed)
}

func TestClientsRefuseBadDocuments(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(id string, doc map[string]any)
		raw  string
		path string
	}{
		"names another client":     {edit: func(_ string, d map[string]any) { d["client_id"] = "https://evil.example/c.json" }},
		"no name":                  {edit: func(_ string, d map[string]any) { d["client_name"] = "  " }},
		"no redirect URIs":         {edit: func(_ string, d map[string]any) { d["redirect_uris"] = []string{} }},
		"plain http elsewhere":     {edit: func(_ string, d map[string]any) { d["redirect_uris"] = []string{"http://evil.example/cb"} }},
		"confidential client":      {edit: func(_ string, d map[string]any) { d["token_endpoint_auth_method"] = "client_secret_basic" }},
		"not JSON":                 {raw: "<html>"},
		"too big":                  {raw: `{"client_name":"` + strings.Repeat("x", maxDocBytes) + `"}`},
		"redirect is not followed": {path: "/redirect.json"},
	} {
		d := newDocServer(t)
		d.edit, d.raw = tc.edit, tc.raw
		path := "/clients/a.json"
		if tc.path != "" {
			path = tc.path
		}
		_, err := d.clients(&clock{t: time.Now()}).Get(context.Background(), d.srv.URL+path)
		require.ErrorIs(t, err, errClientUnavailable, name)
	}
}

func TestClientsLongNamesAreCut(t *testing.T) {
	d := newDocServer(t)
	d.edit = func(_ string, doc map[string]any) { doc["client_name"] = strings.Repeat("é", 100) }
	got, err := d.clients(&clock{t: time.Now()}).Get(context.Background(), d.srv.URL+"/clients/a.json")
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("é", maxNameRunes), got.Name)
}

func TestPinnedClientsAreNeverFetched(t *testing.T) {
	d := newDocServer(t)
	id := d.srv.URL + "/clients/pinned.json"
	cl := NewClients([]config.OAuthClient{{ID: id, Name: "Pinned", RedirectURIs: []string{"http://localhost/callback"}}}, d.srv.Client(), time.Now, nil, nil)
	got, err := cl.Get(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, "Pinned", got.Name)
	require.Zero(t, d.hits.Load(), "an instance with no way out never calls out")
}

func TestCacheTTL(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"":                         defaultCacheTTL,
		"max-age=60":               minCacheTTL,
		"public, max-age=7200":     2 * time.Hour,
		"max-age=9999999":          maxCacheTTL,
		"no-store":                 defaultCacheTTL,
		`max-age="600", immutable`: 10 * time.Minute,
		"max-age=nope":             defaultCacheTTL,
	} {
		require.Equal(t, want, cacheTTL(header), header)
	}
}
