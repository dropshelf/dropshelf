package mcpkind

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/dropshelf/dropshelf/internal/store"
)

// PendingFor is how long a sign-in may take from its start to the member's return.
const PendingFor = 10 * time.Minute

// Pending is a sign-in between its start and the member's return from the server. The caller keeps
// it sealed and gives it back to Finish; it holds the verifier, which never leaves dropshelf.
type Pending struct {
	SourceID, UserID string
	Verifier, State  string
	// ReturnTo is where the member goes once connected, a path of the caller's choosing.
	ReturnTo string
	Expires  time.Time
	// ClientID and TokenEndpoint are who dropshelf signs in as and where it trades the code, found
	// when the sign-in began. ClientSecret is set only for a client dropshelf registered itself; a
	// client the admin set keeps its secret on the source.
	ClientID, ClientSecret, TokenEndpoint string
	// Server is the source's server as it was when the sign-in began (serverKey).
	Server string
}

// serverKey names the server a source points at and how members sign in to it. A sign-in begun
// under one key is not finished under another: its code and its token belong to the old server.
func serverKey(cfg Config) string {
	return strings.Join([]string{cfg.Endpoint(), cfg.Auth, strings.TrimSuffix(cfg.OAuthIssuer, "/"), cfg.OAuthClientID}, "|")
}

// errNoSignIn is a server that describes no sign-in anywhere it was looked for: nothing was found,
// as opposed to something found that cannot be used.
var errNoSignIn = errors.New("no metadata found")

// asMeta is the part of an authorization server's metadata the flow needs (RFC 8414).
type asMeta struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	ChallengeMethods      []string `json:"code_challenge_methods_supported"`
	// scopes are the ones the server itself says it supports (RFC 9728), asked for at sign-in:
	// some sign-in servers give a refresh token only when its scope is asked for.
	scopes []string
}

func (c *Client) getJSON(ctx context.Context, address string, into any) (bool, error) {
	if err := c.checkEndpoint(address); err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.plain().Do(req)
	if err != nil {
		return false, fmt.Errorf("mcp: %s did not answer: %w", address, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, err
	}
	return json.Unmarshal(body, into) == nil, nil
}

// discover finds the source's sign-in server and holds what it says to itself. The server is the
// one the admin named on the source, or else the one the MCP server's protected-resource metadata
// names (RFC 9728), or else the MCP server itself. Its metadata (RFC 8414, or OpenID Connect
// discovery) must name that same server as issuer, and every endpoint in it must be on that
// server's own origin: a code, a verifier and a client secret go to the token endpoint, so what
// answers at one address must not be able to send them to another.
func (c *Client) discover(ctx context.Context, cfg Config) (asMeta, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return asMeta{}, err
	}
	base := u.Scheme + "://" + u.Host
	path := strings.TrimSuffix(u.Path, "/")
	issuer := strings.TrimSuffix(cfg.OAuthIssuer, "/")
	// The server's own description of itself is read either way: for where to sign in, unless the
	// source pins that, and for the scopes to ask for.
	pinned := issuer != ""
	if !pinned {
		issuer = base
	}
	var scopes []string
	for _, at := range []string{base + "/.well-known/oauth-protected-resource" + path, base + "/.well-known/oauth-protected-resource"} {
		var prm struct {
			AuthorizationServers []string `json:"authorization_servers"`
			ScopesSupported      []string `json:"scopes_supported"`
		}
		ok, err := c.getJSON(ctx, at, &prm)
		if err != nil {
			if pinned {
				// The source says where to sign in; scopes are a courtesy it can do without.
				break
			}
			return asMeta{}, err
		}
		if !ok {
			continue
		}
		scopes = saneScopes(prm.ScopesSupported)
		if !pinned && len(prm.AuthorizationServers) > 0 {
			issuer = strings.TrimSuffix(prm.AuthorizationServers[0], "/")
		}
		if pinned || len(prm.AuthorizationServers) > 0 {
			break
		}
	}
	iu, err := url.Parse(issuer)
	if err != nil || iu.Host == "" {
		return asMeta{}, fmt.Errorf("mcp: the server names a sign-in server that is not an address: %q", issuer)
	}
	ibase, ipath := iu.Scheme+"://"+iu.Host, strings.TrimSuffix(iu.Path, "/")
	for _, at := range []string{ibase + "/.well-known/oauth-authorization-server" + ipath,
		ibase + "/.well-known/openid-configuration" + ipath, ibase + ipath + "/.well-known/openid-configuration"} {
		var m asMeta
		ok, err := c.getJSON(ctx, at, &m)
		if err != nil {
			return asMeta{}, err
		}
		if !ok || m.AuthorizationEndpoint == "" || m.TokenEndpoint == "" {
			continue
		}
		if strings.TrimSuffix(m.Issuer, "/") != issuer {
			return asMeta{}, fmt.Errorf("mcp: the sign-in server at %s says it is %q; it must name itself", issuer, m.Issuer)
		}
		endpoints := map[string]string{"authorization": m.AuthorizationEndpoint, "token": m.TokenEndpoint}
		if m.RegistrationEndpoint != "" {
			endpoints["registration"] = m.RegistrationEndpoint
		}
		for name, e := range endpoints {
			if err := c.checkEndpoint(e); err != nil {
				return asMeta{}, err
			}
			eu, err := url.Parse(e)
			if err != nil || originOf(eu) != originOf(iu) {
				return asMeta{}, fmt.Errorf("mcp: the sign-in server at %s puts its %s endpoint on another address, which is not followed", issuer, name)
			}
		}
		m.scopes = scopes
		return m, nil
	}
	return asMeta{}, fmt.Errorf("mcp: the sign-in server at %s does not say how to sign in to it (%w)", issuer, errNoSignIn)
}

