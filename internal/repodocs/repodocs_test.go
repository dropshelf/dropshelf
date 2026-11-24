// Package repodocs checks the contributor files at the root of the repository.
package repodocs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot walks up to the directory that holds go.mod, so the test runs from "go test ./..." at the
// root and from an editor running this package alone.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod in any parent directory")
		}
		dir = parent
	}
}

// CLAUDE.md carries AGENTS.md word for word under its own title, then a section of its own, so an
// agent that reads only one of the two files gets the same instructions. A change to one is copied
// into the other.
func TestClaudeMDCarriesAgentsMD(t *testing.T) {
	root := repoRoot(t)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		return string(b)
	}
	agents, claude := read("AGENTS.md"), read("CLAUDE.md")

	agentsTitle, agentsBody, _ := strings.Cut(agents, "\n")
	claudeTitle, claudeBody, _ := strings.Cut(claude, "\n")
	if agentsTitle != "# AGENTS.md" || claudeTitle != "# CLAUDE.md" {
		t.Fatalf("titles are %q and %q, want # AGENTS.md and # CLAUDE.md", agentsTitle, claudeTitle)
	}
	if !strings.HasPrefix(claudeBody, strings.TrimRight(agentsBody, "\n")+"\n") {
		t.Fatal("CLAUDE.md does not start with the text of AGENTS.md: copy the change from one file into the other")
	}
}
