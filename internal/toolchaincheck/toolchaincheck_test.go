package toolchaincheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoSources reads the real files. Walking up to the directory that holds go.mod keeps this working
// from "go test ./..." at the root and from an editor running one package, and it is the same file
// the check is about, so a wrong root announces itself as a missing toolchain directive.
func repoSources(t *testing.T) Sources {
	t.Helper()
	root := repoRoot(t)

	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("reading %s: %v", rel, err)
		}
		return string(b)
	}

	workflowDir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		t.Fatalf("reading .github/workflows: %v", err)
	}
	workflows := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yml") && !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		workflows[".github/workflows/"+e.Name()] = read(filepath.Join(".github", "workflows", e.Name()))
	}

	return Sources{GoMod: read("go.mod"), Dockerfile: read("Dockerfile"), Workflows: workflows}
}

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

// TestThisRepositoryAgreesOnOneToolchain is the gate. It fails when the image, CI and the
// vulnerability scan stop building with the same Go toolchain, which is the drift that put 24
// standard-library vulnerabilities in the toolchain every job used while the job meant to notice
// scanned a different one.
func TestThisRepositoryAgreesOnOneToolchain(t *testing.T) {
	result := Check(repoSources(t))
	for _, f := range result.Failures {
		t.Errorf("%s", f)
	}
	// A check that asserted nothing would also report no failures. Four is the floor: the toolchain
	// directive, the Dockerfile's build stage, and the two setup-go steps in ci.yml.
	if result.Passed < 4 {
		t.Errorf("only %d assertions held; the check has gone vacuous", result.Passed)
	}
	if t.Failed() {
		t.Logf("go.mod names go%s", result.Toolchain)
	}
}

// The synthetic sources below are the smallest thing shaped like the real files. Every negative case
// mutates this and must produce a failure naming what it broke, so the gate above is known to bite
// rather than assumed to.
const (
	goodGoMod = "module github.com/dropshelf/dropshelf\n\ngo 1.26.0\n\ntoolchain go1.26.8\n"

	goodDockerfile = "FROM --platform=$BUILDPLATFORM node:26-alpine AS web\n" +
		"FROM --platform=$BUILDPLATFORM golang:1.26.8 AS build\n" +
		"FROM gcr.io/distroless/static:nonroot\n"

	goodWorkflow = `name: ci
jobs:
  go:
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
          cache: true
      - run: make test
`
)

func goodSources() Sources {
	return Sources{
		GoMod:      goodGoMod,
		Dockerfile: goodDockerfile,
		Workflows:  map[string]string{".github/workflows/ci.yml": goodWorkflow},
	}
}

func TestSyntheticSourcesPass(t *testing.T) {
	result := Check(goodSources())
	for _, f := range result.Failures {
		t.Errorf("unexpected failure: %s", f)
	}
	if result.Toolchain != "1.26.8" {
		t.Errorf("toolchain: got %q, want %q", result.Toolchain, "1.26.8")
	}
	if result.Passed != 3 {
		t.Errorf("assertions that held: got %d, want 3", result.Passed)
	}
}

