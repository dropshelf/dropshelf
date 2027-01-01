package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

// A query on a source of a kind this build does not have, as a newer release would have written
// both, is answered as a failure: nothing panics, and nothing is written about the query.
func TestConnectAnswersForAnUnknownKind(t *testing.T) {
	f, _ := connectFixture(t)
	ctx := context.Background()
	now := time.Now()
	vault := &store.ConnectorSource{ID: ulid.Make().String(), Name: "vault", Kind: "future", Driver: "future", Config: json.RawMessage(`{"x":1}`),
		CacheDefault: time.Minute, CacheMin: time.Second, Timeout: time.Second, MaxRows: 100, MaxBytes: 1 << 20, MaxConcurrent: 4,
		CreatedAt: now, UpdatedAt: now}
	require.NoError(t, f.st.Connectors().CreateSource(ctx, vault))
	hash := f.query(t, f.live.ID, vault, "later", "SELECT 1 AS one", store.QueryApproved)

	rr := f.platform("GET", "dash", "/_dropshelf/connect/vault/later", "ALICE", "", nil)
	require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
	code, _ := problemOf(t, rr)
	require.Equal(t, "source_failed", code, "it failed; it is not blocked, since this server cannot say")

	a, err := f.st.Connectors().GetApproval(ctx, f.drop.ID, vault.ID, hash)
	require.NoError(t, err)
	require.Equal(t, store.QueryApproved, a.State)
}

// What a failed source said is quoted to a drop's managers as the words of what it is: a database's
// as the database's, any other source's as the source's.
func TestAFailedSourceIsNamedAsWhatItIs(t *testing.T) {
	f, src := connectFixture(t)
	f.query(t, f.live.ID, src, "boom", "SELECT 1/0 AS x", store.QueryApproved)
	rr := f.platformOnVersion("GET", "dash", f.live.Version, "/_dropshelf/connect/sales/boom", "U", "", nil)
	require.Equal(t, http.StatusBadGateway, rr.Code, rr.Body.String())
	code, detail := problemOf(t, rr)
	require.Equal(t, "source_failed", code)
	require.Contains(t, detail, "The database said: ")
	rr = f.platform("GET", "dash", "/_dropshelf/connect/sales/boom", "ALICE", "", nil)
	_, detail = problemOf(t, rr)
	require.NotContains(t, detail, "said", "a visitor is not told the source's words")

	c := newCallFixture(t)
	c.connect("ALICE", "alice")
	c.call("who", "whoami", `{}`)
	// The server sends its callers elsewhere, which the client refuses to follow: the source failed.
	c.srv.RedirectTo("https://elsewhere.example.com/mcp")
	rr = c.platformOnVersion("GET", "dash", c.live.Version, "/_dropshelf/connect/company-mcp/who", "U", "", nil)
	code, detail = problemOf(t, rr)
	require.Equal(t, "source_failed", code, rr.Body.String())
	require.Contains(t, detail, "The source said: ")
	require.NotContains(t, detail, "database")
}
