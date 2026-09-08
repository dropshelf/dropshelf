package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func valid() *Config {
	c := Default()
	c.Server.BaseDomain = "drop.example.com"
	c.Server.PublicBaseURL = "https://drop.example.com"
	c.Storage.S3.Bucket = "b"
	c.Auth.Provider = "none"
	return c
}

func TestValidateAcceptsMinimal(t *testing.T) {
	require.NoError(t, Validate(valid()))
}

func TestValidateCollectsEveryProblem(t *testing.T) {
	c := Default()
	c.Server.BaseDomain = "drop.example.com:8080"
	c.Server.PublicBaseURL = "not a url"
	c.Server.MetricsListen = ""
	c.Storage.Driver = "s3"
	c.Storage.S3.Bucket = ""
	c.Auth.Provider = "oidc"
	c.Retention.Default = days(400)
	err := Validate(c)
	require.Error(t, err)
	msg := err.Error()
	for _, want := range []string{
		"server.baseDomain must not contain a port",
		"server.publicBaseURL",
		"server.metricsListen must not be empty",
		"storage.s3.bucket is required",
		"auth.oidc.issuer is required",
		"auth.oidc.clientId is required",
		"auth.oidc.clientSecret is required",
		"auth.session.secrets requires at least one secret",
		"retention.default 400d exceeds retention.maxCustom 365d",
	} {
		require.Contains(t, msg, want)
	}
}

func TestValidateSessionSecretLength(t *testing.T) {
	c := valid()
	c.Auth.Provider = "oidc"
	c.Auth.OIDC = OIDCConfig{Issuer: "https://x", ClientID: "id", ClientSecret: "s"}
	c.Auth.Session.Secrets = []string{"short"}
	require.ErrorContains(t, Validate(c), "at least 32 bytes")
}

func TestValidateRejectsUnknownDrivers(t *testing.T) {
	c := valid()
	c.Database.Driver = "oracle"
	c.Storage.Driver = "tape"
	c.Auth.Provider = "magic"
	err := Validate(c)
	require.ErrorContains(t, err, "database.driver")
	require.ErrorContains(t, err, "storage.driver")
	require.ErrorContains(t, err, "auth.provider")
}

func TestRedactedHidesSecrets(t *testing.T) {
	c := valid()
	c.Auth.OIDC.ClientSecret = "topsecret"
	c.Auth.Session.Secrets = []string{"k1", "k2"}
	c.Database.URL = "postgres://u:pw@h/db"
	r := c.Redacted()
	require.Equal(t, "[redacted]", r.Auth.OIDC.ClientSecret)
	require.Equal(t, []string{"[redacted]", "[redacted]"}, r.Auth.Session.Secrets)
	require.Equal(t, "postgres://u:[redacted]@h/db", r.Database.URL)
	require.Equal(t, "topsecret", c.Auth.OIDC.ClientSecret, "original untouched")
}

func TestRedactedHidesQueryParameterPasswords(t *testing.T) {
	c := valid()
	c.Database.URL = "postgres://u@h/db?password=pw"
	r := c.Redacted()
	require.Equal(t, "postgres://u@h/db?password=[redacted]", r.Database.URL)
	require.NotContains(t, r.Database.URL, "pw")

	c.Database.URL = "postgres://u:pw@h/db?sslpassword=pw2"
	r = c.Redacted()
	require.Equal(t, "postgres://u:[redacted]@h/db?sslpassword=[redacted]", r.Database.URL)
	require.NotContains(t, r.Database.URL, "pw")

	c.Database.URL = "postgres://u@h/db?sslmode=require"
	require.Equal(t, "postgres://u@h/db?sslmode=require", c.Redacted().Database.URL, "untouched when there is nothing to redact")
}

func TestValidateRejectsKeywordDSN(t *testing.T) {
	c := valid()
	c.Database.URL = "host=h user=u password=pw"
	err := Validate(c)
	require.ErrorContains(t, err, "database.url must be a URL with a scheme")
	require.NotContains(t, err.Error(), "pw", "the problem must not echo the password")
}

