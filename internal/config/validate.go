package config

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// ValidationErrors lists every configuration problem found.
type ValidationErrors struct{ Problems []string }

func (v *ValidationErrors) Error() string {
	return "config: " + strings.Join(v.Problems, "\n        ")
}

func (v *ValidationErrors) add(format string, args ...any) {
	v.Problems = append(v.Problems, fmt.Sprintf(format, args...))
}

const day = 24 * time.Hour

// wholeDays reports whether d is at least one day and an exact multiple of a day.
// Retention is expressed in whole days everywhere below the config: retention.RulesFrom
// divides by 24h, so anything finer silently floors, and 12h would become 0 days.
func wholeDays(d time.Duration) bool { return d >= day && d%day == 0 }

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// absPath cleans a configured path and makes it absolute, so a relative path in one setting and an
// absolute one in another are still compared as the same place. It reports false for an empty path,
// which names nothing to compare: filepath.Abs("") is the working directory, and every relative path
// would then look nested inside it.
func absPath(p string) (string, bool) {
	if p == "" {
		return "", false
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	return abs, true
}

// withinDir reports whether path is dir itself or sits below it. Both arguments are cleaned absolute
// paths. Equality counts as nesting, since a blob root that is the spool directory loses its contents
// just as surely as one below it. The comparison goes through filepath.Rel rather than a string
// prefix so that /tmp/dropshelf-blobs is not read as being inside /tmp/dropshelf, and a directory whose
// own name begins with two dots is not read as being outside it.
func withinDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// sqliteFilePath returns the file the sqlite driver would open, or "" when the URL names no file at
// all: another scheme, an in-memory database, or a value url.Parse rejects. It parses rather than
// trims for the same reason internal/server.ensureDBDir does, which is the other reader of this
// value: a relative URL such as file:.dropshelf-dev/o.db carries its path in Opaque while an absolute
// one carries it in Path.
func sqliteFilePath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	if u.Opaque != "" {
		p = u.Opaque
		if unescaped, err := url.PathUnescape(p); err == nil {
			p = unescaped
		}
	}
	if p == "" || strings.HasPrefix(p, ":memory:") || u.Query().Get("mode") == "memory" {
		return ""
	}
	return p
}

