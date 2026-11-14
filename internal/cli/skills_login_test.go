package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// dropshelf login offers the CLI's skill after a sign-in, once per agent, and keeps its own copies
// current, without ever turning a sign-in that worked into a failure (CLI skills design, Login).

const question = "Install the dropshelf-cli skill for"

func loginEnv(t *testing.T) (*clitest.Server, *tenv, *app, string) {
	t.Helper()
	s := clitest.New(t)
	e, a, home := skillEnv(t)
	return s, e, a, home
}

func TestLoginOffersTheSkillAtATerminal(t *testing.T) {
	s, e, a, home := loginEnv(t)
	mkdir(t, home, ".claude")
	e.terminal = true
	e.stdin = "pat-alice\n\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.Contains(t, e.err.String(), question+" Claude Code? [Y/n]")
	got, _ := a.copyState(filepath.Join(home, ".claude", "skills"))
	require.Equal(t, stateCurrent, got)
}

func TestLoginRemembersANoPerAgent(t *testing.T) {
	s, e, a, home := loginEnv(t)
	mkdir(t, home, ".claude")
	e.terminal = true
	e.stdin = "pat-alice\nn\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	got, _ := a.copyState(filepath.Join(home, ".claude", "skills"))
	require.Equal(t, stateNone, got)
	require.Equal(t, []string{"claude-code"}, a.readConfig().Skills.Declined)

	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.NotContains(t, e.err.String(), question, "a no is not asked again")

	mkdir(t, home, ".cursor")
	e.stdin = "pat-alice\n\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.Contains(t, e.err.String(), question+" Cursor? [Y/n]", "an agent found since is asked about")
	got, _ = a.copyState(filepath.Join(home, ".agents", "skills"))
	require.Equal(t, stateCurrent, got)
}

func TestLoginEndOfInputDeclinesNothing(t *testing.T) {
	s, e, a, home := loginEnv(t)
	mkdir(t, home, ".claude")
	e.terminal = true
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	got, _ := a.copyState(filepath.Join(home, ".claude", "skills"))
	require.Equal(t, stateNone, got)
	require.Empty(t, a.readConfig().Skills.Declined)
}

func TestLoginWithoutATerminalOnlyHints(t *testing.T) {
	s, e, a, home := loginEnv(t)
	mkdir(t, home, ".claude")
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.NotContains(t, e.err.String(), question)
	require.Contains(t, e.err.String(), "dropshelf skills install --yes")
	got, _ := a.copyState(filepath.Join(home, ".claude", "skills"))
	require.Equal(t, stateNone, got)
}

func TestLoginSkillsFlag(t *testing.T) {
	s, e, a, home := loginEnv(t)
	mkdir(t, home, ".claude")
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token", "--skills=no"), e.err.String())
	require.NotContains(t, e.err.String(), "dropshelf skills install", "no is quiet")
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token", "--skills=yes"), e.err.String())
	got, _ := a.copyState(filepath.Join(home, ".claude", "skills"))
	require.Equal(t, stateCurrent, got)
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitUsage, e.run("login", s.URL, "--token", "--skills=maybe"))
}

func TestLoginStillSucceedsWhenTheSkillCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	s, e, _, home := loginEnv(t)
	claude := mkdir(t, home, ".claude")
	require.NoError(t, os.Chmod(claude, 0o500))
	t.Cleanup(func() { _ = os.Chmod(claude, 0o755) })
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token", "--skills=yes"), e.err.String())
	require.Contains(t, e.err.String(), filepath.Join(home, ".claude", "skills"))
	c, err := e.creds.Get(s.URL)
	require.NoError(t, err)
	require.NotNil(t, c, "signed in")
}