func TestValidateAcceptsDatabaseURLs(t *testing.T) {
	for _, dsn := range []string{"file:/data/dropshelf.db", "postgres://u:pw@h/db"} {
		c := valid()
		c.Database.URL = dsn
		require.NoError(t, Validate(c), dsn)
	}
}

func TestValidateTiesPublicBaseURLToBaseDomain(t *testing.T) {
	c := valid()
	c.Server.PublicBaseURL = "https://files.example.com"
	require.ErrorContains(t, Validate(c),
		`server.publicBaseURL host "files.example.com" must equal server.baseDomain "drop.example.com"`)

	for _, raw := range []string{"HTTPS://Drop.Example.COM", "https://drop.example.com:443", "https://drop.example.com:8443"} {
		c := valid()
		c.Server.PublicBaseURL = raw
		require.NoError(t, Validate(c), raw)
	}

	dev := valid()
	dev.Server.BaseDomain = "drop.localhost"
	dev.Server.PublicBaseURL = "http://drop.localhost:80"
	require.NoError(t, Validate(dev))
	require.Equal(t, "http://drop.localhost", dev.Server.PublicOrigin())

	nonDefault := valid()
	nonDefault.Server.PublicBaseURL = "https://drop.example.com:8443"
	require.Equal(t, "https://drop.example.com:8443", nonDefault.Server.PublicOrigin(), "a real port survives")
}

func TestValidateRejectsPublicBaseURLQueryOrFragment(t *testing.T) {
	for _, raw := range []string{
		"https://drop.example.com?x=1",
		"https://drop.example.com/?",
		"https://drop.example.com#top",
	} {
		c := valid()
		c.Server.PublicBaseURL = raw
		require.ErrorContains(t, Validate(c), "server.publicBaseURL must not have a query or fragment", raw)
	}
}

func TestValidateRequiresWholeDayRetention(t *testing.T) {
	c := valid()
	c.Retention.Default = Duration(12 * time.Hour)
	c.Retention.MaxCustom = Duration(36 * time.Hour)
	c.Retention.Presets = []Duration{days(1), Duration(90 * time.Minute)}
	err := Validate(c)
	require.Error(t, err)
	msg := err.Error()
	require.Contains(t, msg, "retention.default must be a whole number of days of at least 1d, got 12h0m0s")
	require.Contains(t, msg, "retention.maxCustom must be a whole number of days of at least 1d, got 36h0m0s")
	require.Contains(t, msg, "retention.presets: 1h30m0s must be a whole number of days")
	require.NotContains(t, msg, "retention.presets: 24h", "a whole day within maxCustom is fine")
}

func TestValidateRejectsZeroRetentionDefault(t *testing.T) {
	c := valid()
	c.Retention.Default = 0
	// A zero default floors to Days: 0, which expires every new site the moment it is created.
	require.ErrorContains(t, Validate(c), "retention.default must be a whole number of days of at least 1d")
}

func TestValidateAcceptsShippedRetentionDefaults(t *testing.T) {
	c := valid()
	require.Equal(t, days(7), c.Retention.Default)
	require.Equal(t, days(365), c.Retention.MaxCustom)
	require.Equal(t, []Duration{days(1), days(7), days(30), days(90)}, c.Retention.Presets)
	require.NoError(t, Validate(c))
}

func TestValidateRequiresPositiveTokenTTLAndTimeouts(t *testing.T) {
	c := valid()
	c.Tokens.MaxTTL = 0
	c.Server.Timeouts.ReadHeader = 0
	c.Server.Timeouts.Idle = 0
	err := Validate(c)
	require.ErrorContains(t, err, "tokens.maxTTL must be positive")
	require.ErrorContains(t, err, "server.timeouts.readHeader must be positive")
	require.ErrorContains(t, err, "server.timeouts.idle must be positive")

	// A zero default is the TTL every token created without an explicit expiresIn would get, so it
	// would hand out tokens that are already expired.
	c = valid()
	c.Tokens.DefaultTTL = 0
	require.ErrorContains(t, Validate(c), "tokens.defaultTTL must be positive")
}

func TestIsDev(t *testing.T) {
	c := valid()
	require.False(t, c.IsDev())
	c.Server.PublicBaseURL = "http://drop.localhost:8080"
	require.True(t, c.IsDev())
}
