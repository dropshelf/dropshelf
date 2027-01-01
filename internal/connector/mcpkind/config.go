// Package mcpkind is the connector kind whose sources are MCP servers: a drop declares tool calls,
// and each call runs on a member's own connection to the server, which decides what that member may
// see (design 2026-11-21). It registers itself with package connector from init.
package mcpkind

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/dropshelf/dropshelf/internal/connector"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Driver is the driver name of every source of this kind.
const Driver = "mcp"

// Kind is the name of the kind MCP sources are of.
const Kind = "mcp"

// How members sign in to a source.
const (
	AuthOAuth = "oauth"
	AuthToken = "token"
	// AuthNone is a server that asks nobody to sign in: it is called with no credential.
	AuthNone = "none"
)

// Which tools a drop may call.
const (
	// AllowReadOnly is every tool that says of itself that it only reads. What the tool says is
	// read where it is called.
	AllowReadOnly = "readonly"
	// AllowListed is the tools an admin ticked, and no others.
	AllowListed = "listed"
	// AllowAll is every tool the server has, whatever it says of itself: a drop may call a tool
	// that writes. Only an admin who says so outright gets it.
	AllowAll = "all"
)

// Which drops may use a source.
const (
	DropsAny        = "any"
	DropsRestricted = "restricted"
)

// Config is an MCP source's configuration (design section 5.1).
type Config struct {
	// URL is the server's Streamable HTTP address.
	URL string `json:"url"`
	// Auth is how a member signs in: oauth or token.
	Auth string `json:"auth"`
	// OAuthClientID is the client dropshelf signs in as, for a server that does not register
	// clients itself. Its secret, when it has one, is the source's sealed credential.
	OAuthClientID string `json:"oauthClientId,omitempty"`
	// OAuthIssuer is the sign-in server's address, as its own metadata names it. With it set,
	// dropshelf signs members in there and nowhere the MCP server's metadata points; it is
	// required with a client id, whose secret must reach no other server.
	OAuthIssuer string `json:"oauthIssuer,omitempty"`
	// Allow is which tools a drop may call: readonly, listed or all. Left out, it is listed when Tools
	// names any and readonly when it names none.
	Allow string `json:"allow,omitempty"`
	// Tools are the tools a drop may call when Allow is listed.
	Tools []string `json:"tools"`
	// Drops is which drops may use the source: any, or restricted and private ones only.
	Drops string `json:"drops,omitempty"`
	// Policy is the registered policy new calls start under.
	Policy string `json:"policy,omitempty"`
	// Access is the registered access mode.
	Access string `json:"access,omitempty"`
}

// ParseConfig reads the config of a source being saved: StoredConfig, and its policy and access mode
// must be ones this build has. The address's scheme is CheckURL's, against the instance's setting.
func ParseConfig(raw json.RawMessage) (Config, error) { return ParseConfigOver(raw, nil) }

// ParseConfigOver is ParseConfig for a source that is being edited: a policy or an access mode this
// build does not have may stay when the source already carries it, so that a source another build
// saved can still be edited here. It keeps reading the careful way, and no other source may take it.
func ParseConfigOver(raw, stored json.RawMessage) (Config, error) {
	c, err := StoredConfig(raw)
	if err != nil {
		return Config{}, err
	}
	// What the source carries already; a stored config that cannot be read keeps nothing.
	var was Config
	if len(stored) > 0 {
		was, _ = StoredConfig(stored)
	}
	// An edit that does not say which tools are allowed keeps the source's rule. Left to the
	// default, clearing a list would open the source to every tool that says it only reads.
	if was.Allow == AllowListed && !saysAllow(raw) {
		c.Allow = AllowListed
	}
	if _, ok := connector.LookupPolicy(c.Policy); !ok && c.Policy != was.Policy {
		return Config{}, fmt.Errorf("policy %q is not one this server has: %s", c.Policy, strings.Join(connector.PolicyNames(), ", "))
	}
	if _, ok := connector.LookupAccessMode(c.Access); !ok && c.Access != was.Access {
		return Config{}, fmt.Errorf("access %q is not one this server has: %s", c.Access, strings.Join(connector.AccessModeNames(), ", "))
	}
	return c, nil
}

