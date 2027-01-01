package mcpkind

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// A call's keys are for a source that calls an API: a tool source refuses them.
func TestACallIsRefusedOnAToolSource(t *testing.T) {
	err := kind{}.ValidateDef(connector.QueryDef{Name: "q", Source: "company-mcp", HTTP: &connector.HTTPDef{Method: "GET", Path: "/items"}})
	require.ErrorContains(t, err, "query q has a path, and its source company-mcp does not call an api")
}
