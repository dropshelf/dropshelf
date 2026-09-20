package config

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	slugName "github.com/dropshelf/dropshelf/internal/slug"
)

// Config is the whole dropshelf configuration. Field names are the YAML keys in camelCase.
type Config struct {
	Server    ServerConfig    `yaml:"server"`
	Database  DatabaseConfig  `yaml:"database"`
	Storage   StorageConfig   `yaml:"storage"`
	Auth      AuthConfig      `yaml:"auth"`
	Deploy    DeployConfig    `yaml:"deploy"`
	Limits    LimitsConfig    `yaml:"limits"`
	Tokens    TokensConfig    `yaml:"tokens"`
	Retention RetentionConfig `yaml:"retention"`
	Slugs     SlugsConfig     `yaml:"slugs"`
	Social    SocialConfig    `yaml:"social"`
	Profiles  ProfilesConfig  `yaml:"profiles"`
	Cache     CacheConfig     `yaml:"cache"`
	Reaper    ReaperConfig    `yaml:"reaper"`
	Log       LogConfig       `yaml:"log"`
}

type ServerConfig struct {
	BaseDomain     string         `yaml:"baseDomain"`
	PublicBaseURL  string         `yaml:"publicBaseURL"`
	Listen         string         `yaml:"listen"`
	MetricsListen  string         `yaml:"metricsListen"`
	TrustedProxies []string       `yaml:"trustedProxies"`
	SpoolDir       string         `yaml:"spoolDir"`
	Timeouts       TimeoutsConfig `yaml:"timeouts"`
}

type TimeoutsConfig struct {
	ReadHeader  Duration `yaml:"readHeader"`
	Idle        Duration `yaml:"idle"`
	Upload      Duration `yaml:"upload"`
	LongPollMax Duration `yaml:"longPollMax"`
	Default     Duration `yaml:"default"`
	Shutdown    Duration `yaml:"shutdown"` // how long in-flight deploys get to finish on SIGTERM; default 50s
}

type DatabaseConfig struct {
	Driver      string `yaml:"driver"`
	URL         string `yaml:"url"`
	AutoMigrate bool   `yaml:"autoMigrate"`
}

type StorageConfig struct {
	Driver string   `yaml:"driver"`
	S3     S3Config `yaml:"s3"`
	FS     FSConfig `yaml:"fs"`
}

type S3Config struct {
	Bucket         string `yaml:"bucket"`
	Region         string `yaml:"region"`
	Endpoint       string `yaml:"endpoint"`
	Prefix         string `yaml:"prefix"`
	ForcePathStyle bool   `yaml:"forcePathStyle"`
	Checksums      string `yaml:"checksums"`
}

type FSConfig struct {
	Root string `yaml:"root"`
}

type AuthConfig struct {
	Provider string        `yaml:"provider"`
	OIDC     OIDCConfig    `yaml:"oidc"`
	Admins   AdminsConfig  `yaml:"admins"`
	Session  SessionConfig `yaml:"session"`
}

type OIDCConfig struct {
	Issuer               string   `yaml:"issuer"`
	ClientID             string   `yaml:"clientId"`
	ClientSecret         string   `yaml:"clientSecret"`
	Scopes               []string `yaml:"scopes"`
	AllowedEmailDomains  []string `yaml:"allowedEmailDomains"`
	RequireVerifiedEmail bool     `yaml:"requireVerifiedEmail"`
}

type AdminsConfig struct {
	Emails []string    `yaml:"emails"`
	Claim  ClaimConfig `yaml:"claim"`
}

type ClaimConfig struct {
	Name   string   `yaml:"name"`
	Values []string `yaml:"values"`
}

type SessionConfig struct {
	Secrets []string `yaml:"secrets"`
	TTL     Duration `yaml:"ttl"`
}

type DeployConfig struct {
	MaxZipBytes           Bytes    `yaml:"maxZipBytes"`
	MaxFiles              int      `yaml:"maxFiles"`
	MaxFileBytes          Bytes    `yaml:"maxFileBytes"`
	MaxTotalBytes         Bytes    `yaml:"maxTotalBytes"`
	UploadConcurrency     int      `yaml:"uploadConcurrency"`
	MaxConcurrentDeploys  int      `yaml:"maxConcurrentDeploys"`
	LeaseTTL              Duration `yaml:"leaseTTL"`
	SupersededGracePeriod Duration `yaml:"supersededGracePeriod"`
	KeepHistory           int      `yaml:"keepHistory"`
}

type LimitsConfig struct {
	MaxSitesPerUser int `yaml:"maxSitesPerUser"`
}

type TokensConfig struct {
	DefaultTTL Duration `yaml:"defaultTTL"`
	MaxTTL     Duration `yaml:"maxTTL"`
}

type RetentionConfig struct {
	Default     Duration   `yaml:"default"`
	Presets     []Duration `yaml:"presets"`
	MaxCustom   Duration   `yaml:"maxCustom"`
	AllowPinned bool       `yaml:"allowPinned"`
}

type SlugsConfig struct {
	Reserved []string `yaml:"reserved"`
}