// StoredConfig reads a saved source's config and fills its defaults. It does not ask whether this
// build has the policy or the access mode: a source saved by another build still loads. Holds reads
// a policy it does not know the careful way, and a call runs on the connection the access resolver
// answers whatever mode the source names.
func StoredConfig(raw json.RawMessage) (Config, error) {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("the source's configuration is not valid: %v", err)
	}
	u, err := url.Parse(c.URL)
	switch {
	case err != nil || u.Scheme == "":
		return Config{}, errors.New("the address is not a URL, such as https://mcp.example.com/mcp")
	case u.Host == "" || u.Hostname() == "":
		return Config{}, errors.New("the address has no host")
	case u.User != nil:
		return Config{}, errors.New("the address may not carry a user or a password")
	case u.Fragment != "" || strings.Contains(c.URL, "#"):
		return Config{}, errors.New("the address may not carry a fragment")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return Config{}, fmt.Errorf("the address's port %s is not a port", p)
		}
	}
	if c.Auth != AuthOAuth && c.Auth != AuthToken && c.Auth != AuthNone {
		return Config{}, fmt.Errorf("auth is oauth, token or none, not %q", c.Auth)
	}
	if c.OAuthClientID != "" && c.Auth != AuthOAuth {
		return Config{}, errors.New("a client id is for auth oauth only")
	}
	if c.OAuthIssuer != "" {
		iu, err := url.Parse(c.OAuthIssuer)
		switch {
		case c.Auth != AuthOAuth:
			return Config{}, errors.New("oauthIssuer is for auth oauth only")
		case err != nil || iu.Host == "" || iu.User != nil || iu.Fragment != "" || iu.RawQuery != "":
			return Config{}, errors.New("oauthIssuer is the sign-in server's address, such as https://login.example.com")
		}
	}
	if c.OAuthClientID != "" && c.OAuthIssuer == "" {
		return Config{}, errors.New("a client id needs oauthIssuer, the sign-in server's address: the client's secret is sent there and nowhere else")
	}
	seen := map[string]bool{}
	for _, t := range c.Tools {
		switch {
		case t == "":
			return Config{}, errors.New("a tool name is empty")
		case seen[t]:
			return Config{}, fmt.Errorf("tool %s is listed twice", t)
		}
		seen[t] = true
	}
	if c.Tools == nil {
		c.Tools = []string{}
	}
	switch {
	case c.Allow == "" && len(c.Tools) > 0:
		c.Allow = AllowListed
	case c.Allow == "":
		c.Allow = AllowReadOnly
	case c.Allow == AllowReadOnly && len(c.Tools) > 0:
		return Config{}, errors.New("tools are for allow listed; allow readonly takes every tool that says it only reads")
	case c.Allow == AllowAll && len(c.Tools) > 0:
		return Config{}, errors.New("tools are for allow listed; allow all takes every tool")
	case c.Allow != AllowReadOnly && c.Allow != AllowListed && c.Allow != AllowAll:
		return Config{}, fmt.Errorf("allow is readonly, listed or all, not %q", c.Allow)
	}
	if c.Drops == "" {
		c.Drops = DropsAny
	}
	if c.Drops != DropsAny && c.Drops != DropsRestricted {
		return Config{}, fmt.Errorf("drops is any or restricted, not %q", c.Drops)
	}
	if c.Policy == "" {
		c.Policy = store.PolicyOpen
	}
	if c.Access == "" {
		c.Access = connector.AccessOwn
	}
	return c, nil
}

// Allows reports whether a drop may name tool in a call. A source that allows every read-only tool
// allows any name here: whether the tool says it only reads is read from the server where it is
// called (Client.Call), since only the server knows. A source that allows all tools allows any name.
func (c Config) Allows(tool string) bool {
	return c.Allow == AllowReadOnly || c.Allow == AllowAll || slices.Contains(c.Tools, tool)
}

// NoSignIn reports whether the server asks nobody to sign in.
func (c Config) NoSignIn() bool { return c.Auth == AuthNone }

// Origin is where a member's token may go: the address's scheme, host and port, written one way
// whatever the address's spelling. The host is lower-case and a port that is the scheme's own, or
// empty, is left out, so two spellings of one place compare equal.
func (c Config) Origin() string {
	u, err := url.Parse(c.URL)
	if err != nil {
		return ""
	}
	return originOf(u)
}

// Endpoint is the server's whole address written one way: its origin, its path without a trailing
// slash, and its query. Two sources name the same server only when this is equal. An address that
// cannot be read is "".
func (c Config) Endpoint() string {
	u, err := url.Parse(c.URL)
	if err != nil || u.Host == "" {
		return ""
	}
	e := originOf(u) + strings.TrimSuffix(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		e += "?" + u.RawQuery
	}
	return e
}

func originOf(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		return scheme + "://" + host
	}
	return scheme + "://" + host + ":" + port
}

// CheckURL holds the address's scheme against the instance's setting: https, or http when the
// instance allows servers without TLS.
func (c Config) CheckURL(allowHTTP bool) error {
	u, err := url.Parse(c.URL)
	if err != nil {
		return errors.New("the address is not a URL")
	}
	switch {
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && allowHTTP:
		return nil
	case u.Scheme == "http":
		return errors.New("the address must be https; an operator can allow http with connectors.mcp.allowHTTP")
	}
	return fmt.Errorf("the address must be https, not %s", u.Scheme)
}

// saysAllow reports whether a config as sent names its allow rule.
func saysAllow(raw json.RawMessage) bool {
	var in struct {
		Allow *string `json:"allow"`
	}
	return json.Unmarshal(raw, &in) == nil && in.Allow != nil && *in.Allow != ""
}
