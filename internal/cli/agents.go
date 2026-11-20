package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dropshelf/dropshelf/internal/compat"
)

// An agent is a coding agent the CLI can install its skill for: how it is found on this machine, and
// the skills folder it reads at user level, from each agent's own documentation (CLI skills design).
type agent struct {
	ID, Name string
	found    func(a *app) bool
	folder   func(a *app) string
}

// agents are the four, in the order they are listed and asked about. Codex, Cursor and OpenCode all
// read ~/.agents/skills, so one copy serves the three; Claude Code reads only its own folder.
var agents = []agent{
	{ID: "claude-code", Name: "Claude Code",
		found: func(a *app) bool {
			return a.isDir(a.claudeDir()) || a.onPath("claude")
		},
		folder: func(a *app) string { return filepath.Join(a.claudeDir(), "skills") }},
	{ID: "codex", Name: "Codex",
		found: func(a *app) bool {
			return a.isDir(a.env.Getenv("CODEX_HOME")) || a.isDir(filepath.Join(a.home(), ".codex")) || a.onPath("codex")
		},
		folder: func(a *app) string { return a.sharedSkills() }},
	{ID: "cursor", Name: "Cursor",
		found: func(a *app) bool {
			return a.isDir(filepath.Join(a.home(), ".cursor")) || a.onPath("cursor") || a.onPath("cursor-agent")
		},
		folder: func(a *app) string { return a.sharedSkills() }},
	{ID: "opencode", Name: "OpenCode",
		found: func(a *app) bool {
			if x := a.env.Getenv("XDG_CONFIG_HOME"); x != "" && a.isDir(filepath.Join(x, "opencode")) {
				return true
			}
			return a.isDir(filepath.Join(a.home(), ".config", "opencode")) || a.onPath("opencode")
		},
		folder: func(a *app) string { return a.sharedSkills() }},
}

func agentByID(id string) (agent, bool) {
	for _, x := range agents {
		if x.ID == id {
			return x, true
		}
	}
	return agent{}, false
}