// SocialConfig bounds what members may write on each other's sites. MaxCommentBytes is a storage
// bound and so counts bytes rather than characters, which is what the API enforces and what
// GET /api/v1/instance reports.
type SocialConfig struct {
	MaxCommentBytes int `yaml:"maxCommentBytes"`
}

// ProfilesConfig bounds what a member may put on their own profile. Both are storage bounds and so
// count bytes: MaxAvatarBytes the object the upload writes, MaxBioBytes the trimmed text. The API
// enforces both and GET /api/v1/instance reports them, so the dashboard's own counters are these
// values rather than a second copy of them.
type ProfilesConfig struct {
	MaxAvatarBytes Bytes `yaml:"maxAvatarBytes"`
	MaxBioBytes    int   `yaml:"maxBioBytes"`
}

type CacheConfig struct {
	Dir              string `yaml:"dir"`
	MaxBytes         Bytes  `yaml:"maxBytes"`
	MaxObjectBytes   Bytes  `yaml:"maxObjectBytes"`
	ManifestMaxBytes Bytes  `yaml:"manifestMaxBytes"`
}

type ReaperConfig struct {
	Interval Duration `yaml:"interval"`
}

type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

func days(n int) Duration { return Duration(time.Duration(n) * 24 * time.Hour) }

// Default returns the built-in defaults from spec section 7. Required fields are empty.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Listen:        ":8080",
			MetricsListen: ":9090",
			SpoolDir:      "/tmp/dropshelf",
			Timeouts: TimeoutsConfig{
				ReadHeader:  Duration(10 * time.Second),
				Idle:        Duration(120 * time.Second),
				Upload:      Duration(15 * time.Minute),
				LongPollMax: Duration(60 * time.Second),
				Default:     Duration(30 * time.Second),
				Shutdown:    Duration(50 * time.Second),
			},
		},
		Database: DatabaseConfig{Driver: "sqlite", URL: "file:/data/dropshelf.db", AutoMigrate: true},
		Storage: StorageConfig{
			Driver: "s3",
			S3:     S3Config{Region: "eu-north-1", Checksums: "auto"},
			FS:     FSConfig{Root: "/data/blobs"},
		},
		Auth: AuthConfig{
			Provider: "oidc",
			OIDC:     OIDCConfig{Scopes: []string{"openid", "profile", "email"}, RequireVerifiedEmail: true},
			Session:  SessionConfig{TTL: Duration(24 * time.Hour)},
		},
		Deploy: DeployConfig{
			MaxZipBytes:           Bytes(100 << 20),
			MaxFiles:              5000,
			MaxFileBytes:          Bytes(25 << 20),
			MaxTotalBytes:         Bytes(500 << 20),
			UploadConcurrency:     16,
			MaxConcurrentDeploys:  4,
			LeaseTTL:              Duration(2 * time.Minute),
			SupersededGracePeriod: Duration(60 * time.Second),
			KeepHistory:           5,
		},
		Limits: LimitsConfig{MaxSitesPerUser: 100},
		Tokens: TokensConfig{DefaultTTL: days(90), MaxTTL: days(365)},
		Retention: RetentionConfig{
			Default:     days(7),
			Presets:     []Duration{days(1), days(7), days(30), days(90)},
			MaxCustom:   days(365),
			AllowPinned: true,
		},
		Social:   SocialConfig{MaxCommentBytes: 4096},
		Profiles: ProfilesConfig{MaxAvatarBytes: Bytes(2 << 20), MaxBioBytes: 1024},
		Slugs: SlugsConfig{Reserved: []string{
			"www", "api", "admin", "mail", "static", "assets", "docs", "status", "auth", "login", "logout",
			"signin", "sso", "oauth", "account", "accounts", "secure", "security", "password", "mcp", "cli",
			"dropshelf", "help", "support", "it", "hr",
		}},
		// The object cache lives on disk under Dir, so MaxBytes is disk and 1GB is what is safe on any
		// machine the binary runs on; the Kubernetes overlays set the production value against their
		// volume. MaxObjectBytes is the threshold above which an object streams from the bucket
		// uncached, and with a local file behind the cache it can sit far above the 5MB the heap cache
		// allowed. The manifest cache stays in memory: ManifestMaxBytes bounds the JSON as fetched,
		// but what the cache retains is the parsed manifest, which measures 1.3 to 1.6 times its own
		// encoding; at 64MB a full manifest cache was 84 to 100 MiB of heap, and 40MB is the largest
		// round number that fits a 512 MiB container beside everything else.
		Cache:  CacheConfig{Dir: "/var/cache/dropshelf", MaxBytes: Bytes(1 << 30), MaxObjectBytes: Bytes(64 << 20), ManifestMaxBytes: Bytes(40 << 20)},
		Reaper: ReaperConfig{Interval: Duration(60 * time.Second)},
		Log:    LogConfig{Level: "info", Format: "json"},
	}
}

