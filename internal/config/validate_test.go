package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func valid() *Config {
	c := Default()
	c.Server.BaseDomain = "drop.example.com"
	c.Server.PublicBaseURL = "https://drop.example.com"
	c.Database.URL = "postgres://dropshelf@localhost/dropshelf?sslmode=disable"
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

// Zero keeps no version besides the live one, which is a legitimate setting whatever it costs in
// drafts. A negative count is not, and the claim query would read it as a rank floor nobody meant.
func TestValidateKeepHistory(t *testing.T) {
	c := valid()
	c.Deploy.KeepHistory = 0
	require.NoError(t, Validate(c), "zero is a setting an operator may mean, not a mistake")
	c.Deploy.KeepHistory = 1
	require.NoError(t, Validate(c))
	c.Deploy.KeepHistory = -1
	require.ErrorContains(t, Validate(c), "deploy.keepHistory must be 0 or more")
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
	for _, dsn := range []string{"postgres://u:pw@h/db", "postgresql://h/db?sslmode=require"} {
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
	// A zero default floors to Days: 0, which expires every new drop the moment it is created.
	require.ErrorContains(t, Validate(c), "retention.default must be a whole number of days of at least 1d")
}

func TestValidateAcceptsShippedRetentionDefaults(t *testing.T) {
	c := valid()
	require.Equal(t, days(30), c.Retention.Default)
	require.Equal(t, days(365), c.Retention.MaxCustom)
	require.Equal(t, []Duration{days(1), days(7), days(30)}, c.Retention.Presets)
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

// TestValidateRefusesAShutdownBudgetShorterThanTheListenerBudget pins the one relationship between
// the two drain budgets. On SIGTERM the listeners drain for server.timeouts.default and in-flight
// deploys drain for server.timeouts.shutdown, and a deploy admitted just before the drain begins is
// launched with the shutdown budget. With that budget the shorter of the two, a request whose body
// finishes spooling after it has lapsed but inside the listener budget is launched and cancelled at
// once: a client that already holds its 202 sees the deploy fail with "server shutting down", and a
// first deploy leaves its drop soft-deleted. The defaults are the right way round.
func TestValidateRefusesAShutdownBudgetShorterThanTheListenerBudget(t *testing.T) {
	c := valid()
	require.Greater(t, c.Server.Timeouts.Shutdown.D(), c.Server.Timeouts.Default.D(),
		"the shipped defaults are the right way round, which is why this was never reachable in practice")
	require.NoError(t, Validate(c))

	c.Server.Timeouts.Default = Duration(30 * time.Second)
	c.Server.Timeouts.Shutdown = Duration(20 * time.Second)
	err := Validate(c)
	require.ErrorContains(t, err, "server.timeouts.shutdown")
	require.ErrorContains(t, err, "20s")
	require.ErrorContains(t, err, "30s", "both values are named, so the operator knows which to change")
	require.ErrorContains(t, err, "cancelled", "and the message says why, not just that it is refused")

	// Equal is fine: a deploy admitted at the last moment gets exactly the listener's budget, and no
	// request can outlive the listener drain and still be inside it.
	c.Server.Timeouts.Shutdown = c.Server.Timeouts.Default
	require.NoError(t, Validate(c))

	// A zero shutdown is already refused as non-positive, and must not also draw the inversion, which
	// would be two problems reported for one mistake.
	c = valid()
	c.Server.Timeouts.Shutdown = 0
	err = Validate(c)
	require.ErrorContains(t, err, "server.timeouts.shutdown must be positive")
	require.NotContains(t, err.Error(), "cancelled")
	require.Len(t, err.(*ValidationErrors).Problems, 1)
}

// TestValidateRefusesDataInsideTheSpoolDirectory pins the rule that keeps a restart from deleting
// the instance. internal/server empties server.spoolDir on every Build, deliberately, because a
// spool file belongs to a deploy the replica that made it cannot finish. With the fs blob root
// inside that directory the deletion is silent: the server answers /readyz with "ready", and the
// first request for a deployed file is what finally fails. Only the fs driver can be placed there,
// and both orderings of relative and absolute paths are compared as cleaned absolute paths.
func TestValidateRefusesDataInsideTheSpoolDirectory(t *testing.T) {
	// The shape a reader would copy from a container smoke command: the default spool directory with
	// the blob root inside it.
	c := valid()
	c.Server.SpoolDir = "/tmp/dropshelf"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/tmp/dropshelf/blobs"
	err := Validate(c)
	require.Error(t, err)
	msg := err.Error()
	require.Contains(t, msg, "storage.fs.root")
	require.Contains(t, msg, "/tmp/dropshelf/blobs")
	require.Contains(t, msg, "server.spoolDir /tmp/dropshelf", "the message names both paths")
	require.Contains(t, msg, "emptied at every startup", "and says why, not just that it is refused")
	require.Contains(t, msg, "outside the spool directory", "and what to change")
	require.Len(t, err.(*ValidationErrors).Problems, 1, "one problem, and nothing else")

	// Equality counts as nesting: a blob root that is the spool directory loses its contents just as
	// surely as one below it.
	c = valid()
	c.Server.SpoolDir = "/var/lib/dropshelf"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/var/lib/dropshelf"
	require.ErrorContains(t, Validate(c), "storage.fs.root")

	// A relative path in one setting and an absolute one in the other name the same place.
	dir := t.TempDir()
	t.Chdir(dir)
	c = valid()
	c.Server.SpoolDir = "spool"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = filepath.Join(dir, "spool", "blobs")
	require.ErrorContains(t, Validate(c), "storage.fs.root")

	c = valid()
	c.Server.SpoolDir = filepath.Join(dir, "spool")
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "spool/blobs"
	require.ErrorContains(t, Validate(c), "storage.fs.root")
}

// TestValidateAllowsDataBesideAndAroundTheSpoolDirectory is the other half of the rule. The reverse
// nesting is harmless, since clearing a directory inside a blob root removes only the spool's own
// contents, and the postgres and s3 drivers keep nothing on this filesystem at all.
func TestValidateAllowsDataBesideAndAroundTheSpoolDirectory(t *testing.T) {
	// Siblings, which is what every configuration this repository ships uses.
	c := valid()
	c.Server.SpoolDir = "/var/lib/dropshelf/spool"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/var/lib/dropshelf/blobs"
	require.NoError(t, Validate(c))

	// A prefix that is not a path component: /tmp/dropshelf-blobs is not inside /tmp/dropshelf.
	c = valid()
	c.Server.SpoolDir = "/tmp/dropshelf"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/tmp/dropshelf-blobs"
	require.NoError(t, Validate(c))

	// The reverse nesting: the spool inside the blob root.
	c = valid()
	c.Server.SpoolDir = "/data/blobs/spool"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/data/blobs"
	require.NoError(t, Validate(c))

	// Postgres and s3 are unaffected, even when the unused fs block points inside the spool: the
	// driver decides what is on this filesystem.
	c = valid()
	c.Server.SpoolDir = "/tmp/dropshelf"
	c.Database.Driver = "postgres"
	c.Database.URL = "postgres://u:pw@h/db"
	c.Storage.Driver = "s3"
	c.Storage.FS.Root = "/tmp/dropshelf/blobs"
	require.NoError(t, Validate(c))

	// An empty spool directory names nothing to compare. filepath.Abs("") is the working directory,
	// which every relative path would otherwise look nested inside.
	t.Chdir(t.TempDir())
	c = valid()
	c.Server.SpoolDir = ""
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = ".dropshelf-dev/blobs"
	require.NoError(t, Validate(c))
}

// The shipped dev configuration is what make run and make dev start. Its spool, cache and blob root
// are siblings under .dropshelf-dev, so neither scratch directory ever clears anything outside
// itself, and its database is the Compose stack's Postgres.
func TestValidateAcceptsTheShippedDevConfig(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", "deploy", "dev", "config.yaml"))
	require.NoError(t, err)
	c, err := Parse(text, func(string) (string, bool) { return "", false })
	require.NoError(t, err)
	require.NoError(t, Validate(c))
	require.Equal(t, ".dropshelf-dev/spool", c.Server.SpoolDir)
	require.Equal(t, ".dropshelf-dev/cache", c.Cache.Dir)
	require.Equal(t, "postgres", c.Database.Driver)
	require.Equal(t, "postgres://dropshelf:dropshelf@127.0.0.1:5432/dropshelf?sslmode=disable", c.Database.URL)
	require.Equal(t, ".dropshelf-dev/blobs", c.Storage.FS.Root)
}

func TestIsDev(t *testing.T) {
	c := valid()
	require.False(t, c.IsDev())
	c.Server.PublicBaseURL = "http://drop.localhost:8080"
	require.True(t, c.IsDev())
}

// TestValidateRequiresACacheDirectoryOfItsOwn pins the rules around cache.dir. The directory is
// emptied at every startup like the spool, and it is meant to be a volume of its own, so it may not
// be missing and may not share a directory with the spool or the fs blob root:
// upload pressure and cache pressure on one volume is what a dedicated cache volume exists to
// prevent, and a cache under the blob root would be listed as objects.
func TestValidateRequiresACacheDirectoryOfItsOwn(t *testing.T) {
	c := valid()
	c.Cache.Dir = ""
	require.ErrorContains(t, Validate(c), "cache.dir is required")

	// The spool, in either direction.
	c = valid()
	c.Server.SpoolDir = "/tmp/dropshelf"
	c.Cache.Dir = "/tmp/dropshelf/cache"
	err := Validate(c)
	require.ErrorContains(t, err, "cache.dir /tmp/dropshelf/cache")
	require.ErrorContains(t, err, "server.spoolDir /tmp/dropshelf")
	c.Cache.Dir = "/tmp"
	require.ErrorContains(t, Validate(c), "cache.dir /tmp ")

	// The blob root, in either direction.
	c = valid()
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/data/blobs"
	c.Cache.Dir = "/data/blobs/cache"
	require.ErrorContains(t, Validate(c), "storage.fs.root /data/blobs")
	c.Cache.Dir = "/data"
	require.ErrorContains(t, Validate(c), "storage.fs.root")

	// Siblings are fine, and so are the shipped defaults.
	c = valid()
	c.Server.SpoolDir = "/tmp/dropshelf"
	c.Cache.Dir = "/tmp/dropshelf-cache"
	require.NoError(t, Validate(c))
	require.NoError(t, Validate(valid()))
	require.Equal(t, "/var/cache/dropshelf", Default().Cache.Dir)
	require.Equal(t, Bytes(1<<30), Default().Cache.MaxBytes)
	require.Equal(t, Bytes(64<<20), Default().Cache.MaxObjectBytes)
}

// The cache may not overlap the spool or the blob root in either direction. Paths are compared
// after cleaning.
func TestValidateCacheDirectoryOverlapRules(t *testing.T) {
	for _, tc := range []struct {
		name, cache, spool, blobs, want string
	}{
		{"spool equal", "/data/spool", "/data/spool", "", "server.spoolDir"},
		{"spool ancestor", "/data", "/data/spool", "", "server.spoolDir"},
		{"spool descendant", "/data/spool/cache", "/data/spool", "", "server.spoolDir"},
		{"blob equal", "/data/blobs", "", "/data/blobs", "storage.fs.root"},
		{"blob ancestor", "/data", "", "/data/blobs", "storage.fs.root"},
		{"blob descendant", "/data/blobs/cache", "", "/data/blobs", "storage.fs.root"},
		{"blob prefix siblings", "/data/blobs-cache", "", "/data/blobs", ""},
		{"cleaned paths", "/data/cache/../blobs", "", "/data/blobs", "storage.fs.root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := valid()
			c.Cache.Dir = tc.cache
			if tc.spool != "" {
				c.Server.SpoolDir = tc.spool
			}
			if tc.blobs != "" {
				c.Storage.Driver, c.Storage.FS.Root = "fs", tc.blobs
			}
			err := Validate(c)
			if tc.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.want)
			}
		})
	}

	t.Chdir(t.TempDir())
	c := valid()
	c.Cache.Dir = "state/blobs/cache"
	c.Storage.Driver = "fs"
	absoluteRoot, err := filepath.Abs("state/blobs")
	require.NoError(t, err)
	c.Storage.FS.Root = absoluteRoot
	require.ErrorContains(t, Validate(c), "storage.fs.root", "relative cache and absolute blob paths compare consistently")
	c.Cache.Dir = "state/cache"
	require.NoError(t, Validate(c))
	c.Storage.Driver = "s3"
	c.Storage.FS.Root = c.Cache.Dir
	require.NoError(t, Validate(c), "inactive filesystem settings do not name active data directories")
}

