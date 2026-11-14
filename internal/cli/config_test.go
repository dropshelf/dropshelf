package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dropshelf/dropshelf/internal/cli/clitest"
)

// The CLI's config is shared by every CLI on the machine and every command: a login keeps what it
// does not know, such as a key a newer CLI wrote or the skills a person declined (CLI skills design).

func TestConfigKeepsKeysItDoesNotKnow(t *testing.T) {
	e := newTEnv(t)
	dir := filepath.Join(e.vars["XDG_CONFIG_HOME"], "dropshelf")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"instance":"https://a","future":{"x":1}}`), 0o600))
	s := clitest.New(t)
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	require.NoError(t, err)
	require.Contains(t, string(b), `"future"`)
	require.Contains(t, string(b), s.URL)
}

func TestConfigKeepsSkillDeclinesAcrossLogins(t *testing.T) {
	e := newTEnv(t)
	a := &app{env: e.envFor()}
	c := a.readConfig()
	c.Skills.Declined = []string{"codex"}
	require.NoError(t, a.writeConfig(c))
	s := clitest.New(t)
	e.stdin = "pat-alice\n"
	require.Equal(t, ExitOK, e.run("login", s.URL, "--token"), e.err.String())
	require.Equal(t, []string{"codex"}, a.readConfig().Skills.Declined)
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