// Validate checks the configuration and reports every problem at once.
func Validate(c *Config) error {
	var ve ValidationErrors

	baseDomainOK := false
	if c.Server.BaseDomain == "" {
		ve.add("server.baseDomain is required")
	} else {
		baseDomainOK = true
		if strings.Contains(c.Server.BaseDomain, ":") {
			ve.add("server.baseDomain must not contain a port or scheme")
			baseDomainOK = false
		}
		if strings.Contains(c.Server.BaseDomain, "/") {
			ve.add("server.baseDomain must be a bare hostname")
			baseDomainOK = false
		}
	}
	if u, err := url.Parse(c.Server.PublicBaseURL); err != nil || u.Scheme == "" || u.Host == "" || !oneOf(u.Scheme, "http", "https") {
		ve.add("server.publicBaseURL must be an http or https URL, got %q", c.Server.PublicBaseURL)
	} else {
		if u.Path != "" && u.Path != "/" {
			ve.add("server.publicBaseURL must not have a path")
		}
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			ve.add("server.publicBaseURL must not have a query or fragment")
		}
		// The router classifies a request by baseDomain, so a page served on the control host sends
		// Origin: scheme://baseDomain. A publicBaseURL on a different host would fail the CSRF check
		// on every write. Case is ignored, PublicOrigin lowercases the host.
		if baseDomainOK && !strings.EqualFold(u.Hostname(), c.Server.BaseDomain) {
			ve.add("server.publicBaseURL host %q must equal server.baseDomain %q", u.Hostname(), c.Server.BaseDomain)
		}
	}
	if c.Server.MetricsListen == "" {
		ve.add("server.metricsListen must not be empty; /metrics is never served on the main listener")
	}
	for _, cidr := range c.Server.TrustedProxies {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			ve.add("server.trustedProxies: %q is not a CIDR", cidr)
		}
	}
	if c.Server.Timeouts.ReadHeader.D() <= 0 {
		// net/http treats zero as no limit, which leaves the listener open to slowloris.
		ve.add("server.timeouts.readHeader must be positive")
	}
	if c.Server.Timeouts.Idle.D() <= 0 {
		ve.add("server.timeouts.idle must be positive")
	}
	if c.Server.Timeouts.Shutdown.D() <= 0 {
		ve.add("server.timeouts.shutdown must be positive")
	} else if c.Server.Timeouts.Default.D() > c.Server.Timeouts.Shutdown.D() {
		// On SIGTERM the listeners drain for timeouts.default and in-flight deploys drain for
		// timeouts.shutdown, side by side. A deploy request admitted just before the drain begins is
		// launched with the shutdown budget, so with that budget the shorter of the two there is a
		// window where a request whose body finishes spooling after it has lapsed, but still inside
		// the listener budget, is launched and cancelled the moment it starts. The client already
		// holds its 202, so it sees the deploy fail with "server shutting down", and for a first
		// deploy the site is soft-deleted with it. Equal budgets are fine: no request can outlive the
		// listener drain and still be inside the deploy one.
		ve.add("server.timeouts.shutdown %s must be at least server.timeouts.default %s: in-flight deploys drain on the shutdown budget and the listeners drain on the default one, so a deploy admitted late in the drain would be launched and cancelled at once",
			c.Server.Timeouts.Shutdown, c.Server.Timeouts.Default)
	}

	if !oneOf(c.Database.Driver, "sqlite", "postgres") {
		ve.add("database.driver must be sqlite or postgres, got %q", c.Database.Driver)
	}
	if c.Database.URL == "" {
		ve.add("database.url is required")
	} else if u, err := url.Parse(c.Database.URL); err != nil || u.Scheme == "" {
		// The value is deliberately not echoed, a keyword DSN carries the password in the clear.
		ve.add("database.url must be a URL with a scheme, such as file:/data/dropshelf.db or postgres://host/db; keyword DSNs are not supported")
	}

	switch c.Storage.Driver {
	case "s3":
		if c.Storage.S3.Bucket == "" {
			ve.add("storage.s3.bucket is required when storage.driver is s3")
		}
		if !oneOf(c.Storage.S3.Checksums, "auto", "whenRequired", "whenSupported") {
			ve.add("storage.s3.checksums must be auto, whenRequired or whenSupported")
		}
	case "fs":
		if c.Storage.FS.Root == "" {
			ve.add("storage.fs.root is required when storage.driver is fs")
		}
	default:
		ve.add("storage.driver must be s3 or fs, got %q", c.Storage.Driver)
	}

	// internal/server empties server.spoolDir at every startup, deliberately: a spool file belongs to
	// a deploy the replica that made it cannot finish. Anything inside that directory which has to
	// survive a restart is therefore deleted before the first request, and nothing downstream notices,
	// /readyz answers "ready" and the dashboard serves with the database file already unlinked under
	// the running process. Only the two local drivers keep anything on this filesystem; postgres and
	// s3 are unaffected. The reverse nesting, a spool directory inside the blob root, is harmless,
	// because clearing it removes only the spool's own contents.
	if spool, ok := absPath(c.Server.SpoolDir); ok {
		if c.Database.Driver == "sqlite" {
			if db, ok := absPath(sqliteFilePath(c.Database.URL)); ok && withinDir(spool, db) {
				ve.add("database.url names the file %s, which is inside server.spoolDir %s: the spool directory is emptied at every startup, so the database would be deleted before the first request while the server still reports itself ready. Put the database file outside the spool directory, or give server.spoolDir a directory of its own", db, spool)
			}
		}
		if c.Storage.Driver == "fs" {
			if root, ok := absPath(c.Storage.FS.Root); ok && withinDir(spool, root) {
				ve.add("storage.fs.root %s is inside server.spoolDir %s: the spool directory is emptied at every startup, so every deployed file would be deleted before the first request while the server still reports itself ready. Put storage.fs.root outside the spool directory, or give server.spoolDir a directory of its own", root, spool)
			}
		}
	}

	switch c.Auth.Provider {
	case "oidc":
		if c.Auth.OIDC.Issuer == "" {
			ve.add("auth.oidc.issuer is required")
		}
		if c.Auth.OIDC.ClientID == "" {
			ve.add("auth.oidc.clientId is required")
		}
		if c.Auth.OIDC.ClientSecret == "" {
			ve.add("auth.oidc.clientSecret is required")
		}
		if len(c.Auth.Session.Secrets) == 0 {
			ve.add("auth.session.secrets requires at least one secret when auth.provider is oidc")
		}
		for i, s := range c.Auth.Session.Secrets {
			if len(s) < 32 {
				ve.add("auth.session.secrets[%d] must be at least 32 bytes", i)
			}
		}
		if c.Auth.Session.TTL.D() <= 0 {
			ve.add("auth.session.ttl must be positive")
		}
	case "none":
	default:
		ve.add("auth.provider must be oidc or none, got %q", c.Auth.Provider)
	}

	if c.Deploy.MaxFiles <= 0 || c.Deploy.MaxZipBytes <= 0 || c.Deploy.MaxFileBytes <= 0 || c.Deploy.MaxTotalBytes <= 0 {
		ve.add("deploy limits must all be positive")
	}
	if c.Deploy.UploadConcurrency <= 0 || c.Deploy.MaxConcurrentDeploys <= 0 {
		ve.add("deploy.uploadConcurrency and deploy.maxConcurrentDeploys must be positive")
	}
	if c.Deploy.LeaseTTL.D() <= 0 {
		ve.add("deploy.leaseTTL must be positive")
	}
	// Zero is legitimate: it keeps no version besides the live one, and because the reaper's ranking
	// covers drafts too, it purges a draft a grace period after it finishes. Deliberate, and
	// docs/deployment.md says so to the operator who sets it. A
	// negative count is not: the claim query reads it as "rank > -1", which keeps nothing either but
	// says something the operator did not mean.
	if c.Deploy.KeepHistory < 0 {
		ve.add("deploy.keepHistory must be 0 or more")
	}

	// A cap of zero or less would refuse every comment, since the API admits a body of one byte to
	// the cap and nothing outside it.
	if c.Social.MaxCommentBytes <= 0 {
		ve.add("social.maxCommentBytes must be positive")
	}

	// Both profile caps are refusals at zero rather than "no limit": the avatar handler admits a body
	// up to the cap and nothing above it, and the bio handler the same, so a zero would make the
	// upload route and the bio route impossible to use rather than unbounded.
	if c.Profiles.MaxAvatarBytes <= 0 {
		ve.add("profiles.maxAvatarBytes must be positive")
	}
	if c.Profiles.MaxBioBytes <= 0 {
		ve.add("profiles.maxBioBytes must be positive")
	}

	if !wholeDays(c.Retention.MaxCustom.D()) {
		ve.add("retention.maxCustom must be a whole number of days of at least 1d, got %s", c.Retention.MaxCustom)
	}
	if !wholeDays(c.Retention.Default.D()) {
		ve.add("retention.default must be a whole number of days of at least 1d, got %s", c.Retention.Default)
	} else if c.Retention.Default.D() > c.Retention.MaxCustom.D() {
		ve.add("retention.default %s exceeds retention.maxCustom %s", c.Retention.Default, c.Retention.MaxCustom)
	}
	for _, p := range c.Retention.Presets {
		if !wholeDays(p.D()) || p.D() > c.Retention.MaxCustom.D() {
			ve.add("retention.presets: %s must be a whole number of days in 1d..%s", p, c.Retention.MaxCustom)
		}
	}
	if c.Tokens.MaxTTL.D() <= 0 {
		ve.add("tokens.maxTTL must be positive")
	}
	// A zero defaultTTL is what a token gets when the request names no expiresIn, so it would mint a
	// token that has already expired and is refused by the very next request that presents it.
	if c.Tokens.DefaultTTL.D() <= 0 {
		ve.add("tokens.defaultTTL must be positive")
	}
	if c.Tokens.DefaultTTL.D() > c.Tokens.MaxTTL.D() {
		ve.add("tokens.defaultTTL exceeds tokens.maxTTL")
	}

	if c.Cache.Dir == "" {
		ve.add("cache.dir is required: the object cache lives on disk, and the directory has to be a writable mount of its own")
	}
	if c.Cache.MaxBytes <= 0 || c.Cache.ManifestMaxBytes <= 0 || c.Cache.MaxObjectBytes <= 0 {
		ve.add("cache sizes must be positive")
	}
	if c.Cache.MaxObjectBytes > c.Cache.MaxBytes {
		ve.add("cache.maxObjectBytes must not exceed cache.maxBytes")
	}

	// cache.dir is emptied at every startup like the spool, and it is meant to be a volume of its own:
	// a cache sharing the spool's volume competes with uploads for the spool's size limit, which a
	// dedicated volume exists to prevent, and a cache under the fs blob root would be walked and
	// listed as objects. So it may not overlap the spool or the blob root in either direction. The
	// SQLite rule is one-directional on purpose: the cache clears only its own objects/ and tmp/
	// subdirectories, so a database file beside them, or one whose directory is an ancestor of the
	// cache, is never touched, and /data/dropshelf.db next to /data/cache is the natural single-host
	// layout. Only a file inside cache.dir is refused.
	if cache, ok := absPath(c.Cache.Dir); ok {
		if spool, ok := absPath(c.Server.SpoolDir); ok && (withinDir(spool, cache) || withinDir(cache, spool)) {
			ve.add("cache.dir %s and server.spoolDir %s overlap: both directories are emptied at every startup and each needs a volume of its own, so that an upload can never fill the cache's disk or the reverse. Give cache.dir a directory outside the spool directory", cache, spool)
		}
		if c.Database.Driver == "sqlite" {
			if db, ok := absPath(sqliteFilePath(c.Database.URL)); ok && withinDir(cache, db) {
				ve.add("database.url names the file %s, which is inside cache.dir %s: the cache directory is emptied at every startup, so the database would be deleted before the first request. Put the database file outside the cache directory", db, cache)
			}
		}
		if c.Storage.Driver == "fs" {
			if root, ok := absPath(c.Storage.FS.Root); ok && (withinDir(cache, root) || withinDir(root, cache)) {
				ve.add("storage.fs.root %s and cache.dir %s overlap: the cache directory is emptied at every startup, so deployed files inside it would be deleted, and a cache inside the blob root would be listed as objects. Put cache.dir outside storage.fs.root", root, cache)
			}
		}
	}
	if c.Reaper.Interval.D() <= 0 {
		ve.add("reaper.interval must be positive")
	}
	if !oneOf(c.Log.Level, "debug", "info", "warn", "error") {
		ve.add("log.level must be debug, info, warn or error")
	}
	if !oneOf(c.Log.Format, "json", "text") {
		ve.add("log.format must be json or text")
	}

	if len(ve.Problems) > 0 {
		return &ve
	}
	return nil
}

