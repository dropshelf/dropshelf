package api

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// start.md is what an agent reads to set itself up with the dropshelf CLI (design 2026-11-12, agent
// onboarding). The member pastes one line naming it; the agent follows it.

func startGuide(t *testing.T, version string, oauth bool) string {
	t.Helper()
	inst := InstanceRepr{BaseURL: "https://drop.example.com", Version: version, MCP: MCPRepr{OAuth: oauth}}
	return string(RenderStartGuide(inst))
}

func TestStartGuideNamesTheInstanceAndItsRelease(t *testing.T) {
	g := startGuide(t, "v1.4.2", true)
	require.Contains(t, g, "https://drop.example.com")
	require.Contains(t, g, "v1.4.2")
	require.Contains(t, g, "https://github.com/dropshelf/dropshelf/releases/download/v1.4.2/")
	require.Contains(t, g, "dropshelf_v1.4.2_")
	require.Contains(t, g, "dropshelf upgrade --instance https://drop.example.com")
	require.Contains(t, g, "dropshelf whoami --instance https://drop.example.com")
	require.Contains(t, g, "dropshelf login https://drop.example.com")
	require.Contains(t, g, "DROPSHELF_DOWNLOAD_URL")
	require.Contains(t, g, "--strip-components=1")
	require.Contains(t, g, "aarch64")
	require.Contains(t, g, "MINGW")
	require.Contains(t, g, "A browser opens")
	require.Contains(t, g, "terminal", "an agent without one is told so")
	require.Contains(t, g, "MCP", "and pointed to the MCP choice")
	require.NotRegexp(t, `dropshelf upgrade(\s*$|\s*\n| --yes)`, g, "upgrade always names the instance")
	require.NotContains(t, g, "—")
}

// On an instance that connects company data, the agent offers to connect the member's servers after
// the sign-in, through the CLI and never with a token in the chat; elsewhere the step is not there.
func TestStartGuideOffersToConnectDataWhenConnectorsAreOn(t *testing.T) {
	inst := InstanceRepr{BaseURL: "https://drop.example.com", Version: "v1.4.2", MCP: MCPRepr{OAuth: true}}
	off := string(RenderStartGuide(inst))
	require.NotContains(t, off, "Connect their data")
	require.Contains(t, off, "## 7. Install the CLI's skill for yourself")
	require.Contains(t, off, "## 8. Next")

	inst.Platform.Connectors.Enabled = true
	on := string(RenderStartGuide(inst))
	require.Contains(t, on, "## 7. Connect their data")
	require.Contains(t, on, "dropshelf connections connect <source> --instance https://drop.example.com")
	require.Contains(t, on, "Never ask for the token in the chat.")
	require.Contains(t, on, "## 8. Install the CLI's skill for yourself")
	require.Contains(t, on, "## 9. Next")
	require.NotContains(t, on, "—")
}

func TestStartGuideNeverWeakensChecks(t *testing.T) {
	g := startGuide(t, "v1.4.2", true)
	for _, bad := range []string{"curl -k", "--insecure", "SkipCertificateCheck", "Invoke-Expression"} {
		require.NotContains(t, g, bad)
	}
	// A pipe into a shell; "| sha256sum" is a checksum check, not one.
	require.NotRegexp(t, `\|\s*(sh|bash|zsh|iex)\b`, g)
}

func TestStartGuideForADevelopmentBuildReadsTheLatestRelease(t *testing.T) {
	for _, v := range []string{"dev", "v1.2.3-4-gabc1234", "v1.2.3-dirty", "v1.2.3-4-gabc1234-dirty"} {
		g := startGuide(t, v, true)
		require.Contains(t, g, "releases/latest/download/SHA256SUMS", v)
		require.Contains(t, g, "development build", v)
		require.NotContains(t, g, "releases/download/"+v, v)
	}
	g := startGuide(t, "v1.5.0-rc.1", true)
	require.Contains(t, g, "releases/download/v1.5.0-rc.1/", "a pre-release is a release")
}

func TestStartGuideWithoutOAuthUsesATokenOnly(t *testing.T) {
	g := startGuide(t, "v1.4.2", false)
	require.Contains(t, g, "dropshelf login https://drop.example.com --token")
	require.Contains(t, g, "https://drop.example.com/tokens")
	require.NotContains(t, g, "A browser opens")
}

