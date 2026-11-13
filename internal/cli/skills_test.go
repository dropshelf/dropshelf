package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The CLI's own skill, dropshelf-cli: where each agent reads it, and what a copy there is (CLI
// skills design).

// skillEnv is a machine with an empty home and nothing on the PATH, running CLI v9.9.9.
func skillEnv(t *testing.T) (*tenv, *app, string) {
	t.Helper()
	e := newTEnv(t)
	home := t.TempDir()
	e.vars["HOME"] = home
	e.programs = map[string]bool{}
	e.version = "v9.9.9"
	return e, &app{env: e.envFor()}, home
}

func ids(as []agent) []string {
	out := []string{}
	for _, x := range as {
		out = append(out, x.ID)
	}
	return out
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	require.NoError(t, os.MkdirAll(p, 0o755))
	return p
}

func TestAgentsAreFoundByFolderOrProgram(t *testing.T) {
	_, a, home := skillEnv(t)
	require.Empty(t, ids(a.foundAgents()))

	for folder, id := range map[string]string{".claude": "claude-code", ".codex": "codex", ".cursor": "cursor", ".config/opencode": "opencode"} {
		_, a, home := skillEnv(t)
		mkdir(t, home, folder)
		require.Equal(t, []string{id}, ids(a.foundAgents()), folder)
	}
	for program, id := range map[string]string{"claude": "claude-code", "codex": "codex", "cursor": "cursor", "cursor-agent": "cursor", "opencode": "opencode"} {
		e, _, _ := skillEnv(t)
		e.programs[program] = true
		a := &app{env: e.envFor()}
		require.Equal(t, []string{id}, ids(a.foundAgents()), program)
	}

	e, _, _ := skillEnv(t)
	e.vars["CLAUDE_CONFIG_DIR"] = mkdir(t, t.TempDir(), "claude-elsewhere")
	e.vars["CODEX_HOME"] = mkdir(t, t.TempDir(), "codex-elsewhere")
	e.vars["XDG_CONFIG_HOME"] = t.TempDir()
	mkdir(t, e.vars["XDG_CONFIG_HOME"], "opencode")
	a = &app{env: e.envFor()}
	require.Equal(t, []string{"claude-code", "codex", "opencode"}, ids(a.foundAgents()))
	_ = home
}

func TestCodexCursorAndOpenCodeShareOneCopy(t *testing.T) {
	e, a, home := skillEnv(t)
	ts := a.skillTargets([]string{"codex", "cursor", "opencode"})
	require.Len(t, ts, 1)
	require.Equal(t, filepath.Join(home, ".agents", "skills"), ts[0].Folder)
	require.Equal(t, []string{"codex", "cursor", "opencode"}, ts[0].Agents)

	ts = a.skillTargets([]string{"claude-code", "codex", "cursor", "opencode"})
	require.Len(t, ts, 2)
	require.Equal(t, filepath.Join(home, ".claude", "skills"), ts[0].Folder)

	e.vars["CLAUDE_CONFIG_DIR"] = filepath.Join(home, "cc")
	a = &app{env: e.envFor()}
	require.Equal(t, filepath.Join(home, "cc", "skills"), a.skillTargets([]string{"claude-code"})[0].Folder)
}

func TestASymlinkedSkillsFolderIsOneCopy(t *testing.T) {
	_, a, home := skillEnv(t)
	mkdir(t, home, ".claude", "skills")
	mkdir(t, home, ".agents")
	require.NoError(t, os.Symlink(filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".agents", "skills")))
	ts := a.skillTargets([]string{"claude-code", "codex", "cursor", "opencode"})
	require.Len(t, ts, 1)
	require.Equal(t, []string{"claude-code", "codex", "cursor", "opencode"}, ts[0].Agents)
}

func TestAWindowsHomeIsUsedWhenThereIsNoHome(t *testing.T) {
	e, _, _ := skillEnv(t)
	profile := t.TempDir()
	delete(e.vars, "HOME")
	e.vars["USERPROFILE"] = profile
	a := &app{env: e.envFor()}
	require.Equal(t, filepath.Join(profile, ".claude", "skills"), a.skillTargets([]string{"claude-code"})[0].Folder)
}

// placeCopy writes a dropshelf-cli copy by hand: its SKILL.md, and a marker naming version and the
// SHA-256 of marked (no marker when version is "").
func placeCopy(t *testing.T, folder string, body []byte, version string, marked []byte) {
	t.Helper()
	dir := mkdir(t, folder, "dropshelf-cli")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), body, 0o644))
	if version != "" {
		sum := sha256.Sum256(marked)
		b, _ := json.Marshal(map[string]string{"version": version, "sha256": hex.EncodeToString(sum[:])})
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".dropshelf.json"), b, 0o644))
	}
}

func TestCopyStates(t *testing.T) {
	_, a, home := skillEnv(t)
	folder := filepath.Join(home, ".claude", "skills")
	state, _ := a.copyState(folder)
	require.Equal(t, stateNone, state)

	require.NoError(t, a.writeCopy(folder))
	state, version := a.copyState(folder)
	require.Equal(t, stateCurrent, state)
	require.Equal(t, "v9.9.9", version)

	old := []byte("---\nname: dropshelf-cli\ndescription: an older one\n---\nold\n")
	for _, c := range []struct {
		name        string
		body        []byte
		version     string
		marked      []byte
		want        skillState
		wantVersion string
	}{
		{"current with a stale marker", skillMD, "v0.1.0", old, stateCurrent, "v0.1.0"},
		{"older", old, "v0.1.0", old, stateOlder, "v0.1.0"},
		{"a development build's copy is older", old, "dev", old, stateOlder, "dev"},
		{"newer", old, "v99.0.0", old, stateNewer, "v99.0.0"},
		{"edited", []byte("mine now"), "v0.1.0", old, stateEdited, "v0.1.0"},
		{"not ours", old, "", nil, stateNotOurs, ""},
	} {
		f := filepath.Join(t.TempDir(), "skills")
		placeCopy(t, f, c.body, c.version, c.marked)
		got, v := a.copyState(f)
		require.Equal(t, c.want, got, c.name)
		require.Equal(t, c.wantVersion, v, c.name)
	}

	f := mkdir(t, t.TempDir(), "skills")
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(f, "dropshelf-cli")))
	got, _ := a.copyState(f)
	require.Equal(t, stateNotOurs, got, "a symlinked dropshelf-cli")
}

func TestWriteCopyNeverWritesThroughASymlink(t *testing.T) {
	_, a, _ := skillEnv(t)
	f := mkdir(t, t.TempDir(), "skills")
	elsewhere := t.TempDir()
	require.NoError(t, os.Symlink(elsewhere, filepath.Join(f, "dropshelf-cli")))
	require.Error(t, a.writeCopy(f))
	entries, err := os.ReadDir(elsewhere)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestSudoWritesNothing(t *testing.T) {
	e, _, _ := skillEnv(t)
	e.root = true
	e.vars["SUDO_UID"] = "501"
	require.True(t, (&app{env: e.envFor()}).sudoed())
	e.root = false
	require.False(t, (&app{env: e.envFor()}).sudoed())
}