func TestCacheDirectoryEnvironmentOverride(t *testing.T) {
	c, err := Parse([]byte(`
server: {baseDomain: drop.example.com, publicBaseURL: https://drop.example.com}
database: {url: "postgres://dropshelf@localhost/dropshelf"}
storage: {driver: fs}
auth: {provider: none}
cache: {dir: /configured/cache}
`), envMap(map[string]string{"DROPSHELF_CACHE_DIR": "/overridden/cache"}))
	require.NoError(t, err)
	require.Equal(t, "/overridden/cache", c.Cache.Dir)
}

func TestDefaultDatabaseIsPostgresWithNoURL(t *testing.T) {
	d := Default()
	require.Equal(t, "postgres", d.Database.Driver)
	require.Empty(t, d.Database.URL, "there is no default database; the URL is required")
	require.True(t, d.Database.AutoMigrate)
}

// A configuration that names SQLite, by driver or by a file: URL under any driver, is refused with
// a message that says what to do; one that names no database at all is told the URL is required.
func TestValidateRefusesSQLiteByName(t *testing.T) {
	const gone = "database.driver sqlite is no longer supported; dropshelf runs on Postgres, see https://dropshelf.ai/docs/self-host/install/requirements"

	c := valid()
	c.Database.Driver = "sqlite"
	c.Database.URL = "file:/data/dropshelf.db"
	require.ErrorContains(t, Validate(c), gone)

	c = valid() // driver left at its default, only the URL names SQLite
	c.Database.URL = "file:/data/dropshelf.db"
	require.ErrorContains(t, Validate(c), gone)

	c = valid()
	c.Database.URL = "FILE:relative.db"
	require.ErrorContains(t, Validate(c), gone, "the scheme is matched without regard to case")

	c = valid()
	c.Database.URL = ""
	err := Validate(c)
	require.ErrorContains(t, err, "database.url is required, for example postgres://user:pass@host/db?sslmode=require")
	require.NotContains(t, err.Error(), "sqlite", "an absent URL is not a SQLite URL")
}