func TestStartGuideIsServedTheSameToEveryone(t *testing.T) {
	h, err := Docs("https://drop.example.com/", InstanceRepr{BaseURL: "https://drop.example.com", Version: "v1.4.2"})
	require.NoError(t, err)
	get := func(auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://drop.example.com/start.md", nil)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr
	}
	a, b := get(""), get("Bearer anything")
	require.Equal(t, 200, a.Code)
	require.Equal(t, "text/markdown; charset=utf-8", a.Header().Get("Content-Type"))
	require.Equal(t, a.Body.String(), b.Body.String())
	require.NotContains(t, a.Body.String(), "//start.md")
	require.Contains(t, DiscoveryPaths, "/start.md")
	llms := httptest.NewRecorder()
	h.ServeHTTP(llms, httptest.NewRequest("GET", "https://drop.example.com/llms.txt", nil))
	require.Contains(t, llms.Body.String(), "https://drop.example.com/start.md")
	miss := httptest.NewRecorder()
	h.ServeHTTP(miss, httptest.NewRequest("GET", "https://drop.example.com/nope", nil))
	require.Contains(t, miss.Body.String(), "/start.md")
}

// From the branch review: start.md describes only what the CLI does.

// Step 1 is local: `dropshelf version` asks the last instance the CLI knew, which can be slow or
// fail and read as "not installed".
func TestStartGuideChecksTheCLIWithoutTheNetwork(t *testing.T) {
	g := startGuide(t, "v1.4.2", true)
	require.Contains(t, g, "`dropshelf --version`")
	require.NotContains(t, g, "`dropshelf version`")
}

// The upgrade step stops the agent only on a failed check; any other refusal (a newer CLI from
// another instance's line, no signing key yet, a package manager's install) is told to the member
// and the setup goes on, and a downgrade is never forced.
func TestStartGuideTreatsOnlyAFailedCheckInTheUpgradeAsAStop(t *testing.T) {
	g := startGuide(t, "v1.4.2", true)
	require.Contains(t, g, "dropshelf upgrade --instance https://drop.example.com")
	require.Contains(t, g, "signature or checksum")
	require.Contains(t, g, "Never add `--yes`")
	require.Contains(t, g, "go on to step 5")
}

// A development build names no release line, so upgrade would refuse it: the step is not there.
func TestStartGuideForADevelopmentBuildSkipsTheUpgrade(t *testing.T) {
	g := startGuide(t, "dev", true)
	require.NotContains(t, g, "dropshelf upgrade --instance")
}

// The type guide needs a type outside a linked folder.
func TestStartGuideNamesAGuideThatRuns(t *testing.T) {
	g := startGuide(t, "v1.4.2", true)
	require.Contains(t, g, "`dropshelf guide <type>`")
	require.NotContains(t, g, "`dropshelf guide`,")
}

// The member runs the token login in their own terminal, where ~/.local/bin may not be on the PATH.
func TestStartGuideGivesTheMemberTheFullPath(t *testing.T) {
	for _, oauth := range []bool{true, false} {
		g := startGuide(t, "v1.4.2", oauth)
		require.Contains(t, g, "with the full path to `dropshelf`", oauth)
	}
}

// Git Bash's terminal is not one the CLI can hide a token on: the guide sends Windows members to
// PowerShell or Windows Terminal for the login they type themselves.
func TestStartGuideSendsAWindowsTokenLoginToATerminalThatHidesIt(t *testing.T) {
	for _, oauth := range []bool{true, false} {
		require.Contains(t, startGuide(t, "v1.4.2", oauth), "PowerShell or Windows Terminal, not Git Bash", oauth)
	}
}

// After signing in, the agent installs the CLI's skill for itself and reads it now, since a skill
// installed mid-session is often loaded only in the next (CLI skills design).
func TestStartGuideInstallsTheCLISkill(t *testing.T) {
	g := startGuide(t, "v1.4.2", true)
	require.Contains(t, g, "dropshelf skills install --yes --agent")
	for _, id := range []string{"claude-code", "codex", "cursor", "opencode"} {
		require.Contains(t, g, id)
	}
	require.Contains(t, g, "dropshelf skills show")
}
