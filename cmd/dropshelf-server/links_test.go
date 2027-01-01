package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The test API's address rule allows every address, which is what a test of a local API needs and
// what a server must never run with. This program may not link that package, directly or through
// another: only tests and their helpers import it. The check asks about this program alone and
// lives beside it, so it runs again whenever anything the program links changes; each program has
// its own.
func TestThisProgramDoesNotLinkTheTestAPI(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	require.NoError(t, err)
	deps := strings.Split(strings.TrimSpace(string(out)), "\n")
	require.Contains(t, deps, "github.com/dropshelf/dropshelf/internal/connector/httpkind", "the list is this program's packages")
	require.NotContains(t, deps, "github.com/dropshelf/dropshelf/internal/connector/httpkind/apitest",
		"this program links the test API, whose address rule allows everything")
}
