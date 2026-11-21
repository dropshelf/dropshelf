package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	srvconfig "github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind"
	"github.com/dropshelf/dropshelf/internal/connector/mcpkind/mcptest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// mcpServer is a real server with connectors on and one MCP source, company-mcp, that takes a token
// and allows the tool whoami.
func mcpServer(t *testing.T) (*realServer, *mcptest.Server) {
	t.Helper()
	s := newRealServer(t, func(c *srvconfig.Config) {
		c.Connectors.Enabled = true
		c.Connectors.Secrets = []string{"0123456789abcdef0123456789abcdef"}
		c.Connectors.MCP.AllowHTTP = true
	})
	fake := mcptest.New()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fake.Handler().ServeHTTP(w, r) }))
	t.Cleanup(hs.Close)
	fake.Base = hs.URL
	hs.Config.Handler = fake.Handler()
	fake.AddToken("tok-alice", "alice")
	cfg, err := json.Marshal(mcpkind.Config{URL: fake.URL(), Auth: mcpkind.AuthToken, Tools: []string{"whoami"}})
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, s.st.Connectors().CreateSource(context.Background(), &store.ConnectorSource{ID: ulid.Make().String(), Name: "company-mcp",
		Kind: "mcp", Driver: mcpkind.Driver, Config: cfg, CacheDefault: 15 * time.Minute, CacheMin: time.Minute, Timeout: 10 * time.Second,
		MaxRows: 1, MaxConcurrent: 2, MaxBytes: 1 << 20, CreatedAt: now, UpdatedAt: now}))
	return s, fake
}

func TestConnectionsListConnectAndDisconnect(t *testing.T) {
	s, _ := mcpServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())

	require.Equal(t, ExitOK, e.run("connections"), e.err.String())
	require.Contains(t, e.out.String(), "company-mcp")
	require.Contains(t, e.out.String(), "not connected")

	e.stdin = "wrong\n"
	require.NotEqual(t, ExitOK, e.run("connections", "connect", "company-mcp", "--token"))
	e.stdin = "tok-alice\n"
	require.Equal(t, ExitOK, e.run("connections", "connect", "company-mcp", "--token"), e.err.String())
	require.NotContains(t, e.out.String()+e.err.String(), "tok-alice", "the token is never echoed")
	e.stdin = ""

	require.Equal(t, ExitOK, e.run("connections", "--json"), e.err.String())
	var out struct {
		Connections []struct{ Source, State string }
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &out), e.out.String())
	require.Len(t, out.Connections, 1)
	require.Equal(t, "connected", out.Connections[0].State)

	require.Equal(t, ExitOK, e.run("connections", "disconnect", "company-mcp"), e.err.String())
	require.Equal(t, ExitOK, e.run("connections"), e.err.String())
	require.Contains(t, e.out.String(), "not connected")
	require.NotEqual(t, ExitOK, e.run("connections", "connect", "no-such-source", "--token"))
}

// A version with calls is made with no confirmation and no connection: each visitor's call runs
// on their own connection.
func TestPushWithCallsNeedsNoConfirmation(t *testing.T) {
	s, _ := mcpServer(t)
	e := newTEnv(t)
	s.signIn(e, s.alice())
	write(t, e.dir, map[string]string{"index.html": "<h1>sales</h1>",
		"_dropshelf/queries.yaml": "queries:\n  me: { source: company-mcp, tool: whoami }\n"})
	require.Equal(t, ExitOK, e.run("push", "--type", "site", "--slug", "sales", "--note", "first"), e.err.String())
}
