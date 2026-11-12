package server

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/compat"
	"github.com/dropshelf/dropshelf/internal/version"
)

// The server names its version on every control-plane answer, a refusal included, so the CLI learns
// it from the request it was making anyway.
func TestEveryControlAnswerNamesTheServersVersion(t *testing.T) {
	a := buildOIDCApp(t, nil)
	rr := do(a.h, "GET", a.controlHost(), "/api/v1/me", nil, nil)
	require.Equal(t, http.StatusUnauthorized, rr.Code)
	require.Equal(t, version.Version, rr.Header().Get(compat.VersionHeader))
	rr = do(a.h, "GET", a.controlHost(), "/openapi.json", nil, nil)
	require.Equal(t, version.Version, rr.Header().Get(compat.VersionHeader))
}
