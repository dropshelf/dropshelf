package config

import (
	"os"
	"path/filepath"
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

// TestValidateRefusesAShutdownBudgetShorterThanTheListenerBudget pins the one relationship between
// the two drain budgets. On SIGTERM the listeners drain for server.timeouts.default and in-flight
// deploys drain for server.timeouts.shutdown, and a deploy admitted just before the drain begins is
// launched with the shutdown budget. With that budget the shorter of the two, a request whose body
// finishes spooling after it has lapsed but inside the listener budget is launched and cancelled at
// once: a client that already holds its 202 sees the deploy fail with "server shutting down", and a
// first deploy leaves its site soft-deleted. The defaults are the right way round.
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

// TestValidateRefusesDataInsideTheSpoolDirectory pins the rule that keeps a restart from deleting the
// instance. internal/server empties server.spoolDir on every Build, deliberately, because a spool
// file belongs to a deploy the replica that made it cannot finish. With the sqlite file or the fs
// blob root inside that directory the deletion is silent: the server answers /readyz with "ready"
// and serves the dashboard with its database file already unlinked, and the first deploy is what
// finally fails. Only the two local drivers can be placed there, so both are checked, and both
// orderings of relative and absolute paths are compared as cleaned absolute paths.
func TestValidateRefusesDataInsideTheSpoolDirectory(t *testing.T) {
	// The exact shape of the container smoke command in this plan's own task 10 brief, which is what
	// a reader would copy: the default spool directory with both local backends inside it.
	c := valid()
	c.Server.SpoolDir = "/tmp/dropshelf"
	c.Database.Driver = "sqlite"
	c.Database.URL = "file:/tmp/dropshelf/o.db"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/tmp/dropshelf/blobs"
	err := Validate(c)
	require.Error(t, err)
	msg := err.Error()
	require.Contains(t, msg, "database.url")
	require.Contains(t, msg, "/tmp/dropshelf/o.db")
	require.Contains(t, msg, "storage.fs.root")
	require.Contains(t, msg, "/tmp/dropshelf/blobs")
	require.Contains(t, msg, "server.spoolDir /tmp/dropshelf", "the message names both paths")
	require.Contains(t, msg, "emptied at every startup", "and says why, not just that it is refused")
	require.Contains(t, msg, "outside the spool directory", "and what to change")
	require.Len(t, err.(*ValidationErrors).Problems, 2, "one problem per setting, and nothing else")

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
	c.Database.Driver = "sqlite"
	c.Database.URL = "file:" + filepath.Join(dir, "spool", "o.db")
	require.ErrorContains(t, Validate(c), "server.spoolDir")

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
	c.Database.Driver = "sqlite"
	c.Database.URL = "file:/var/lib/dropshelf/dropshelf.db"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/var/lib/dropshelf/blobs"
	require.NoError(t, Validate(c))

	// A prefix that is not a path component: /tmp/dropshelf-blobs is not inside /tmp/dropshelf.
	c = valid()
	c.Server.SpoolDir = "/tmp/dropshelf"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = "/tmp/dropshelf-blobs"
	require.NoError(t, Validate(c))

	// The reverse nesting: the spool inside the blob root, and inside the database's own directory.
	c = valid()
	c.Server.SpoolDir = "/data/blobs/spool"
	c.Database.Driver = "sqlite"
	c.Database.URL = "file:/data/dropshelf.db"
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

	// An in-memory sqlite database names no file to lose.
	for _, dsn := range []string{"file::memory:", "file:/tmp/dropshelf/o.db?mode=memory"} {
		c = valid()
		c.Server.SpoolDir = "/tmp/dropshelf"
		c.Database.Driver = "sqlite"
		c.Database.URL = dsn
		require.NoError(t, Validate(c), dsn)
	}

	// An empty spool directory names nothing to compare. filepath.Abs("") is the working directory,
	// which every relative path would otherwise look nested inside.
	t.Chdir(t.TempDir())
	c = valid()
	c.Server.SpoolDir = ""
	c.Database.Driver = "sqlite"
	c.Database.URL = "file:.dropshelf-dev/dropshelf.db"
	c.Storage.Driver = "fs"
	c.Storage.FS.Root = ".dropshelf-dev/blobs"
	require.NoError(t, Validate(c))
}

// The shipped dev configuration is what make run and make dev start. Its spool, cache and blob root
// are siblings under .dropshelf-dev, and the database file sits beside them at the top of that
// directory, where it has always been: neither scratch directory ever clears anything outside itself.
func TestValidateAcceptsTheShippedDevConfig(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", "deploy", "dev", "config.yaml"))
	require.NoError(t, err)
	c, err := Parse(text, func(string) (string, bool) { return "", false })
	require.NoError(t, err)
	require.NoError(t, Validate(c))
	require.Equal(t, ".dropshelf-dev/spool", c.Server.SpoolDir)
	require.Equal(t, ".dropshelf-dev/cache", c.Cache.Dir)
	require.Equal(t, "file:.dropshelf-dev/dropshelf.db", c.Database.URL)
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
// be missing and may not share a directory with the spool, the SQLite file or the fs blob root:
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

	// The database file inside the cache directory.
	c = valid()
	c.Cache.Dir = "/var/cache/dropshelf"
	c.Database.Driver = "sqlite"
	c.Database.URL = "file:/var/cache/dropshelf/o.db"
	err = Validate(c)
	require.ErrorContains(t, err, "database.url")
	require.ErrorContains(t, err, "cache.dir /var/cache/dropshelf")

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

// The cache may not overlap the spool or the blob root in either direction, and the SQLite file may
// not sit inside it. The database rule is one-directional on purpose: the cache clears only its own
// objects/ and tmp/ subdirectories at startup, so a database beside them, or one whose directory is
// an ancestor of the cache, is never at risk, and /data/dropshelf.db next to /data/cache is the
// natural single-host layout. Paths are compared after cleaning.
func TestValidateCacheDirectoryOverlapRules(t *testing.T) {
	for _, tc := range []struct {
		name, cache, spool, database, blobs, want string
	}{
		{"spool equal", "/data/spool", "/data/spool", "", "", "server.spoolDir"},
		{"spool ancestor", "/data", "/data/spool", "", "", "server.spoolDir"},
		{"spool descendant", "/data/spool/cache", "/data/spool", "", "", "server.spoolDir"},
		{"database inside the cache", "/data/db", "", "file:/data/db/o.db", "", "database.url"},
		{"database under a cache ancestor", "/data", "", "file:/data/db/o.db", "", "database.url"},
		{"cache under the database directory", "/data/db/cache", "", "file:/data/db/o.db", "", ""},
		{"database beside the cache", "/data/cache", "", "file:/data/dropshelf.db", "", ""},
		{"database siblings", "/data/cache", "", "file:/data/db/o.db", "", ""},
		{"database prefix siblings", "/data/db-cache", "", "file:/data/db/o.db", "", ""},
		{"blob equal", "/data/blobs", "", "", "/data/blobs", "storage.fs.root"},
		{"blob ancestor", "/data", "", "", "/data/blobs", "storage.fs.root"},
		{"blob descendant", "/data/blobs/cache", "", "", "/data/blobs", "storage.fs.root"},
		{"blob prefix siblings", "/data/blobs-cache", "", "", "/data/blobs", ""},
		{"cleaned paths", "/data/cache/../db", "", "file:/data/db/o.db", "", "database.url"},
		{"memory opaque", "/data/cache", "", "file::memory:?cache=shared", "", ""},
		{"memory query", "/data/cache", "", "file:/data/cache/o.db?mode=memory", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := valid()
			c.Cache.Dir = tc.cache
			c.Database.URL = "file:/metadata/db/o.db"
			if tc.spool != "" {
				c.Server.SpoolDir = tc.spool
			}
			if tc.database != "" {
				c.Database.URL = tc.database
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
	c.Cache.Dir = "state/db"
	c.Database.URL = "file:state/db/o.db"
	require.ErrorContains(t, Validate(c), "database.url")
	absoluteDB, err := filepath.Abs("state/db/o.db")
	require.NoError(t, err)
	c.Database.URL = "file:" + absoluteDB
	require.ErrorContains(t, Validate(c), "database.url", "relative cache and absolute database paths compare consistently")
	c.Cache.Dir = "state/db/cache"
	require.NoError(t, Validate(c), "a cache under the database's directory is a sibling of the file, not a threat to it")
	c.Cache.Dir = "state/cache"
	require.NoError(t, Validate(c))
	c.Storage.Driver = "s3"
	c.Storage.FS.Root = c.Cache.Dir
	c.Database.Driver = "postgres"
	c.Database.URL = "file:state/cache/o.db"
	require.NoError(t, Validate(c), "inactive filesystem settings do not name active data directories")
}

func TestCacheDirectoryEnvironmentOverride(t *testing.T) {
	c, err := Parse([]byte(`
server: {baseDomain: drop.example.com, publicBaseURL: https://drop.example.com}
storage: {driver: fs}
auth: {provider: none}
cache: {dir: /configured/cache}
`), envMap(map[string]string{"DROPSHELF_CACHE_DIR": "/overridden/cache"}))
	require.NoError(t, err)
	require.Equal(t, "/overridden/cache", c.Cache.Dir)
}
