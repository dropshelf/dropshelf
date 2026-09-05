package config

import (
	"testing"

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

func TestIsDev(t *testing.T) {
	c := valid()
	require.False(t, c.IsDev())
	c.Server.PublicBaseURL = "http://drop.localhost:8080"
	require.True(t, c.IsDev())
}
