package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func noEnv(string) (string, bool) { return "", false }

func envMap(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaults(t *testing.T) {
	c := Default()
	require.Equal(t, ":8080", c.Server.Listen)
	require.Equal(t, ":9090", c.Server.MetricsListen)
	require.Equal(t, "sqlite", c.Database.Driver)
	require.Equal(t, "oidc", c.Auth.Provider, "open access is never the default")
	require.Equal(t, Bytes(100<<20), c.Deploy.MaxZipBytes)
	require.Equal(t, Bytes(500<<20), c.Deploy.MaxTotalBytes)
	require.Equal(t, 4, c.Deploy.MaxConcurrentDeploys)
	require.Equal(t, 2*time.Minute, c.Deploy.LeaseTTL.D())
	require.Equal(t, "7d", c.Retention.Default.String())
	require.Equal(t, Bytes(128<<20), c.Cache.MaxBytes)
	require.Equal(t, Bytes(40<<20), c.Cache.ManifestMaxBytes, "the two caches together stay inside the memory budget")
	require.Contains(t, c.Slugs.Reserved, "login")
	require.Equal(t, 100, c.Limits.MaxSitesPerUser)
}

func TestParseMinimalFile(t *testing.T) {
	yaml := `
server:
  baseDomain: drop.example.com
  publicBaseURL: https://drop.example.com
storage: { driver: fs }
auth: { provider: none }
`
	c, err := Parse([]byte(yaml), noEnv)
	require.NoError(t, err)
	require.Equal(t, "drop.example.com", c.Server.BaseDomain)
	require.Equal(t, "https://drop.example.com", c.Server.PublicOrigin())
	require.Equal(t, ":8080", c.Server.Listen, "defaults survive partial files")
}

func TestSiteURL(t *testing.T) {
	prod := ServerConfig{BaseDomain: "drop.example.com", PublicBaseURL: "https://drop.example.com"}
	require.Equal(t, "https://foo.drop.example.com", prod.SiteURL("foo"))
	dev := ServerConfig{BaseDomain: "drop.localhost", PublicBaseURL: "http://drop.localhost:8080"}
	require.Equal(t, "http://foo.drop.localhost:8080", dev.SiteURL("foo"), "the public port carries over")
}

func TestSiteURLIsNormalised(t *testing.T) {
	shouty := ServerConfig{BaseDomain: "Drop.Example.COM", PublicBaseURL: "HTTPS://Drop.Example.COM:443"}
	require.Equal(t, "https://foo.drop.example.com", shouty.SiteURL("foo"), "no uppercase and no default port")
	require.Equal(t, "", ServerConfig{BaseDomain: "drop.example.com"}.SiteURL("foo"), "no public URL, no site URL")
}

// PublicOrigin is compared for equality against the browser's Origin header, which is always a
// lowercase host with the scheme's default port left out.
func TestPublicOriginMatchesBrowserSerialisation(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"https://drop.example.com", "https://drop.example.com"},
		{"HTTPS://Drop.Example.COM", "https://drop.example.com"},
		{"https://drop.example.com:443", "https://drop.example.com"},
		{"http://drop.localhost:80", "http://drop.localhost"},
		{"https://drop.example.com:8443", "https://drop.example.com:8443"},
		{"http://drop.localhost:8080", "http://drop.localhost:8080"},
		{"", ""},
		{"://nope", ""},
	} {
		require.Equal(t, tc.want, ServerConfig{PublicBaseURL: tc.raw}.PublicOrigin(), tc.raw)
	}
}

func TestParseExpandsEnvReferences(t *testing.T) {
	yaml := `
server:
  baseDomain: drop.example.com
  publicBaseURL: https://drop.example.com
database:
  url: ${DROPSHELF_DATABASE_URL}
storage:
  driver: fs
  s3:
    region: ${MISSING_REGION:-eu-north-1}
auth: { provider: none }
`
	c, err := Parse([]byte(yaml), envMap(map[string]string{"DROPSHELF_DATABASE_URL": "file:/data/x.db"}))
	require.NoError(t, err)
	require.Equal(t, "file:/data/x.db", c.Database.URL)
	require.Equal(t, "eu-north-1", c.Storage.S3.Region)
}

func TestParseMissingEnvReferenceIsAnError(t *testing.T) {
	yaml := "server:\n  baseDomain: drop.example.com\n  publicBaseURL: https://drop.example.com\nstorage: { driver: fs }\nauth: { provider: none }\ndatabase:\n  url: ${NOPE}\n"
	_, err := Parse([]byte(yaml), noEnv)
	require.ErrorContains(t, err, "NOPE")
}

func TestLoadReadsFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(p, []byte("server:\n  baseDomain: drop.example.com\n  publicBaseURL: https://drop.example.com\nstorage: { driver: fs }\nauth: { provider: none }\n"), 0o600))
	c, err := Load(p, noEnv)
	require.NoError(t, err)
	require.Equal(t, "drop.example.com", c.Server.BaseDomain)
}