// isDefaultPort reports whether port is the scheme's default, which browsers leave out of an origin.
func isDefaultPort(scheme, port string) bool {
	return (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
}

// originOf serialises an origin the way a browser does: lowercase scheme and host, and the port
// only when it is not the scheme's default. host is a bare hostname, without brackets or a port.
func originOf(scheme, host, port string) string {
	scheme, host = strings.ToLower(scheme), strings.ToLower(host)
	if strings.Contains(host, ":") { // an IPv6 literal, which url.Hostname strips the brackets from
		host = "[" + host + "]"
	}
	if port != "" && !isDefaultPort(scheme, port) {
		host += ":" + port
	}
	return scheme + "://" + host
}

// PublicOrigin returns the origin of PublicBaseURL in the exact form a browser puts in the Origin
// header, since the CSRF check compares the two for equality: HTTPS://Drop.Example.COM and
// https://drop.example.com:443 both become https://drop.example.com.
func (s ServerConfig) PublicOrigin() string {
	u, err := url.Parse(s.PublicBaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return originOf(u.Scheme, u.Hostname(), u.Port())
}

// SiteURL returns the public URL for a slug, e.g. https://foo.drop.example.com or http://foo.drop.localhost:8080.
// It is normalised like PublicOrigin, so a site link never carries a default port or an uppercase host.
func (s ServerConfig) SiteURL(slug string) string {
	u, err := url.Parse(s.PublicBaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return originOf(u.Scheme, slug+"."+s.BaseDomain, u.Port())
}

// dnsLabelMax is the longest a single DNS label may be, which is the whole of the constraint on a
// preview host: "v<n>--<slug>" is one label, so that it stays inside the single-label wildcard the
// certificate and the ingress carry.
const dnsLabelMax = 63

// previewVersionMax is the largest version a preview address can name. It is the other half of
// slug.MaxLen: "v" plus seven digits is eight characters, the separator is two, and a slug is at
// most 53, which is a DNS label exactly. Ten million deploys of one site is unreachable in practice;
// the bound exists so the slug limit can be fixed rather than shrinking as a site ages.
const previewVersionMax = 9999999

// PreviewURL returns the address one version is served at, e.g.
// https://v7--foo.drop.example.com. A version has an address of its own so that a site's own address
// never has to carry which version a particular person is looking at.
//
// The separator is "--" because internal/slug forbids it inside a slug, so a preview host can never
// collide with a site and the router can split the label unambiguously.
//
// It returns "" when no address can be built, and the caller then omits previewUrl for that version,
// the same as it does for a version whose objects have been purged.
func (s ServerConfig) PreviewURL(slug string, version int) string {
	u, err := url.Parse(s.PublicBaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" || slug == "" {
		return ""
	}
	if version < 1 || version > previewVersionMax {
		return ""
	}
	// The slug is held to its own rule rather than to the assembled length. Checking only the label
	// would let a 54-character slug through at v1, where the label is 58 and fits, and then refuse
	// the same site at v10000 -- a ceiling that shrinks as a site ages, which is the exact defect
	// the fixed reservation exists to remove. slugName is an alias because "slug" is the parameter.
	if slugName.Validate(slug) != nil {
		return ""
	}
	label := "v" + strconv.Itoa(version) + "--" + slug
	// Unreachable given the two checks above, and kept as the statement of what they are for: the
	// reservation is what makes this true, so if either bound is ever loosened this is what fails.
	if len(label) > dnsLabelMax {
		return ""
	}
	return originOf(u.Scheme, label+"."+s.BaseDomain, u.Port())
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}`)

// expand replaces ${VAR} and ${VAR:-default}. A reference to an unset variable without a default is an error.
func expand(text []byte, lookupEnv func(string) (string, bool)) ([]byte, error) {
	var missing []string
	out := envRef.ReplaceAllFunc(text, func(m []byte) []byte {
		sub := envRef.FindSubmatch(m)
		name, def := string(sub[1]), sub[2]
		if v, ok := lookupEnv(name); ok {
			return []byte(v)
		}
		if def != nil {
			return def
		}
		missing = append(missing, name)
		return m
	})
	if len(missing) > 0 {
		return nil, fmt.Errorf("config: unset environment variables referenced: %s", strings.Join(missing, ", "))
	}
	return out, nil
}

// Parse decodes YAML text over the defaults, expands ${VAR} references, applies env overrides and validates.
func Parse(text []byte, lookupEnv func(string) (string, bool)) (*Config, error) {
	expanded, err := expand(text, lookupEnv)
	if err != nil {
		return nil, err
	}
	c := Default()
	dec := yaml.NewDecoder(strings.NewReader(string(expanded)))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := applyEnv(c, lookupEnv); err != nil {
		return nil, err
	}
	if err := Validate(c); err != nil {
		return nil, err
	}
	return c, nil
}

// Load reads the file at path and parses it. An empty path means defaults plus env only.
func Load(path string, lookupEnv func(string) (string, bool)) (*Config, error) {
	var text []byte
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("config: read %s: %w", path, err)
		}
		text = b
	}
	return Parse(text, lookupEnv)
}

// applyEnv and Validate are implemented in env.go and validate.go.