func TestCheckCatchesDrift(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Sources)
		wants   []string // substrings the failure must carry
		wantAll bool     // when true, one failure must carry every substring
		notWant string   // a substring no failure may carry
	}{
		{
			name:   "no toolchain directive, which is where this branch started",
			mutate: func(s *Sources) { s.GoMod = "module m\n\ngo 1.26.0\n" },
			wants:  []string{"no \"toolchain goX.Y.Z\" directive", "language floor"},
		},
		{
			name:   "a directive without a patch cannot be compared with an image tag",
			mutate: func(s *Sources) { s.GoMod = "module m\n\ngo 1.26.0\n\ntoolchain go1.26\n" },
			wants:  []string{"no \"toolchain goX.Y.Z\" directive"},
		},
		{
			name: "two directives, so it is unclear which one setup-go reads",
			mutate: func(s *Sources) {
				s.GoMod = "module m\n\ngo 1.26.0\n\ntoolchain go1.26.8\ntoolchain go1.27.1\n"
			},
			wants: []string{"2 toolchain directives"},
		},
		{
			name: "the Dockerfile is bumped and go.mod is not",
			mutate: func(s *Sources) {
				s.Dockerfile = strings.Replace(s.Dockerfile, "golang:1.26.8", "golang:1.27.1", 1)
			},
			wants:   []string{"golang:1.27.1", "go1.26.8"},
			wantAll: true,
		},
		{
			name: "go.mod is bumped and the Dockerfile is not",
			mutate: func(s *Sources) {
				s.GoMod = strings.Replace(s.GoMod, "toolchain go1.26.8", "toolchain go1.26.9", 1)
			},
			wants:   []string{"golang:1.26.8", "go1.26.9"},
			wantAll: true,
		},
		{
			name: "the image is pinned to a line rather than a patch, which is where the Dockerfile started",
			mutate: func(s *Sources) {
				s.Dockerfile = strings.Replace(s.Dockerfile, "golang:1.26.8", "golang:1.26", 1)
			},
			wants:   []string{"golang:1.26 ", "go1.26.8"},
			wantAll: true,
		},
		{
			name: "a suffixed tag is a different toolchain build and is not accepted quietly",
			mutate: func(s *Sources) {
				s.Dockerfile = strings.Replace(s.Dockerfile, "golang:1.26.8", "golang:1.26.8-alpine", 1)
			},
			wants: []string{"golang:1.26.8-alpine"},
		},
		{
			name:   "the build stage left the Go image entirely",
			mutate: func(s *Sources) { s.Dockerfile = "FROM gcr.io/distroless/static:nonroot\n" },
			wants:  []string{"no FROM stage on the golang image"},
		},
		{
			name: "a workflow names a Go version, which is the arrangement this replaced",
			mutate: func(s *Sources) {
				s.Workflows[".github/workflows/ci.yml"] = strings.Replace(goodWorkflow,
					"go-version-file: go.mod", "go-version: stable", 1)
			},
			wants: []string{"sets go-version", "go-version-file: go.mod"},
		},
		{
			name: "a workflow reads a version file that is not go.mod",
			mutate: func(s *Sources) {
				s.Workflows[".github/workflows/ci.yml"] = strings.Replace(goodWorkflow,
					"go-version-file: go.mod", "go-version-file: .go-version", 1)
			},
			wants: []string{"reads its version from", ".go-version"},
		},
		{
			name: "a workflow sets GOTOOLCHAIN, which makes setup-go ignore the directive",
			mutate: func(s *Sources) {
				s.Workflows[".github/workflows/ci.yml"] = goodWorkflow +
					"    env:\n      GOTOOLCHAIN: local\n"
			},
			wants: []string{"sets GOTOOLCHAIN", "falls back"},
		},
		{
			name: "a step sets GOTOOLCHAIN inline in its script",
			mutate: func(s *Sources) {
				s.Workflows[".github/workflows/ci.yml"] = strings.Replace(goodWorkflow,
					"- run: make test", "- run: GOTOOLCHAIN=local make test", 1)
			},
			wants: []string{"a run script names GOTOOLCHAIN"},
		},
		{
			name: "a script that only mentions the variable in a comment is prose, not drift",
			mutate: func(s *Sources) {
				// This case has to fail for the table's own assertion, so it breaks something else
				// and the check below asserts the comment produced no failure of its own.
				s.Workflows[".github/workflows/ci.yml"] = strings.Replace(goodWorkflow,
					"- run: make test",
					"- run: |\n          # GOTOOLCHAIN is deliberately not set here.\n          make test\n"+
						"      - uses: actions/setup-go@v7\n        with:\n          go-version: stable", 1)
			},
			wants:   []string{"sets go-version"},
			notWant: "run script names GOTOOLCHAIN",
		},
		{
			name: "a workflow installs no toolchain at all",
			mutate: func(s *Sources) {
				s.Workflows[".github/workflows/ci.yml"] = "name: ci\njobs:\n  go:\n    steps:\n      - run: make test\n"
			},
			wants: []string{"no workflow contains an actions/setup-go step"},
		},
		{
			name:   "no workflows were read, so CI is unchecked",
			mutate: func(s *Sources) { s.Workflows = nil },
			wants:  []string{"no workflow files were read"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := goodSources()
			tc.mutate(&s)
			result := Check(s)
			if result.OK() {
				t.Fatalf("the mutation produced no failure, so the check does not cover it")
			}
			all := strings.Join(result.Failures, "\n")
			if tc.notWant != "" && strings.Contains(all, tc.notWant) {
				t.Errorf("a failure mentions %q, which this case must not produce; failures were:\n%s",
					tc.notWant, all)
			}
			if tc.wantAll {
				matched := false
				for _, f := range result.Failures {
					if containsAll(f, tc.wants) {
						matched = true
						break
					}
				}
				if !matched {
					t.Errorf("no single failure names all of %q; failures were:\n%s", tc.wants, all)
				}
				return
			}
			for _, want := range tc.wants {
				if !strings.Contains(all, want) {
					t.Errorf("no failure mentions %q; failures were:\n%s", want, all)
				}
			}
		})
	}
}

func containsAll(s string, subs []string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}
