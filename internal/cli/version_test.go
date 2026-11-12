package cli

import (
	"encoding/json"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// dropshelf version and --version.

func TestVersionFlagNeedsNoInstance(t *testing.T) {
	e := newTEnv(t)
	require.Equal(t, ExitOK, e.run("--version"), e.err.String())
	require.Equal(t, "dropshelf test (abc1234) "+runtime.GOOS+"/"+runtime.GOARCH+"\n", e.out.String())
}

func TestVersionNamesTheInstancesVersion(t *testing.T) {
	s := clitest.New(t)
	s.InstanceVersion = "v1.2.0"
	e := newTEnv(t)
	e.signedIn(s)
	e.version = "v1.2.0"
	require.Equal(t, ExitOK, e.run("version"), e.err.String())
	require.Contains(t, e.out.String(), "dropshelf v1.2.0 (abc1234)")
	require.Contains(t, e.out.String(), s.URL+" runs v1.2.0")
	require.Contains(t, e.out.String(), "The CLI matches the instance.")
}

func TestVersionSaysWhenTheCLIAndTheInstanceDiffer(t *testing.T) {
	s := clitest.New(t)
	s.InstanceVersion = "v1.3.0"
	e := newTEnv(t)
	e.signedIn(s)
	e.version = "v1.2.0"
	require.Equal(t, ExitOK, e.run("version"), e.err.String())
	require.Contains(t, e.out.String(), "The CLI is v1.2.0 and the instance v1.3.0: run dropshelf upgrade to match it.")

	require.Equal(t, ExitOK, e.run("version", "--json"), e.err.String())
	var got struct {
		CLI      struct{ Version, Commit, OS, Arch string }
		Instance struct{ URL, Version string }
		Verdict  string
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &got))
	require.Equal(t, "v1.2.0", got.CLI.Version)
	require.Equal(t, "v1.3.0", got.Instance.Version)
	require.Equal(t, s.URL, got.Instance.URL)
	require.Equal(t, "differ", got.Verdict)
}

func TestVersionBelowTheInstancesMinimum(t *testing.T) {
	s := clitest.New(t)
	s.InstanceVersion, s.MinCLI = "v1.3.0", "v1.3.0"
	e := newTEnv(t)
	e.signedIn(s)
	e.version = "v1.2.0"
	require.Equal(t, ExitOK, e.run("version"), e.err.String())
	require.Contains(t, e.out.String(), "dropshelf v1.2.0")
	require.Contains(t, e.out.String(), s.URL+" runs v1.3.0 and needs dropshelf v1.3.0 or newer: run dropshelf upgrade.")
	require.Equal(t, ExitOK, e.run("version", "--json"), e.err.String())
	require.Contains(t, e.out.String(), `"verdict": "too-old"`)
}

// The refusal of a request with no sign-in names the server's version too, so version needs none.
func TestVersionNeedsNoSignIn(t *testing.T) {
	s := clitest.New(t)
	s.InstanceVersion = "v1.3.0"
	e := newTEnv(t)
	e.version = "v1.3.0"
	require.Equal(t, ExitOK, e.run("version", "--instance", s.URL), e.err.String())
	require.Contains(t, e.out.String(), "dropshelf v1.3.0 (abc1234)")
	require.Contains(t, e.out.String(), s.URL+" runs v1.3.0")
	require.Contains(t, e.out.String(), "The CLI matches the instance.")
}

func TestVersionWithNoInstanceAtAll(t *testing.T) {
	e := newTEnv(t)
	require.Equal(t, ExitOK, e.run("version"), e.err.String())
	require.Contains(t, e.out.String(), "dropshelf test (abc1234)")
	require.Contains(t, e.out.String(), "No instance")
}