// IsDev reports whether the public URL is plain http, which disables Secure cookies and their prefixes.
func (c *Config) IsDev() bool {
	u, err := url.Parse(c.Server.PublicBaseURL)
	return err == nil && u.Scheme == "http"
}

const redacted = "[redacted]"

// Redacted returns a deep copy with secrets replaced, for logging the effective configuration.
func (c *Config) Redacted() *Config {
	r := *c
	r.Server.TrustedProxies = append([]string(nil), c.Server.TrustedProxies...)
	r.Auth.OIDC.Scopes = append([]string(nil), c.Auth.OIDC.Scopes...)
	r.Auth.OIDC.AllowedEmailDomains = append([]string(nil), c.Auth.OIDC.AllowedEmailDomains...)
	r.Auth.Admins.Emails = append([]string(nil), c.Auth.Admins.Emails...)
	r.Auth.Admins.Claim.Values = append([]string(nil), c.Auth.Admins.Claim.Values...)
	r.Retention.Presets = append([]Duration(nil), c.Retention.Presets...)
	r.Slugs.Reserved = append([]string(nil), c.Slugs.Reserved...)
	if c.Auth.OIDC.ClientSecret != "" {
		r.Auth.OIDC.ClientSecret = redacted
	}
	r.Auth.Session.Secrets = make([]string, len(c.Auth.Session.Secrets))
	for i := range r.Auth.Session.Secrets {
		r.Auth.Session.Secrets[i] = redacted
	}
	if u, err := url.Parse(c.Database.URL); err == nil {
		scrubbed := false
		if u.User != nil {
			if _, has := u.User.Password(); has {
				u.User = url.UserPassword(u.User.Username(), redacted)
				scrubbed = true
			}
		}
		// libpq and pgx also accept the password as a query parameter.
		q, inQuery := u.Query(), false
		for _, k := range []string{"password", "sslpassword"} {
			if q.Has(k) {
				q.Set(k, redacted)
				inQuery = true
			}
		}
		if inQuery {
			u.RawQuery = q.Encode()
			scrubbed = true
		}
		if scrubbed {
			r.Database.URL = strings.ReplaceAll(u.String(), "%5Bredacted%5D", redacted)
		}
	}
	return &r
}
