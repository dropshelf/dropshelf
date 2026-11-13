package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// From the final review of the CLI skills change.

// Every test machine has its own home and nothing on its PATH, so no test reads or writes the
// developer's real agent skills.
func TestTheTestEnvironmentHasItsOwnHome(t *testing.T) {
	e := newTEnv(t)
	real, _ := os.UserHomeDir()
	require.NotEmpty(t, e.vars["HOME"])
	require.NotEqual(t, real, e.vars["HOME"])
	require.Equal(t, e.vars["HOME"], e.vars["USERPROFILE"])
	require.NotNil(t, e.programs)
}

// A dropshelf-cli folder holding someone's own files and no SKILL.md is not the CLI's: install does
// not write into it, and remove deletes nothing there. Remove deletes only the CLI's two files.
func TestAFolderWithOtherFilesIsNotOurs(t *testing.T) {
	e, a, home := skillEnv(t)
	folder := filepath.Join(home, ".claude", "skills")
	notes := filepath.Join(mkdir(t, folder, "dropshelf-cli"), "notes.md")
	require.NoError(t, os.WriteFile(notes, []byte("mine"), 0o644))
	got, _ := a.copyState(folder)
	require.Equal(t, stateNotOurs, got)
	require.Equal(t, ExitOK, e.run("skills", "install", "--yes", "--agent", "claude-code"), e.err.String())
	_, err := os.Stat(filepath.Join(folder, "dropshelf-cli", "SKILL.md"))
	require.True(t, os.IsNotExist(err), "nothing written into it")
	require.Equal(t, ExitOK, e.run("skills", "remove", "--yes"), e.err.String())
	require.FileExists(t, notes)

	// The CLI's own copy with a file of the person's beside it: remove takes only its two files.
	own := filepath.Join(t.TempDir(), "skills")
	require.NoError(t, a.writeCopy(own))
	extra := filepath.Join(own, "dropshelf-cli", "notes.md")
	require.NoError(t, os.WriteFile(extra, []byte("mine"), 0o644))
	require.NoError(t, a.removeCopy(own))
	require.FileExists(t, extra)
	require.NoFileExists(t, filepath.Join(own, "dropshelf-cli", "SKILL.md"))
}

// Removing the copy in a shared folder removes it for every agent that reads it, and says so.
func TestRemovingASharedCopyNamesEveryAgentThatReadsIt(t *testing.T) {
	e, a, home := skillEnv(t)
	mkdir(t, home, ".codex")
	mkdir(t, home, ".cursor")
	require.NoError(t, a.writeCopy(filepath.Join(home, ".agents", "skills")))
	require.Equal(t, ExitOK, e.run("skills", "remove", "--yes", "--agent", "codex"), e.err.String())
	require.Contains(t, e.err.String(), "Codex and Cursor")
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

// Ctrl-C at the question cancels it: no answer, never a yes waiting for the next Enter.
func TestTheQuestionStopsAtCtrlC(t *testing.T) {
	e, _, _ := skillEnv(t)
	env := e.envFor()
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	env.Stdin = r
	ctx, cancel := context.WithCancel(context.Background())
	a := &app{env: env, ctx: ctx}
	done := make(chan bool)
	go func() {
		yes, answered := a.askYesNo("Install? [Y/n] ")
		done <- yes || answered
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case got := <-done:
		require.False(t, got, "a cancelled question is no answer")
	case <-time.After(2 * time.Second):
		t.Fatal("the question kept waiting after Ctrl-C")
	}
}

// A config.json kept as a symlink (a dotfile manager's) stays a symlink, and its target is written.
func TestAConfigSymlinkIsWrittenThrough(t *testing.T) {
	e, a, _ := skillEnv(t)
	dir := mkdir(t, e.vars["XDG_CONFIG_HOME"], "dropshelf")
	target := filepath.Join(t.TempDir(), "dropshelf-config.json")
	require.NoError(t, os.WriteFile(target, []byte(`{"instance":"https://a"}`), 0o600))
	require.NoError(t, os.Symlink(target, filepath.Join(dir, "config.json")))
	c := a.readConfig()
	c.Skills.Declined = []string{"codex"}
	require.NoError(t, a.writeConfig(c))
	fi, err := os.Lstat(filepath.Join(dir, "config.json"))
	require.NoError(t, err)
	require.NotZero(t, fi.Mode()&os.ModeSymlink, "still a symlink")
	b, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Contains(t, string(b), "codex")
}

// A development build of the CLI does not judge released copies older: it leaves them, as it leaves
// a newer one; only a development build's copy counts as older.
func TestADevelopmentBuildLeavesReleasedCopies(t *testing.T) {
	e, _, home := skillEnv(t)
	e.version = "dev"
	a := &app{env: e.envFor()}
	old := []byte("---\nname: dropshelf-cli\ndescription: released\n---\n")
	released := filepath.Join(home, ".claude", "skills")
	placeCopy(t, released, old, "v1.4.2", old)
	got, _ := a.copyState(released)
	require.Equal(t, stateNewer, got)
	devCopy := filepath.Join(t.TempDir(), "skills")
	placeCopy(t, devCopy, old, "dev", old)
	got, _ = a.copyState(devCopy)
	require.Equal(t, stateOlder, got)
}

// skills upgrade refreshes older copies only: a newer one and one that is not ours stay.
func TestSkillsUpgradeLeavesNewerAndForeignCopies(t *testing.T) {
	e, a, home := skillEnv(t)
	old := []byte("---\nname: dropshelf-cli\ndescription: other\n---\n")
	newer := filepath.Join(home, ".claude", "skills")
	placeCopy(t, newer, old, "v99.0.0", old)
	foreign := filepath.Join(home, ".agents", "skills")
	placeCopy(t, foreign, old, "", nil)
	require.Equal(t, ExitOK, e.run("skills", "upgrade"), e.err.String())
	got, _ := a.copyState(newer)
	require.Equal(t, stateNewer, got)
	got, _ = a.copyState(foreign)
	require.Equal(t, stateNotOurs, got)
}
