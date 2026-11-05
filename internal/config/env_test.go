package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEnvName(t *testing.T) {
	require.Equal(t, "DROPSHELF_SERVER_BASE_DOMAIN", EnvName("server", "baseDomain"))
	require.Equal(t, "DROPSHELF_AUTH_OIDC_CLIENT_SECRET", EnvName("auth", "oidc", "clientSecret"))
	require.Equal(t, "DROPSHELF_DEPLOY_MAX_ZIP_BYTES", EnvName("deploy", "maxZipBytes"))
	require.Equal(t, "DROPSHELF_SERVER_PUBLIC_BASE_URL", EnvName("server", "publicBaseURL"))
	require.Equal(t, "DROPSHELF_DEPLOY_LEASE_TTL", EnvName("deploy", "leaseTTL"), "runs of capitals stay one word")
	require.Equal(t, "DROPSHELF_AUTH_OIDC_CLIENT_ID", EnvName("auth", "oidc", "clientId"))
	require.Equal(t, "DROPSHELF_DEPLOY_KEEP_HISTORY", EnvName("deploy", "keepHistory"))
}

func TestApplyEnvOverridesEveryKind(t *testing.T) {
	c := Default()
	err := applyEnv(c, envMap(map[string]string{
		"DROPSHELF_SERVER_BASE_DOMAIN":          "drop.example.com",
		"DROPSHELF_SERVER_LISTEN":               ":9999",
		"DROPSHELF_DATABASE_AUTO_MIGRATE":       "false",
		"DROPSHELF_DEPLOY_MAX_FILES":            "10",
		"DROPSHELF_DEPLOY_MAX_ZIP_BYTES":        "10MB",
		"DROPSHELF_AUTH_SESSION_TTL":            "2h",
		"DROPSHELF_SLUGS_RESERVED":              "a, b,c",
		"DROPSHELF_AUTH_SESSION_SECRETS":        "s1,s2",
		"DROPSHELF_RETENTION_PRESETS":           "1d,3d",
		"DROPSHELF_STORAGE_S3_FORCE_PATH_STYLE": "true",
		"DROPSHELF_DEPLOY_KEEP_HISTORY":         "3",
	}))
	require.NoError(t, err)
	require.Equal(t, 3, c.Deploy.KeepHistory, "the variable is derived from the key, not hand-written")
	require.Equal(t, "drop.example.com", c.Server.BaseDomain)
	require.Equal(t, ":9999", c.Server.Listen)
	require.False(t, c.Database.AutoMigrate)
	require.Equal(t, 10, c.Deploy.MaxFiles)
	require.Equal(t, Bytes(10<<20), c.Deploy.MaxZipBytes)
	require.Equal(t, 2*time.Hour, c.Auth.Session.TTL.D())
	require.Equal(t, []string{"a", "b", "c"}, c.Slugs.Reserved)
	require.Equal(t, []string{"s1", "s2"}, c.Auth.Session.Secrets)
	require.Equal(t, []Duration{days(1), days(3)}, c.Retention.Presets)
	require.True(t, c.Storage.S3.ForcePathStyle)
}

func TestApplyEnvReportsBadValues(t *testing.T) {
	c := Default()
	err := applyEnv(c, envMap(map[string]string{"DROPSHELF_DEPLOY_MAX_FILES": "lots"}))
	require.ErrorContains(t, err, "DROPSHELF_DEPLOY_MAX_FILES")
}

func TestEnvWinsOverFile(t *testing.T) {
	yaml := "server:\n  baseDomain: file.example.com\n  publicBaseURL: https://file.example.com\ndatabase: { url: \"postgres://dropshelf@localhost/dropshelf\" }\nstorage: { driver: fs }\nauth: { provider: none }\n"
	// Both keys move together: validation ties publicBaseURL's host to baseDomain.
	c, err := Parse([]byte(yaml), envMap(map[string]string{
		"DROPSHELF_SERVER_BASE_DOMAIN":     "env.example.com",
		"DROPSHELF_SERVER_PUBLIC_BASE_URL": "https://env.example.com",
	}))
	require.NoError(t, err)
	require.Equal(t, "env.example.com", c.Server.BaseDomain)
	require.Equal(t, "https://env.example.com", c.Server.PublicBaseURL)
}
