package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// The CLI against the instance's version (design 2026-11-11, versioning addendum): learned from the
// version header on whatever the command asked, checked once per run.

func versionEnv(t *testing.T, cli, server string) (*clitest.Server, *tenv) {
	t.Helper()
	s := clitest.New(t)
	s.InstanceVersion = server
	s.AddDrop("site", clitest.Alice, map[string]string{"index.html": "x"})
	e := newTEnv(t)
	e.signedIn(s)
	e.version = cli
	return s, e
}

func TestAMinorApartIsHintedOnceAfterTheCommand(t *testing.T) {
	s, e := versionEnv(t, "v1.2.0", "v1.3.0")
	require.Equal(t, ExitOK, e.run("versions", "-d", "site"), e.err.String())
	hint := "This CLI is v1.2.0 and " + s.URL + " runs v1.3.0: run dropshelf upgrade to match it."
	require.Equal(t, 1, strings.Count(e.err.String(), hint), e.err.String())
	require.NotContains(t, e.out.String(), "upgrade", "the hint is not in the output")
}

func TestAPatchApartSaysNothing(t *testing.T) {
	_, e := versionEnv(t, "v1.2.0", "v1.2.4")
	require.Equal(t, ExitOK, e.run("versions", "-d", "site"), e.err.String())
	require.NotContains(t, e.err.String(), "upgrade")
}

func TestNoHintInJSONNorWhenTurnedOffNorForADevBuild(t *testing.T) {
	_, e := versionEnv(t, "v1.2.0", "v1.3.0")
	require.Equal(t, ExitOK, e.run("versions", "-d", "site", "--json"), e.err.String())
	require.NotContains(t, e.err.String(), "upgrade")
	e.vars["DROPSHELF_NO_VERSION_WARNING"] = "1"
	require.Equal(t, ExitOK, e.run("versions", "-d", "site"), e.err.String())
	require.NotContains(t, e.err.String(), "upgrade")
	_, d := versionEnv(t, "", "v1.3.0") // "test", which no tag made
	require.Equal(t, ExitOK, d.run("versions", "-d", "site"), d.err.String())
	require.NotContains(t, d.err.String(), "upgrade")
}

func TestACLIBelowTheInstancesMinimumIsRefused(t *testing.T) {
	s, e := versionEnv(t, "v1.2.0", "v1.3.0")
	s.MinCLI = "v1.3.0"
	require.Equal(t, ExitFailure, e.run("versions", "-d", "site"))
	require.Contains(t, e.err.String(), "needs dropshelf v1.3.0 or newer")
	require.Contains(t, e.err.String(), "dropshelf upgrade")
	require.Equal(t, 1, strings.Count(e.err.String(), "dropshelf upgrade"), "the refusal says it once, without a second hint")
}
