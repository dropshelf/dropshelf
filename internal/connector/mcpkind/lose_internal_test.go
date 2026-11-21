package mcpkind

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/lifecycletest"
	"github.com/dropshelf/dropshelf/internal/store"
)

// A call fails with the member's old token just as they sign in again. The failure is about the
// connection that was used, not the one that replaced it: the new one stays connected.
func TestLoseSparesAConnectionMadeSince(t *testing.T) {
	st := lifecycletest.Postgres(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)
	u := &store.User{ID: ulid.Make().String(), Email: "kari@example.com", Name: "Kari", CreatedAt: t0, LastLoginAt: t0}
	require.NoError(t, st.Users().Create(ctx, u))
	src := &store.ConnectorSource{ID: ulid.Make().String(), Name: "company-mcp", Kind: "mcp", Driver: Driver,
		Config: []byte(`{"url":"https://a.example/mcp","auth":"token","tools":[]}`), CacheDefault: time.Minute, CacheMin: time.Minute,
		Timeout: time.Second, MaxRows: 1, MaxConcurrent: 1, MaxBytes: 1, CreatedAt: t0, UpdatedAt: t0}
	require.NoError(t, st.Connectors().CreateSource(ctx, src))
	sealer, err := connector.NewSealer([]string{"0123456789abcdef0123456789abcdef"})
	require.NoError(t, err)
	lost := 0
	now := t0
	c := &Client{Store: st, Sealer: sealer, Now: func() time.Time { return now }, OnLost: func(string, string) { lost++ }}

	require.NoError(t, c.put(ctx, st, src.ID, u.ID, TokenSet{AccessToken: "old", Static: true}))
	used := t0 // the connection a failing call read its token from
	now = t0.Add(time.Minute)
	require.NoError(t, c.put(ctx, st, src.ID, u.ID, TokenSet{AccessToken: "new", Static: true}))

	c.lose(ctx, src.ID, u.ID, used, "the server refused the sign-in")
	conn, err := st.Connectors().GetConnection(ctx, src.ID, u.ID)
	require.NoError(t, err)
	require.Equal(t, store.ConnConnected, conn.State)
	require.Zero(t, lost)

	c.lose(ctx, src.ID, u.ID, now, "the server refused the sign-in")
	conn, err = st.Connectors().GetConnection(ctx, src.ID, u.ID)
	require.NoError(t, err)
	require.Equal(t, store.ConnNeedsReauth, conn.State)
	require.Equal(t, 1, lost)
}