// A configuration file is the first way a driver arrives: one that still says driver: sqlite, and
// one that only kept its file: URL while the driver fell to the new default.
func TestParseRefusesSQLiteFromAFile(t *testing.T) {
	head := "server:\n  baseDomain: drop.example.com\n  publicBaseURL: https://drop.example.com\nstorage: { driver: fs, fs: { root: /tmp/blobs } }\nauth: { provider: none }\n"
	for name, db := range map[string]string{
		"driver":   "database: { driver: sqlite, url: \"file:/data/dropshelf.db\" }\n",
		"url only": "database: { url: \"file:/data/dropshelf.db\" }\n",
	} {
		_, err := Parse([]byte(head+db), noEnv)
		require.ErrorContains(t, err, "database.driver sqlite is no longer supported; dropshelf runs on Postgres, see https://dropshelf.ai/docs/self-host/install/requirements", name)
		require.Len(t, err.(*ValidationErrors).Problems, 1, name+": the refusal is the only problem")
	}
}

// The environment is the other way a driver arrives, and the refusal has to hold there too.
func TestLoadRefusesSQLiteFromTheEnvironment(t *testing.T) {
	env := map[string]string{
		"DROPSHELF_SERVER_BASE_DOMAIN":     "drop.example.com",
		"DROPSHELF_SERVER_PUBLIC_BASE_URL": "https://drop.example.com",
		"DROPSHELF_DATABASE_DRIVER":        "sqlite",
		"DROPSHELF_DATABASE_URL":           "file:/tmp/o.db",
		"DROPSHELF_STORAGE_DRIVER":         "fs",
		"DROPSHELF_STORAGE_FS_ROOT":        "/tmp/blobs",
		"DROPSHELF_AUTH_PROVIDER":          "none",
	}
	_, err := Load("", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	require.ErrorContains(t, err, "database.driver sqlite is no longer supported")
}

func TestPlatformDBDefaultsAreOffAndSane(t *testing.T) {
	d := Default().Platform.DB
	require.False(t, d.Enabled)
	require.Equal(t, 50, d.MaxCollectionsPerDrop)
	require.Equal(t, 20000, d.MaxDocsPerDrop)
	require.Equal(t, 5000, d.MaxDocsPerMemberPerDrop)
	require.Equal(t, Bytes(64<<10), d.MaxDocBytes)
	require.Equal(t, Bytes(64<<20), d.MaxBytesPerDrop)
	require.Equal(t, Bytes(16<<20), d.MaxImportBytes)
	require.Equal(t, 300, d.WritesPerMinutePerMember)
	require.Equal(t, 500, d.MaxSubscribersPerDrop)
	require.Equal(t, 20, d.MaxSubscribersPerMember)
	require.Equal(t, 5000, d.MaxSubscribers)
	require.Equal(t, Duration(25*time.Second), d.Heartbeat)
	require.Equal(t, Bytes(32<<20), d.ReplayBufferBytes)
	require.Equal(t, 256, d.SubscriberQueue)
	require.NoError(t, Validate(valid()))
}

func TestPlatformDBValidation(t *testing.T) {
	for name, mutate := range map[string]func(*Config){
		"heartbeat too short":     func(c *Config) { c.Platform.DB.Heartbeat = Duration(time.Second) },
		"heartbeat too long":      func(c *Config) { c.Platform.DB.Heartbeat = Duration(6 * time.Minute) },
		"doc over 1MB":            func(c *Config) { c.Platform.DB.MaxDocBytes = Bytes(2 << 20) },
		"queue too small":         func(c *Config) { c.Platform.DB.SubscriberQueue = 8 },
		"queue times doc too big": func(c *Config) { c.Platform.DB.SubscriberQueue = 256; c.Platform.DB.MaxDocBytes = Bytes(1 << 20) },
		"member share above drop": func(c *Config) { c.Platform.DB.MaxDocsPerMemberPerDrop = 30000 },
		"zero docs":               func(c *Config) { c.Platform.DB.MaxDocsPerDrop = 0 },
	} {
		c := valid()
		mutate(c)
		require.ErrorContains(t, Validate(c), "platform.db.", name)
	}
	c := valid()
	c.Platform.DB.Enabled = true
	require.NoError(t, Validate(c), "the defaults are valid switched on")
}

func TestPlatformDBReadsFromTheEnvironment(t *testing.T) {
	require.Equal(t, "DROPSHELF_PLATFORM_DB_MAX_DOC_BYTES", EnvName("platform", "db", "maxDocBytes"))
	c, err := Load("", func(k string) (string, bool) {
		switch k {
		case "DROPSHELF_SERVER_BASE_DOMAIN":
			return "drop.example.com", true
		case "DROPSHELF_SERVER_PUBLIC_BASE_URL":
			return "https://drop.example.com", true
		case "DROPSHELF_DATABASE_URL":
			return "postgres://u@h/d", true
		case "DROPSHELF_STORAGE_S3_BUCKET":
			return "b", true
		case "DROPSHELF_AUTH_PROVIDER":
			return "none", true
		case "DROPSHELF_PLATFORM_DB_ENABLED":
			return "true", true
		case "DROPSHELF_PLATFORM_DB_MAX_DOC_BYTES":
			return "128KB", true
		}
		return "", false
	})
	require.NoError(t, err)
	require.True(t, c.Platform.DB.Enabled)
	require.Equal(t, Bytes(128<<10), c.Platform.DB.MaxDocBytes)
}

func TestOAuthDefaultsAllowClaudeCodeAndCodex(t *testing.T) {
	o := Default().Auth.OAuth
	require.True(t, o.Enabled)
	require.Equal(t, time.Hour, o.AccessTokenTTL.D())
	require.Equal(t, 30*24*time.Hour, o.IdleTTL.D())
	require.Equal(t, []OAuthClient{
		{ID: "https://claude.ai/oauth/claude-code-client-metadata"},
		{IDPrefix: "https://chatgpt.com/oauth/codex/"},
	}, o.Clients)
	require.NoError(t, Validate(valid()))
}

func TestValidateOAuth(t *testing.T) {
	oidc := func() *Config {
		c := valid()
		c.Auth.Provider = "oidc"
		c.Auth.OIDC = OIDCConfig{Issuer: "https://idp.example.com", ClientID: "id", ClientSecret: "secret", RequireVerifiedEmail: true}
		c.Auth.Session.Secrets = []string{strings.Repeat("s", 32)}
		return c
	}
	require.NoError(t, Validate(oidc()))

	for name, tc := range map[string]struct {
		edit func(o *OAuthConfig)
		want string
	}{
		"short access token": {func(o *OAuthConfig) { o.AccessTokenTTL = Duration(time.Minute) }, "auth.oauth.accessTokenTTL must be between 5m and 24h"},
		"long access token":  {func(o *OAuthConfig) { o.AccessTokenTTL = Duration(48 * time.Hour) }, "auth.oauth.accessTokenTTL must be between 5m and 24h"},
		"idle above tokens":  {func(o *OAuthConfig) { o.IdleTTL = days(400) }, "auth.oauth.idleTTL exceeds tokens.maxTTL"},
		"no clients":         {func(o *OAuthConfig) { o.Clients = nil }, "auth.oauth.clients must name at least one client"},
		"both id and prefix": {func(o *OAuthConfig) {
			o.Clients = []OAuthClient{{ID: "https://a.example/c", IDPrefix: "https://a.example/"}}
		}, "exactly one of id and idPrefix"},
		"http id":              {func(o *OAuthConfig) { o.Clients = []OAuthClient{{ID: "http://a.example/c.json"}} }, "must be an https URL"},
		"dot segment":          {func(o *OAuthConfig) { o.Clients = []OAuthClient{{IDPrefix: "https://a.example/x/../"}} }, "must have a plain path"},
		"encoded slash":        {func(o *OAuthConfig) { o.Clients = []OAuthClient{{IDPrefix: "https://a.example/x%2F/"}} }, "must have a plain path"},
		"bare host prefix":     {func(o *OAuthConfig) { o.Clients = []OAuthClient{{IDPrefix: "https://a.example/"}} }, "must have a plain path"},
		"prefix without slash": {func(o *OAuthConfig) { o.Clients = []OAuthClient{{IDPrefix: "https://a.example/codex"}} }, "must end in /"},
		"half pinned":          {func(o *OAuthConfig) { o.Clients = []OAuthClient{{ID: "https://a.example/c", Name: "C"}} }, "name and redirectURIs together"},
		"pinned prefix": {func(o *OAuthConfig) {
			o.Clients = []OAuthClient{{IDPrefix: "https://a.example/c/", Name: "C", RedirectURIs: []string{"http://localhost/cb"}}}
		}, "can only pin a client named by id"},
		"plain http redirect": {func(o *OAuthConfig) {
			o.Clients = []OAuthClient{{ID: "https://a.example/c", Name: "C", RedirectURIs: []string{"http://evil.example/cb"}}}
		}, "must be http to localhost"},
	} {
		c := oidc()
		tc.edit(&c.Auth.OAuth)
		require.ErrorContains(t, Validate(c), tc.want, name)
	}

	pinned := oidc()
	pinned.Auth.OAuth.Clients = []OAuthClient{{ID: "https://claude.ai/oauth/claude-code-client-metadata", Name: "Claude Code",
		RedirectURIs: []string{"http://localhost/callback", "http://127.0.0.1/callback", "https://claude.ai/api/mcp/auth_callback"}}}
	require.NoError(t, Validate(pinned), "a pinned client is accepted")

	off := oidc()
	off.Auth.OAuth.Enabled = false
	off.Auth.OAuth.Clients = nil
	require.NoError(t, Validate(off), "a disabled server is not validated")
}

func TestOAuthClientsFromAFileReplaceTheDefaults(t *testing.T) {
	head := "server:\n  baseDomain: drop.example.com\n  publicBaseURL: https://drop.example.com\ndatabase: { url: \"postgres://u:p@h/db\" }\nstorage: { driver: fs, fs: { root: /tmp/blobs } }\nauth:\n  provider: none\n  oauth:\n    clients:\n      - idPrefix: https://example.com/clients/\n"
	c, err := Parse([]byte(head), noEnv)
	require.NoError(t, err)
	require.Equal(t, []OAuthClient{{IDPrefix: "https://example.com/clients/"}}, c.Auth.OAuth.Clients, "a list in the file is the whole list")
	require.Len(t, Default().Auth.OAuth.Clients, 2, "and the defaults were not changed under it")
}

func TestOAuthEnvironmentNames(t *testing.T) {
	require.Equal(t, "DROPSHELF_AUTH_OAUTH_ACCESS_TOKEN_TTL", EnvName("auth", "oauth", "accessTokenTTL"))
	require.Equal(t, "DROPSHELF_AUTH_OAUTH_IDLE_TTL", EnvName("auth", "oauth", "idleTTL"))
	c := Default()
	require.NoError(t, applyEnv(c, envMap(map[string]string{"DROPSHELF_AUTH_OAUTH_ENABLED": "false", "DROPSHELF_AUTH_OAUTH_ACCESS_TOKEN_TTL": "2h"})))
	require.False(t, c.Auth.OAuth.Enabled)
	require.Equal(t, 2*time.Hour, c.Auth.OAuth.AccessTokenTTL.D())
}

// TestOnlyTheSelectedDriverIsValidated: one storage driver per instance (design 2026-10-04 section
// 13.1), and the blocks for the others are ignored, so a chart whose default s3 block is still filled
// in starts cleanly on gcs.
func TestOnlyTheSelectedDriverIsValidated(t *testing.T) {
	c := valid()
	c.Storage.Driver = "gcs"
	c.Storage.GCS.Bucket = "drops"
	c.Storage.S3 = S3Config{Checksums: "nonsense"}
	require.NoError(t, Validate(c))

	c.Storage.GCS.Bucket = ""
	require.ErrorContains(t, Validate(c), "storage.gcs.bucket is required when storage.driver is gcs")

	c.Storage.Driver = "azure"
	c.Storage.Azure = AzureConfig{Container: "drops"}
	require.ErrorContains(t, Validate(c), "storage.azure.account is required when storage.driver is azure and neither storage.azure.connectionString nor storage.azure.endpoint is set")
	c.Storage.Azure.ConnectionString = "UseDevelopmentStorage=true"
	require.NoError(t, Validate(c))
	c.Storage.Azure.ConnectionString = ""
	c.Storage.Azure.Endpoint = "https://acct.blob.core.chinacloudapi.cn"
	require.NoError(t, Validate(c), "an endpoint names the account, so no account is needed beside it")
	c.Storage.Azure.Endpoint = ""
	c.Storage.Azure.ConnectionString = "UseDevelopmentStorage=true"
	c.Storage.Azure.Container = ""
	require.ErrorContains(t, Validate(c), "storage.azure.container is required when storage.driver is azure")

	c.Storage.Driver = "dropbox"
	require.ErrorContains(t, Validate(c), "storage.driver must be fs, s3, gcs or azure")
}

func TestAzureConnectionStringIsRedactedAndHasItsEnvName(t *testing.T) {
	require.Equal(t, "DROPSHELF_STORAGE_AZURE_CONNECTION_STRING", EnvName("storage", "azure", "connectionString"))
	c := valid()
	c.Storage.Azure.ConnectionString = "AccountKey=secret"
	require.Equal(t, "[redacted]", c.Redacted().Storage.Azure.ConnectionString)
	require.Equal(t, "AccountKey=secret", c.Storage.Azure.ConnectionString, "the original is untouched")
}

func TestFilesDefaultsAndValidation(t *testing.T) {
	d := Default()
	require.False(t, d.Platform.Assets.Enabled)
	require.Equal(t, Bytes(25<<20), d.Platform.Assets.MaxFileBytes)
	require.Equal(t, Bytes(500<<20), d.Platform.Assets.MaxBytesPerDrop)
	require.Equal(t, 30, d.Platform.Assets.WritesPerMinutePerMember)
	require.Equal(t, "DROPSHELF_PLATFORM_ASSETS_MAX_BYTES_PER_DROP", EnvName("platform", "assets", "maxBytesPerDrop"))

	c := valid()
	c.Platform.Assets.MaxFileBytes = Bytes(600 << 20)
	require.ErrorContains(t, Validate(c), "platform.assets.maxFileBytes must not exceed platform.assets.maxBytesPerDrop")
	c = valid()
	c.Platform.Assets.WritesPerMinutePerMember = 0
	require.ErrorContains(t, Validate(c), "platform.assets.writesPerMinutePerMember must be at least 1")
	c = valid()
	c.Platform.Assets.MaxFileBytes = 0
	require.ErrorContains(t, Validate(c), "platform.assets.maxFileBytes must be at least 1")

	// The upload timeout is the one deadline on a file's body; without it a trickled body holds its
	// reservation for as long as the connection lives.
	c = valid()
	c.Server.Timeouts.Upload = 0
	require.NoError(t, Validate(c), "files are off")
	c.Platform.Assets.Enabled = true
	require.ErrorContains(t, Validate(c), "server.timeouts.upload must be positive when platform.assets.enabled is true")
}

func TestCommentsWidgetIsOffByDefaultAndItsRateMustBePositive(t *testing.T) {
	d := Default()
	require.False(t, d.Platform.Comments.Enabled)
	require.Equal(t, 30, d.Platform.Comments.WritesPerMinutePerMember)
	require.Equal(t, "DROPSHELF_PLATFORM_COMMENTS_ENABLED", EnvName("platform", "comments", "enabled"))
	c := valid()
	c.Platform.Comments.WritesPerMinutePerMember = 0
	require.ErrorContains(t, Validate(c), "platform.comments.writesPerMinutePerMember must be at least 1")
}

func TestPlatformDBImportCapMustBePositive(t *testing.T) {
	c := Default()
	c.Platform.DB.MaxImportBytes = 0
	require.ErrorContains(t, Validate(c), "platform.db.maxImportBytes must be positive")
}

// An unverified address is always refused now, so the switch that turned the check off is refused
// rather than silently ignored, and the message names the setting to use instead.
func TestValidateRefusesTurningOffTheVerifiedEmailCheck(t *testing.T) {
	c := valid()
	c.Auth.Provider = "oidc"
	c.Auth.OIDC = OIDCConfig{Issuer: "https://x", ClientID: "id", ClientSecret: "s", RequireVerifiedEmail: true}
	c.Auth.Session.Secrets = []string{"0123456789abcdef0123456789abcdef"}
	require.NoError(t, Validate(c))
	c.Auth.OIDC.RequireVerifiedEmail = false
	require.ErrorContains(t, Validate(c), "auth.oidc.assumeEmailVerified")
}

func TestBrowserLinksDefaults(t *testing.T) {
	b := Default().Auth.BrowserLinks
	require.True(t, b.Enabled, "browser links are on unless switched off")
	require.Equal(t, 60*time.Minute, b.TTL.D(), "an unopened link lasts an hour")
	require.Equal(t, 60*time.Minute, b.SessionTTL.D(), "the session a link opens lasts an hour")
}

func TestValidateBrowserLinks(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(b *BrowserLinksConfig)
		want string
	}{
		"short link":    {func(b *BrowserLinksConfig) { b.TTL = Duration(30 * time.Second) }, "auth.browserLinks.ttl must be between 1m and 24h"},
		"long link":     {func(b *BrowserLinksConfig) { b.TTL = Duration(25 * time.Hour) }, "auth.browserLinks.ttl must be between 1m and 24h"},
		"short session": {func(b *BrowserLinksConfig) { b.SessionTTL = Duration(time.Minute) }, "auth.browserLinks.sessionTTL must be between 5m and 24h"},
		"long session":  {func(b *BrowserLinksConfig) { b.SessionTTL = Duration(48 * time.Hour) }, "auth.browserLinks.sessionTTL must be between 5m and 24h"},
	} {
		c := withSignIn(valid())
		tc.edit(&c.Auth.BrowserLinks)
		require.ErrorContains(t, Validate(c), tc.want, name)
	}
	off := withSignIn(valid())
	off.Auth.BrowserLinks = BrowserLinksConfig{Enabled: false}
	require.NoError(t, Validate(off), "switched off, its lengths are not checked")
	none := valid()
	none.Auth.BrowserLinks.TTL = Duration(30 * time.Second)
	require.NoError(t, Validate(none), "with no sign-in the setting is ignored, so it cannot stop the instance starting")
}

