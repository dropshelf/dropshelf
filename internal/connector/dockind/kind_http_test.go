package dockind

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/connector"
)

// A call's keys are for a source that calls an API: the drop's own documents refuse them.
func TestACallIsRefusedOnTheDocumentsSource(t *testing.T) {
	err := kind{}.ValidateDef(connector.QueryDef{Name: "q", Source: connector.DocsSource, HTTP: &connector.HTTPDef{Method: "GET", Path: "/items"}})
	require.ErrorContains(t, err, "query q has a path, and its source "+connector.DocsSource+" does not call an api")
}
