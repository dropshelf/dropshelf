package oauth

import (
	"encoding/json"
	"net/http"
)

// MetadataPath is where the authorization server metadata (RFC 8414) is served.
const MetadataPath = "/.well-known/oauth-authorization-server"

// serverMetadata is the document of design section 5.10. It is a struct of its own rather than the
// MCP SDK's oauthex.AuthServerMeta, which has no field for the two booleans that make Claude Code and
// Codex pick their Client ID Metadata Documents, and always writes a jwks_uri this server has none of.
type serverMetadata struct {
	Issuer                          string   `json:"issuer"`
	AuthorizationEndpoint           string   `json:"authorization_endpoint"`
	TokenEndpoint                   string   `json:"token_endpoint"`
	RevocationEndpoint              string   `json:"revocation_endpoint"`
	ResponseTypes                   []string `json:"response_types_supported"`
	GrantTypes                      []string `json:"grant_types_supported"`
	CodeChallengeMethods            []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethods        []string `json:"token_endpoint_auth_methods_supported"`
	ClientIDMetadataDocumentSupport bool     `json:"client_id_metadata_document_supported"`
	AuthorizationResponseIssSupport bool     `json:"authorization_response_iss_parameter_supported"`
	ServiceDocumentation            string   `json:"service_documentation"`
}

func metadataDocument(base string) ([]byte, error) {
	return json.Marshal(serverMetadata{
		Issuer:                          base,
		AuthorizationEndpoint:           base + "/oauth/authorize",
		TokenEndpoint:                   base + "/oauth/token",
		RevocationEndpoint:              base + "/oauth/revoke",
		ResponseTypes:                   []string{"code"},
		GrantTypes:                      []string{"authorization_code", "refresh_token"},
		CodeChallengeMethods:            []string{"S256"},
		TokenEndpointAuthMethods:        []string{"none"},
		ClientIDMetadataDocumentSupport: true,
		AuthorizationResponseIssSupport: true,
		ServiceDocumentation:            base + "/docs/agents.md",
	})
}

func (s *Server) serveMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(s.metadata)
}