// withSignIn is c with an OIDC sign-in configured, which browser links need.
func withSignIn(c *Config) *Config {
	c.Auth.Provider = "oidc"
	c.Auth.OIDC = OIDCConfig{Issuer: "https://idp.example.com", ClientID: "id", ClientSecret: "secret", RequireVerifiedEmail: true}
	c.Auth.Session.Secrets = []string{strings.Repeat("s", 32)}
	return c
}

func TestBrowserLinksOn(t *testing.T) {
	c := Default()
	c.Auth.Provider = "oidc"
	require.True(t, c.BrowserLinksOn())
	c.Auth.BrowserLinks.Enabled = false
	require.False(t, c.BrowserLinksOn(), "switched off")
	c = Default()
	c.Auth.Provider = "none"
	require.False(t, c.BrowserLinksOn(), "an instance with no sign-in has nothing to sign a browser in to")
}

func TestBrowserLinksEnvironmentNames(t *testing.T) {
	c := Default()
	require.NoError(t, applyEnv(c, envMap(map[string]string{"DROPSHELF_AUTH_BROWSER_LINKS_ENABLED": "false", "DROPSHELF_AUTH_BROWSER_LINKS_TTL": "15m", "DROPSHELF_AUTH_BROWSER_LINKS_SESSION_TTL": "2h"})))
	require.False(t, c.Auth.BrowserLinks.Enabled)
	require.Equal(t, 15*time.Minute, c.Auth.BrowserLinks.TTL.D())
	require.Equal(t, 2*time.Hour, c.Auth.BrowserLinks.SessionTTL.D())
}