func TestLoginJSONIsOneDocumentWithSkills(t *testing.T) {
	s, e, _, home := loginEnv(t)
	mkdir(t, home, ".claude")
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token", "--json", "--skills=yes"), e.err.String())
	dec := json.NewDecoder(&e.out)
	var got struct {
		Skills struct{ Installed []string }
	}
	require.NoError(t, dec.Decode(&got))
	require.False(t, dec.More(), "one document")
	require.Equal(t, []string{"claude-code"}, got.Skills.Installed)
}

func TestLoginRefreshesOlderCopiesWithoutAsking(t *testing.T) {
	s, e, a, home := loginEnv(t)
	old := []byte("---\nname: dropshelf-cli\ndescription: older\n---\n")
	folder := filepath.Join(home, ".claude", "skills")
	placeCopy(t, folder, old, "v0.1.0", old)
	e.terminal = true
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.NotContains(t, e.err.String(), question)
	got, _ := a.copyState(folder)
	require.Equal(t, stateCurrent, got)
}

func TestAFailedLoginDoesNothingAboutSkills(t *testing.T) {
	s, e, a, home := loginEnv(t)
	mkdir(t, home, ".claude")
	e.terminal = true
	e.stdin = "pat-nobody\n\n"
	require.NotEqual(t, ExitOK, e.run("login", s.URL, "--token"))
	require.NotContains(t, e.err.String(), question)
	got, _ := a.copyState(filepath.Join(home, ".claude", "skills"))
	require.Equal(t, stateNone, got)
}

// From the review of Tasks 3 and 4.

// --json names what could not be installed, under skills.skipped, with the error.
func TestLoginJSONNamesWhatWasSkipped(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	s, e, _, home := loginEnv(t)
	claude := mkdir(t, home, ".claude")
	require.NoError(t, os.Chmod(claude, 0o500))
	t.Cleanup(func() { _ = os.Chmod(claude, 0o755) })
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token", "--json", "--skills=yes"), e.err.String())
	var got struct {
		Skills struct {
			Refreshed, Installed, Declined, Skipped, Errors []string
		}
	}
	require.NoError(t, json.Unmarshal(e.out.Bytes(), &got))
	require.Equal(t, []string{"claude-code"}, got.Skills.Skipped)
	require.NotEmpty(t, got.Skills.Errors)
	require.NotNil(t, got.Skills.Refreshed)
	require.NotNil(t, got.Skills.Declined)
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("stdout is gone") }

// A sign-in whose message cannot be written says so in its exit code, as before the skill step.
func TestLoginReportsAFailedWriteOfItsMessage(t *testing.T) {
	s, e, _, _ := loginEnv(t)
	e.stdin = "pat-alice\n"
	env := e.envFor()
	env.Stdout = brokenWriter{}
	require.NotEqual(t, ExitOK, Run(context.Background(), env, []string{"login", s.URL, "--token", "--skills=no"}))
}

// The login question names every found agent the copy it writes serves, a declined one included.
func TestLoginNamesEveryAgentASharedCopyServes(t *testing.T) {
	s := clitest.New(t)
	e, a, home := skillEnv(t)
	mkdir(t, home, ".codex")
	mkdir(t, home, ".cursor")
	c := a.readConfig()
	c.Skills.Declined = []string{"codex"}
	require.NoError(t, a.writeConfig(c))
	e.terminal = true
	e.stdin = "pat-alice\n\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.Contains(t, e.err.String(), "Install the dropshelf-cli skill for Codex and Cursor? [Y/n]")
}

// --skills=yes is an explicit request: it installs for a declined agent too, and clears the no.
func TestLoginSkillsYesOverridesADecline(t *testing.T) {
	s := clitest.New(t)
	e, a, home := skillEnv(t)
	mkdir(t, home, ".claude")
	c := a.readConfig()
	c.Skills.Declined = []string{"claude-code"}
	require.NoError(t, a.writeConfig(c))
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token", "--skills=yes"), e.err.String())
	got, _ := a.copyState(filepath.Join(home, ".claude", "skills"))
	require.Equal(t, stateCurrent, got)
	require.Empty(t, a.readConfig().Skills.Declined)
}
