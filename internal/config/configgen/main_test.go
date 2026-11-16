package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildReadsEverythingFromTheCode(t *testing.T) {
	ref, err := build("..")
	require.NoError(t, err)

	keys := map[string]Key{}
	for _, k := range ref.Keys {
		keys[k.Key] = k
	}

	base := keys["server.baseDomain"]
	require.Equal(t, "DROPSHELF_SERVER_BASE_DOMAIN", base.Env)
	require.True(t, base.Required, "Validate names it on the defaults")
	require.NotEmpty(t, base.Description)

	upload := keys["server.timeouts.upload"]
	require.Equal(t, "duration", upload.Type)
	require.Equal(t, "15m", upload.Default)
	require.False(t, upload.Required)

	require.True(t, keys["auth.oidc.clientSecret"].Secret, "Redacted hides it")
	require.True(t, keys["database.url"].Secret, "Redacted hides its password")
	require.False(t, keys["server.listen"].Secret)

	// A list of objects documents its items, which no variable can set.
	clients := keys["auth.oauth.clients"]
	require.Equal(t, "list of objects", clients.Type)
	for k, v := range keys {
		if len(k) > len("auth.oauth.clients[].") && k[:len("auth.oauth.clients[].")] == "auth.oauth.clients[]." {
			require.Empty(t, v.Env, k)
		}
	}
}
