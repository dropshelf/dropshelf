package oauth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// The dropshelf CLI signs in through this server like any agent, as a client the instance serves
// itself (design 2026-11-11 section 7.2). Its id is the address of its own client document on this
// instance, so it is always allowed and is resolved in-process, never fetched.

// CLIClientPath is where the CLI's client document is served.
const CLIClientPath = "/oauth/clients/dropshelf-cli.json"

// cliRedirect is the CLI's redirect: the loopback address, on whatever port the CLI listens on.
const cliRedirect = "http://127.0.0.1/callback"

type cliClientDocument struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
}

// CLIClientID is the CLI's client id on this instance.
func (s *Server) CLIClientID() string { return s.issuer + CLIClientPath }

func (s *Server) serveCLIClient(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_ = json.NewEncoder(w).Encode(cliClientDocument{ClientID: s.CLIClientID(), ClientName: "dropshelf CLI",
		RedirectURIs: []string{cliRedirect}, TokenEndpointAuthMethod: "none", GrantTypes: []string{"authorization_code", "refresh_token"}})
}

// isCLI says id is the CLI's client id, in any spelling of this instance's address: the CLI names
// the instance as its person typed it, and publicBaseURL may carry a default port or capitals.
func (s *Server) isCLI(id string) bool { return sameAddress(id, s.CLIClientID()) }

// sameAddress says two URLs name the same place: scheme and host compared without case, a default
// port the same as none, and a trailing slash ignored. A query, fragment or user part never matches.
func sameAddress(a, b string) bool {
	ua, erra := url.Parse(a)
	ub, errb := url.Parse(b)
	if erra != nil || errb != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	for _, u := range []*url.URL{ua, ub} {
		if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return false
		}
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.EqualFold(u.Scheme, "http") {
			return "80"
		}
		return "443"
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Hostname(), ub.Hostname()) && port(ua) == port(ub) &&
		strings.TrimSuffix(ua.Path, "/") == strings.TrimSuffix(ub.Path, "/")
}

// client resolves a client id: the CLI in-process, any other through the allowlist.
func (s *Server) client(ctx context.Context, id string) (*Client, error) {
	if s.isCLI(id) {
		return &Client{ID: id, Name: "dropshelf CLI", RedirectURIs: []string{cliRedirect}}, nil
	}
	return s.cfg.Clients.Get(ctx, id)
}

// clientAllowed says whether a client id may use the token endpoint.
func (s *Server) clientAllowed(id string) bool {
	if s.isCLI(id) {
		return true
	}
	_, ok := s.cfg.Clients.allowed(id)
	return ok
}

// resourceAllowed says whether a client may ask for tokens for resource: the MCP endpoint for every
// client, and for the CLI the instance itself, whose API it calls.
func (s *Server) resourceAllowed(clientID, raw string) bool {
	if s.resourceMatches(raw) {
		return true
	}
	return s.isCLI(clientID) && sameAddress(raw, s.issuer)
}