// home is the person's home directory: HOME, then USERPROFILE (Windows), then the system's answer.
func (a *app) home() string {
	if h := a.env.Getenv("HOME"); h != "" {
		return h
	}
	if h := a.env.Getenv("USERPROFILE"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

func (a *app) claudeDir() string {
	if d := a.env.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return filepath.Join(a.home(), ".claude")
}

func (a *app) sharedSkills() string { return filepath.Join(a.home(), ".agents", "skills") }

func (a *app) isDir(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func (a *app) onPath(name string) bool {
	look := a.env.LookPath
	if look == nil {
		look = exec.LookPath
	}
	_, err := look(name)
	return err == nil
}

// foundAgents are the agents on this machine, in table order.
func (a *app) foundAgents() []agent {
	var out []agent
	for _, x := range agents {
		if x.found(a) {
			out = append(out, x)
		}
	}
	return out
}

// A target is one skills folder and the agents that read the copy there.
type target struct {
	Folder string
	Agents []string
}

// skillTargets are the folders the agents with these ids read, each once: folders are compared after
// resolving symlinks, so ~/.agents/skills linked to ~/.claude/skills is one folder, one copy.
func (a *app) skillTargets(ids []string) []target {
	var out []target
	index := map[string]int{}
	for _, x := range agents {
		want := false
		for _, id := range ids {
			want = want || id == x.ID
		}
		if !want {
			continue
		}
		folder := x.folder(a)
		key := resolved(folder)
		if i, ok := index[key]; ok {
			out[i].Agents = append(out[i].Agents, x.ID)
			continue
		}
		index[key] = len(out)
		out = append(out, target{Folder: folder, Agents: []string{x.ID}})
	}
	return out
}

// resolved is p with symlinks resolved as far as p exists: its deepest existing ancestor resolved,
// and the rest joined on.
func resolved(p string) string {
	rest := ""
	for cur := filepath.Clean(p); ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p)
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// skillState is what a dropshelf-cli folder holds, from this CLI's point of view.
type skillState string

const (
	stateNone    skillState = "none"     // no copy
	stateCurrent skillState = "current"  // this CLI's skill, byte for byte
	stateOlder   skillState = "older"    // written by an older CLI, unchanged since
	stateNewer   skillState = "newer"    // written by a newer CLI, unchanged since: never replaced without --force
	stateEdited  skillState = "edited"   // changed since a CLI wrote it
	stateNotOurs skillState = "not ours" // no marker, or a symlink: never written through
)

// marker is .dropshelf.json, beside the SKILL.md a CLI wrote: its version and the SHA-256 of what it
// wrote, which is how a copy is known as the CLI's, its version, and whether it was edited since.
type marker struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	// Files is the SHA-256 of each reference the CLI wrote beside SKILL.md, by its path in the
	// skill's folder. A copy from a CLI that wrote none has none.
	Files map[string]string `json:"files,omitempty"`
}

const markerFile = ".dropshelf.json"

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// copyState is the state of <folder>/dropshelf-cli and the version its marker names.
func (a *app) copyState(folder string) (skillState, string) {
	dir := filepath.Join(folder, skillName)
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return stateNone, ""
	}
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return stateNotOurs, ""
	}
	body, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if errors.Is(err, os.ErrNotExist) {
		// A folder with anything in it but the CLI's own files is someone else's.
		entries, _ := os.ReadDir(dir)
		for _, en := range entries {
			if en.Name() != markerFile && en.Name() != refsDir && !strings.HasPrefix(en.Name(), ".SKILL.md.") && !strings.HasPrefix(en.Name(), "."+markerFile+".") {
				return stateNotOurs, ""
			}
		}
		return stateNone, ""
	}
	var m marker
	if b, merr := os.ReadFile(filepath.Join(dir, markerFile)); merr == nil {
		_ = json.Unmarshal(b, &m)
	}
	// A references folder that is a symlink, or no folder, is someone's own: the CLI neither reads
	// nor writes nor deletes through it.
	if !ownFolder(filepath.Join(dir, refsDir)) {
		return stateNotOurs, ""
	}
	// The references on disk, read once: absent for one that is not there.
	refs := map[string][]byte{}
	refsCurrent := true
	for _, r := range skillRefs {
		b, rerr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(r.Path)))
		if rerr == nil {
			refs[r.Path] = b
		}
		refsCurrent = refsCurrent && rerr == nil && bytes.Equal(b, r.Body)
	}
	ours := err == nil && bytes.Equal(body, skillMD)
	switch {
	case ours && refsCurrent:
		// Current whatever the marker says, so a write cut short before the marker is not "edited".
		return stateCurrent, m.Version
	case m.SHA256 == "" && ours:
		// This CLI's SKILL.md with no marker: a first write cut short, or dropshelf skills show sent
		// to a file. It is the CLI's own text, so an install or an upgrade completes it.
		return stateOlder, m.Version
	case m.SHA256 == "":
		return stateNotOurs, ""
	case err != nil || (sha(body) != m.SHA256 && !ours):
		return stateEdited, m.Version
	}
	// A reference the marker names is as the CLI that wrote the marker left it, or a person changed
	// it or took it away. The marker is written last, so a missing one is not a write cut short.
	for path, want := range m.Files {
		b, ok := refs[path]
		if refBody(path) == nil {
			continue // a newer CLI's reference, which this one does not read
		}
		if (!ok || sha(b) != want) && !bytes.Equal(b, refBody(path)) {
			return stateEdited, m.Version
		}
	}
	// The version decides the rest, before anything else is read into it: a newer CLI's copy stays,
	// even one whose SKILL.md is the same as this CLI's and whose reference is not.
	theirs, ok1 := compat.Parse(m.Version)
	mine, ok2 := compat.Parse(a.env.Version)
	switch {
	case ok1 && ok2 && mine.Less(theirs):
		return stateNewer, m.Version
	case ok1 && !ok2:
		// A development build does not judge a released CLI's copy older: it leaves it, as a newer one.
		return stateNewer, m.Version
	}
	return stateOlder, m.Version
}

// refsDir is the folder of the skill's references, inside the skill's own.
const refsDir = "references"

// ownFolder reports whether path is a plain folder or not there at all: something the CLI may make
// and write into. A symlink or a file is not.
func ownFolder(path string) bool {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	return err == nil && fi.Mode()&os.ModeSymlink == 0 && fi.IsDir()
}

