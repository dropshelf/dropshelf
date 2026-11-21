package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const connectorsHead = "server:\n  baseDomain: drop.example.com\n  publicBaseURL: https://drop.example.com\ndatabase: { url: \"postgres://dropshelf@localhost/dropshelf\" }\nstorage: { driver: fs }\nauth: { provider: none }\n"

var connectorSecret = "0123456789abcdef0123456789abcdef"

func TestConnectorDefaults(t *testing.T) {
	c := Default()
	require.False(t, c.Connectors.Enabled)
	require.Equal(t, Bytes(64<<20), c.Connectors.CacheBytes)
	require.Equal(t, 120, c.Connectors.RunsPerMinutePerDrop)
	d := c.Connectors.Defaults
	require.Equal(t, Duration(15*time.Minute), d.Cache)
	require.Equal(t, Duration(time.Minute), d.MinCache)
	require.Equal(t, 10000, d.MaxRows)
	require.Equal(t, Bytes(5<<20), d.MaxBytes)
	require.Equal(t, Duration(30*time.Second), d.Timeout)
	require.Equal(t, 4, d.MaxConcurrent)
}

func TestConnectorsBlockLoads(t *testing.T) {
	doc := connectorsHead + `connectors:
  enabled: true
  secrets: ["` + connectorSecret + `"]
  cacheBytes: 32MB
  runsPerMinutePerDrop: 60
  defaults:
    cache: 20m
    minCache: 2m
    maxRows: 5000
    maxBytes: 2MB
    timeout: 45s
    maxConcurrent: 8
`
	c, err := Parse([]byte(doc), noEnv)
	require.NoError(t, err)
	require.True(t, c.Connectors.Enabled)
	require.Equal(t, []string{connectorSecret}, c.Connectors.Secrets)
	require.Equal(t, Bytes(32<<20), c.Connectors.CacheBytes)
	require.Equal(t, 60, c.Connectors.RunsPerMinutePerDrop)
	require.Equal(t, ConnectorDefaults{Cache: Duration(20 * time.Minute), MinCache: Duration(2 * time.Minute), MaxRows: 5000,
		MaxBytes: Bytes(2 << 20), Timeout: Duration(45 * time.Second), MaxConcurrent: 8}, c.Connectors.Defaults)

	_, err = Parse([]byte(connectorsHead+"connectors:\n  defaults:\n    maxrows: 5\n"), noEnv)
	require.Error(t, err, "an unknown key is refused")
}

func TestConnectorsNeedSecretsWhenEnabled(t *testing.T) {
	c := valid()
	c.Connectors.Enabled = true
	require.ErrorContains(t, Validate(c), "connectors.secrets")
	c.Connectors.Secrets = []string{"short"}
	require.ErrorContains(t, Validate(c), "connectors.secrets")
	c.Connectors.Secrets = []string{connectorSecret}
	require.NoError(t, Validate(c))
	c.Connectors.Enabled = false
	c.Connectors.Secrets = nil
	require.NoError(t, Validate(c), "off needs no secret")
	c.Connectors.Secrets = []string{"short"}
	require.ErrorContains(t, Validate(c), "connectors.secrets", "a secret that is there is checked with the switch off too")
}

func TestConnectorDefaultsAreBounded(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*ConnectorsConfig)
		want string
	}{
		"maxRows":          {func(c *ConnectorsConfig) { c.Defaults.MaxRows = 100001 }, "connectors.defaults.maxRows"},
		"maxRows zero":     {func(c *ConnectorsConfig) { c.Defaults.MaxRows = 0 }, "connectors.defaults.maxRows"},
		"maxBytes":         {func(c *ConnectorsConfig) { c.Defaults.MaxBytes = Bytes(50<<20 + 1) }, "connectors.defaults.maxBytes"},
		"timeout":          {func(c *ConnectorsConfig) { c.Defaults.Timeout = Duration(5*time.Minute + time.Second) }, "connectors.defaults.timeout"},
		"maxConcurrent":    {func(c *ConnectorsConfig) { c.Defaults.MaxConcurrent = 33 }, "connectors.defaults.maxConcurrent"},
		"minCache > cache": {func(c *ConnectorsConfig) { c.Defaults.MinCache = Duration(time.Hour) }, "connectors.defaults.minCache"},
		"cacheBytes":       {func(c *ConnectorsConfig) { c.CacheBytes = 0 }, "connectors.cacheBytes"},
		"runsPerMinute":    {func(c *ConnectorsConfig) { c.RunsPerMinutePerDrop = 0 }, "connectors.runsPerMinutePerDrop"},
	} {
		t.Run(name, func(t *testing.T) {
			c := valid()
			tc.edit(&c.Connectors)
			require.ErrorContains(t, Validate(c), tc.want, "checked whether or not connectors are on")
		})
	}
}

func TestRedactedHidesConnectorSecrets(t *testing.T) {
	c := valid()
	c.Connectors.Secrets = []string{connectorSecret}
	r := c.Redacted()
	require.Equal(t, []string{"[redacted]"}, r.Connectors.Secrets)
	require.Equal(t, []string{connectorSecret}, c.Connectors.Secrets, "original untouched")
}

func TestConnectorSecretsComeFromTheEnvironment(t *testing.T) {
	require.Equal(t, "DROPSHELF_CONNECTORS_SECRETS", EnvName("connectors", "secrets"))
	env := func(k string) (string, bool) {
		if k == "DROPSHELF_CONNECTORS_SECRETS" {
			return connectorSecret + "," + connectorSecret + "-old", true
		}
		return "", false
	}
	c, err := Parse([]byte(connectorsHead+"connectors:\n  enabled: true\n"), env)
	require.NoError(t, err)
	require.Equal(t, []string{connectorSecret, connectorSecret + "-old"}, c.Connectors.Secrets)
}

func TestConnectorsMCPAllowHTTPDefaultsOff(t *testing.T) {
	if Default().Connectors.MCP.AllowHTTP {
		t.Fatal("connectors.mcp.allowHTTP must default to off")
	}
}
