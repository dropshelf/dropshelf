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

// client resolves a client id: the CLI in-process, any other through the allowlist.
func (s *Server) client(ctx context.Context, id string) (*Client, error) {
	if id == s.CLIClientID() {
		return &Client{ID: id, Name: "dropshelf CLI", RedirectURIs: []string{cliRedirect}}, nil
	}
	return s.cfg.Clients.Get(ctx, id)
}

// clientAllowed says whether a client id may use the token endpoint.
func (s *Server) clientAllowed(id string) bool {
	if id == s.CLIClientID() {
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
	if clientID != s.CLIClientID() {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false
	}
	want, _ := url.Parse(s.issuer)
	return strings.EqualFold(u.Scheme, want.Scheme) && strings.EqualFold(u.Host, want.Host) &&
		strings.TrimSuffix(u.Path, "/") == strings.TrimSuffix(want.Path, "/")
}