// register makes dropshelf a client of the authorization server (RFC 7591).
func (c *Client) register(ctx context.Context, endpoint, redirectURI string) (id, secret string, err error) {
	if err := c.checkEndpoint(endpoint); err != nil {
		return "", "", err
	}
	body, _ := json.Marshal(map[string]any{"client_name": "dropshelf", "redirect_uris": []string{redirectURI},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.plain().Do(req)
	if err != nil {
		return "", "", fmt.Errorf("mcp: the sign-in server did not answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if (resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK) || json.Unmarshal(raw, &out) != nil || out.ClientID == "" {
		return "", "", fmt.Errorf("mcp: the sign-in server would not register dropshelf as a client (%s)", resp.Status)
	}
	return out.ClientID, out.ClientSecret, nil
}

func random() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Begin starts a member's sign-in to an OAuth source: it returns the address to send the member to
// and what Finish needs when they come back to redirectURI.
func (c *Client) Begin(ctx context.Context, src *store.ConnectorSource, userID, redirectURI, returnTo string) (string, Pending, error) {
	cfg, err := StoredConfig(src.Config)
	if err != nil {
		return "", Pending{}, err
	}
	if cfg.Auth != AuthOAuth {
		return "", Pending{}, errors.New("mcp: this source takes a token, not an OAuth sign-in")
	}
	if err := cfg.CheckURL(c.AllowHTTP); err != nil {
		return "", Pending{}, fmt.Errorf("mcp: %w", err)
	}
	meta, err := c.discover(ctx, cfg)
	if err != nil {
		return "", Pending{}, err
	}
	p := Pending{SourceID: src.ID, UserID: userID, Verifier: oauth2.GenerateVerifier(), State: random(), ReturnTo: returnTo,
		Expires: c.now().Add(PendingFor), TokenEndpoint: meta.TokenEndpoint, Server: serverKey(cfg)}
	switch {
	case cfg.OAuthClientID != "":
		// The client's secret stays on the source and is read when the code is traded.
		p.ClientID = cfg.OAuthClientID
	case meta.RegistrationEndpoint != "":
		if p.ClientID, p.ClientSecret, err = c.register(ctx, meta.RegistrationEndpoint, redirectURI); err != nil {
			return "", Pending{}, err
		}
	default:
		return "", Pending{}, errors.New("mcp: this server does not register clients itself; an admin sets a client id on the source")
	}
	conf := oauth2.Config{ClientID: p.ClientID, RedirectURL: redirectURI, Endpoint: oauth2.Endpoint{AuthURL: meta.AuthorizationEndpoint}, Scopes: meta.scopes}
	// The resource names the server the token is for, so it is good nowhere else (RFC 8707).
	authURL := conf.AuthCodeURL(p.State, oauth2.S256ChallengeOption(p.Verifier), oauth2.SetAuthURLParam("resource", cfg.URL))
	return authURL, p, nil
}

// Finish completes a sign-in when a member returns with a code. userID is the member who returned:
// they must be the one who began it, or one member's approval would land on another's account. The
// state must be the one Begin made, for this source, within its time. The member is then connected.
func (c *Client) Finish(ctx context.Context, src *store.ConnectorSource, p Pending, userID, redirectURI, state, code string) error {
	switch {
	case p.SourceID != src.ID:
		return errors.New("mcp: this sign-in was started for another source")
	case p.UserID == "" || p.UserID != userID:
		return errors.New("mcp: this sign-in was started by another member")
	case p.State == "" || subtle.ConstantTimeCompare([]byte(p.State), []byte(state)) != 1:
		return errors.New("mcp: this is not the sign-in that was started")
	case c.now().After(p.Expires):
		return errors.New("mcp: the sign-in took too long; start it again")
	case code == "":
		return errors.New("mcp: the server sent the member back without a code")
	}
	cfg, err := StoredConfig(src.Config)
	if err != nil {
		return err
	}
	if p.Server != serverKey(cfg) {
		return errors.New("mcp: the source changed while you were signing in; start it again")
	}
	secret, err := c.clientSecret(src, cfg, p.ClientSecret)
	if err != nil {
		return err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI}, "client_id": {p.ClientID},
		"code_verifier": {p.Verifier}, "resource": {cfg.URL}}
	if secret != "" {
		form.Set("client_secret", secret)
	}
	ts, refused, err := c.tokenRequest(ctx, p.TokenEndpoint, form)
	if err != nil {
		return err
	}
	if refused != "" {
		return fmt.Errorf("mcp: the sign-in server refused the code: %s", refused)
	}
	// A registered client's secret is kept with the connection; a configured one's stays on the source.
	ts.ClientID, ts.ClientSecret, ts.TokenEndpoint = p.ClientID, p.ClientSecret, p.TokenEndpoint
	return c.putFor(ctx, src, cfg, p.UserID, ts)
}

// saneScopes keeps the scopes that can be asked for as they are: short tokens with no space or
// control character, and no more than a sign-in address can carry.
func saneScopes(in []string) []string {
	var out []string
	for _, sc := range in {
		if sc == "" || len(sc) > 128 || strings.ContainsFunc(sc, func(r rune) bool { return r <= ' ' || r == '"' || r == '\\' || r > '~' }) {
			continue
		}
		if out = append(out, sc); len(out) == 32 {
			break
		}
	}
	return out
}
