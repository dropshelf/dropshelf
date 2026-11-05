package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/singleflight"

	"github.com/dropshelf/dropshelf/internal/config"
	"github.com/dropshelf/dropshelf/internal/lru"
)

// Client is what the server knows about one MCP client: the name the consent page shows and the
// redirect URIs a code may be sent to.
type Client struct {
	ID           string
	Name         string
	RedirectURIs []string
}

var (
	// errClientNotAllowed is a client_id no allowlist entry names. Nothing is fetched for one.
	errClientNotAllowed = errors.New("oauth: client is not on this instance's allowlist")
	// errClientUnavailable is an allowed client whose metadata document could not be read or did not
	// hold up, with no usable cached copy.
	errClientUnavailable = errors.New("oauth: client metadata document is unavailable")
)

const (
	fetchTimeout    = 5 * time.Second
	maxDocBytes     = 16 << 10
	minCacheTTL     = 5 * time.Minute
	defaultCacheTTL = time.Hour
	maxCacheTTL     = 24 * time.Hour
	// staleFor is how long a cached document is still used when refetching it fails, so a vendor's
	// short outage does not stop members signing in.
	staleFor     = 24 * time.Hour
	maxNameRunes = 64
	cacheBytes   = 1 << 20
)

type cachedClient struct {
	client  *Client
	until   time.Time // fresh until
	fetched time.Time
}

// Clients is the allowlist of design 2026-10-03 section 5.2 and the fetcher of section 5.3. A
// client_id is fetched only when an entry names it, so the fetcher can never be pointed at an
// address the operator did not list.
type Clients struct {
	entries []config.OAuthClient
	http    *http.Client
	now     func() time.Time
	log     *slog.Logger
	metrics Metrics

	cache *lru.LRU[cachedClient]
	group singleflight.Group
}

// NewClients builds the allowlist. httpClient may be nil for one that honours HTTPS_PROXY; a given
// one is copied, and the copy never follows a redirect and gives up after fetchTimeout.
func NewClients(entries []config.OAuthClient, httpClient *http.Client, now func() time.Time, log *slog.Logger, metrics Metrics) *Clients {
	hc := http.Client{Transport: http.DefaultTransport}
	if httpClient != nil {
		hc = *httpClient
	}
	hc.Timeout = fetchTimeout
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if log == nil {
		log = slog.Default()
	}
	size := func(c cachedClient) int64 {
		n := int64(len(c.client.ID) + len(c.client.Name) + 128)
		for _, r := range c.client.RedirectURIs {
			n += int64(len(r))
		}
		return n
	}
	return &Clients{entries: entries, http: &hc, now: now, log: log, metrics: orNoMetrics(metrics), cache: lru.New(cacheBytes, size)}
}

// allowed returns the entry that admits id.
func (c *Clients) allowed(id string) (config.OAuthClient, bool) {
	if config.ValidOAuthClientURL(id) != nil {
		return config.OAuthClient{}, false
	}
	for _, e := range c.entries {
		if e.ID != "" && e.ID == id {
			return e, true
		}
		// A prefix admits a document under it, never the prefix itself or another directory.
		if e.IDPrefix != "" && strings.HasPrefix(id, e.IDPrefix) && len(id) > len(e.IDPrefix) && !strings.HasSuffix(id, "/") {
			return e, true
		}
	}
	return config.OAuthClient{}, false
}

// Get answers the client id names: from its pinned entry, from the cache, or from its document.
func (c *Clients) Get(ctx context.Context, id string) (*Client, error) {
	e, ok := c.allowed(id)
	if !ok {
		return nil, errClientNotAllowed
	}
	if e.Pinned() {
		return &Client{ID: id, Name: e.Name, RedirectURIs: e.RedirectURIs}, nil
	}
	now := c.now()
	cached, hit := c.cache.Get(id)
	if hit && now.Before(cached.until) {
		return cached.client, nil
	}
	// Concurrent misses share one fetch. Its context is detached from any one caller's, so a member
	// who closes the tab does not fail the fetch every other caller is waiting on.
	v, err, _ := c.group.Do(id, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
		defer cancel()
		return c.fetch(fctx, id)
	})
	if err == nil {
		c.metrics.OAuthClientFetch("ok")
		return v.(*Client), nil
	}
	if hit && now.Sub(cached.fetched) < staleFor {
		c.metrics.OAuthClientFetch("stale")
		c.log.Warn("oauth client document refetch failed; using the cached copy", "client_id", id, "error", err)
		return cached.client, nil
	}
	c.metrics.OAuthClientFetch("error")
	c.log.Error("oauth client document fetch failed", "client_id", id, "error", err)
	return nil, fmt.Errorf("%w: %v", errClientUnavailable, err)
}

// clientDocument is the part of a Client ID Metadata Document this server reads.
type clientDocument struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

func (c *Clients) fetch(ctx context.Context, id string) (*Client, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxDocBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxDocBytes {
		return nil, fmt.Errorf("document is over %d bytes", maxDocBytes)
	}
	var doc clientDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("document is not JSON: %w", err)
	}
	cl, err := validateDocument(id, doc)
	if err != nil {
		return nil, err
	}
	now := c.now()
	c.cache.Add(id, cachedClient{client: cl, until: now.Add(cacheTTL(res.Header.Get("Cache-Control"))), fetched: now})
	return cl, nil
}

// validateDocument holds a fetched document to section 5.3: it names itself, it has a name to show,
// every redirect URI is one a native client or an https app may use, and it is a public client.
func validateDocument(id string, doc clientDocument) (*Client, error) {
	if doc.ClientID != id {
		return nil, fmt.Errorf("document's client_id %q is not its own URL", doc.ClientID)
	}
	name := strings.TrimSpace(doc.ClientName)
	if name == "" {
		return nil, errors.New("document has no client_name")
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		name = string([]rune(name)[:maxNameRunes])
	}
	if len(doc.RedirectURIs) == 0 {
		return nil, errors.New("document has no redirect_uris")
	}
	for _, r := range doc.RedirectURIs {
		if err := config.ValidOAuthRedirectURI(r); err != nil {
			return nil, fmt.Errorf("redirect URI %q %v", r, err)
		}
	}
	if m := doc.TokenEndpointAuthMethod; m != "" && m != "none" {
		return nil, fmt.Errorf("token_endpoint_auth_method %q: this server only takes public clients", m)
	}
	return &Client{ID: id, Name: name, RedirectURIs: doc.RedirectURIs}, nil
}

// cacheTTL reads max-age from a Cache-Control header and clamps it, so a vendor can neither make
// every sign-in a fetch nor pin a document for a week.
func cacheTTL(header string) time.Duration {
	for _, part := range strings.Split(header, ",") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || !strings.EqualFold(name, "max-age") {
			continue
		}
		secs, err := strconv.Atoi(strings.Trim(value, `"`))
		if err != nil {
			break
		}
		return min(max(time.Duration(secs)*time.Second, minCacheTTL), maxCacheTTL)
	}
	return defaultCacheTTL
}