// writeCopy writes this CLI's skill into <folder>/dropshelf-cli: SKILL.md, its references, then the
// marker, each to a dot-named temporary file beside it and renamed into place. It never writes through a
// symlinked dropshelf-cli.
func (a *app) writeCopy(folder string) error {
	dir := filepath.Join(folder, skillName)
	if fi, err := os.Lstat(dir); err == nil && (fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir()) {
		return fmt.Errorf("%s is not a folder this CLI made; nothing was written", dir)
	}
	// Checked before anything is written, so a refusal leaves the folder as it was.
	if !ownFolder(filepath.Join(dir, refsDir)) {
		return fmt.Errorf("%s is not a folder this CLI made; nothing was written", filepath.Join(dir, refsDir))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	mark := marker{Version: a.env.Version, SHA256: sha(skillMD), Files: map[string]string{}}
	type file struct {
		name string
		body []byte
	}
	files := []file{{"SKILL.md", skillMD}}
	for _, r := range skillRefs {
		files = append(files, file{filepath.FromSlash(r.Path), r.Body})
		mark.Files[r.Path] = sha(r.Body)
	}
	b, _ := json.MarshalIndent(mark, "", "  ")
	// The marker last: a write cut short leaves the older marker, and the next upgrade finishes.
	files = append(files, file{markerFile, append(b, '\n')})
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if sub := filepath.Dir(path); sub != dir {
			if err := os.MkdirAll(sub, 0o755); err != nil {
				return err
			}
		}
		if err := writeAtomically(path, f.body); err != nil {
			return err
		}
	}
	return nil
}

// refBody is this CLI's reference at path in the skill's folder, or nil.
func refBody(path string) []byte {
	for _, r := range skillRefs {
		if r.Path == path {
			return r.Body
		}
	}
	return nil
}

func writeAtomically(path string, body []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, werr := f.Write(body)
	cerr := f.Close()
	if werr == nil && cerr == nil {
		werr = os.Chmod(f.Name(), 0o644)
	}
	if werr == nil && cerr == nil {
		werr = os.Rename(f.Name(), path)
	}
	if werr != nil || cerr != nil {
		_ = os.Remove(f.Name())
		return errors.Join(werr, cerr)
	}
	return nil
}

// removeCopy removes the CLI's own copy from <folder>/dropshelf-cli: its files, then the folders
// if nothing else is left in them. Anything a person put there stays.
func (a *app) removeCopy(folder string) error {
	if st, _ := a.copyState(folder); st == stateNone || st == stateNotOurs {
		return nil
	}
	dir := filepath.Join(folder, skillName)
	// Its references are the ones this CLI knows and the ones the copy's marker names, which a
	// newer CLI may have written: each a plain file directly in the references folder.
	refs := map[string]bool{}
	for _, r := range skillRefs {
		refs[r.Path] = true
	}
	var m marker
	if b, err := os.ReadFile(filepath.Join(dir, markerFile)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	for path := range m.Files {
		if name, ok := strings.CutPrefix(path, refsDir+"/"); ok && name != "" && name == filepath.Base(name) && !strings.HasPrefix(name, ".") {
			refs[path] = true
		}
	}
	files := []string{"SKILL.md"}
	if ownFolder(filepath.Join(dir, refsDir)) {
		for path := range refs {
			files = append(files, filepath.FromSlash(path))
		}
	}
	for _, f := range append(files, markerFile) {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if ownFolder(filepath.Join(dir, refsDir)) {
		_ = os.Remove(filepath.Join(dir, refsDir)) // only when empty
	}
	_ = os.Remove(dir) // only when empty
	return nil
}

// readersOf are the agents that read the copy in folder: those it was chosen for, and every agent
// found on this machine whose skills folder is the same folder. Removing or writing the copy is
// removing or writing it for all of them.
func (a *app) readersOf(folder string, chosen []string) []string {
	key := resolved(folder)
	var out []string
	for _, x := range agents {
		if slices.Contains(chosen, x.ID) || (resolved(x.folder(a)) == key && x.found(a)) {
			out = append(out, x.ID)
		}
	}
	return out
}

// sudoed says the CLI runs as root on someone else's behalf (sudo, or root in a home another user
// owns), when a skill it wrote would be root's in that person's home, beyond their reach.
func (a *app) sudoed() bool {
	euid := os.Geteuid
	if a.env.Euid != nil {
		euid = a.env.Euid
	}
	if euid() != 0 {
		return false
	}
	return a.env.Getenv("SUDO_UID") != "" || homeOwnedByOther(a.home())
}
