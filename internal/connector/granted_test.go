package connector

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/store"
)

func TestGrantedOf(t *testing.T) {
	_, ok := GrantedOf(&store.ConnectorSource{Kind: "sql", Driver: "fake"})
	require.True(t, ok, "a source of the sql kind takes grants")
	require.True(t, TakesGrants(&store.ConnectorSource{Kind: "sql", Driver: "fake"}))

	for _, kind := range []string{"mcp", "documents", "future", ""} {
		_, ok := GrantedOf(&store.ConnectorSource{Kind: kind})
		require.False(t, ok, "kind %q takes no grants here", kind)
		require.False(t, TakesGrants(&store.ConnectorSource{Kind: kind}))
	}
}
