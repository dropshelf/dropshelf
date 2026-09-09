// Package toolchaincheck asserts that the Go toolchain go.mod names is the toolchain everything in
// this repository actually uses: the image build, every CI job, and the vulnerability scan.
//
// Why this is a check and not a convention. govulncheck reports vulnerabilities in the standard
// library of the toolchain that analysed the code, so the patch version is a security property of
// this repository and not an incidental detail. Before this package existed the three consumers
// named three different toolchains: go.mod's "go 1.26.0" was what actions/setup-go installed for the
// jobs that built and tested the binary, the Dockerfile built the shipped binary on the "golang:1.26"
// line, and the scan job asked for "stable". go1.26.0 carries 24 standard-library vulnerabilities
// reachable from this code, so the jobs certifying the branch ran on a toolchain with all of them,
// the image shipped an unknown patch, and the one job whose purpose was to notice looked at a
// toolchain nothing else used and reported nothing.
//
// The arrangement that replaces it has one source of truth, go.mod's toolchain directive, and this
// package makes the other two derive from it or fail:
//
//   - Every CI job and the scan job resolve it, because actions/setup-go reads go-version-file:
//     go.mod and prefers a toolchain directive over the go directive. So no workflow may name a Go
//     version of its own, and none may set GOTOOLCHAIN, which is the one input that makes setup-go
//     fall back to the go directive.
//   - The Dockerfile's build stage pins that same patch, asserted here by equality, so raising one
//     without the other fails "make test" instead of silently shipping a different toolchain from
//     the one that was scanned.
//
// Nothing here reads the filesystem. Check takes file contents, so its own correctness is checked by
// hermetic tests over deliberate mutations, and the test in this package that reads the real files
// is the gate itself (toolchaincheck_test.go).
package toolchaincheck

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Sources are the files the check compares.
type Sources struct {
	GoMod      string            // go.mod, whole file.
	Dockerfile string            // Dockerfile, whole file.
	Workflows  map[string]string // Path (as it should appear in a message) to whole file.
}

// Result is the verdict. Passed counts the assertions that held, so a run that checked nothing is
// visible in the output rather than reading as success.
type Result struct {
	Toolchain string // The version go.mod names, e.g. "1.26.8"; empty when it names none.
	Passed    int
	Failures  []string
}

// OK reports whether every assertion held.
func (r Result) OK() bool { return len(r.Failures) == 0 }

// toolchainRe is deliberately stricter than the go command's grammar in one way and identical to
// actions/setup-go's own pattern in another.
//
// Identical: setup-go matches /^toolchain go(1\.\d+(?:\.\d+|rc\d+)?)/m against go.mod, so anchoring
// at the start of a line is what makes this check assert the thing setup-go will read rather than
// something adjacent to it.
//
// Stricter: the patch component is required. "toolchain go1.26" is a legal directive meaning
// go1.26.0, and a directive without a patch cannot be compared with a pinned base image tag, which
// is the entire point of the comparison below.
var toolchainRe = regexp.MustCompile(`(?m)^toolchain go(\d+\.\d+\.\d+)\s*$`)

// golangFromRe finds the base image of every build stage that uses the Go image. The tag is
// captured whole, so "golang:1.26" and "golang:1.26.8-alpine" are both reported as themselves and
// fail the equality below rather than being silently accepted.
var golangFromRe = regexp.MustCompile(`(?m)^FROM\s+[^\n]*?\bgolang:(\S+)`)

// Check compares the sources and returns every way they disagree about the Go toolchain.
func Check(s Sources) Result {
	var r Result

	matches := toolchainRe.FindAllStringSubmatch(s.GoMod, -1)
	switch len(matches) {
	case 0:
		r.Failures = append(r.Failures, "go.mod: no \"toolchain goX.Y.Z\" directive; it is the single "+
			"source of truth for the Go toolchain, and without it actions/setup-go installs the go "+
			"directive's version, which is a language floor and not a patched toolchain")
		return r
	case 1:
		r.Toolchain = matches[0][1]
		r.Passed++
	default:
		r.Failures = append(r.Failures, fmt.Sprintf("go.mod: %d toolchain directives; there must be exactly one",
			len(matches)))
		return r
	}

	r.checkDockerfile(s.Dockerfile)
	r.checkWorkflows(s.Workflows)
	return r
}

// checkDockerfile asserts that every stage built on the Go image is built on this exact toolchain.
func (r *Result) checkDockerfile(dockerfile string) {
	froms := golangFromRe.FindAllStringSubmatch(dockerfile, -1)
	if len(froms) == 0 {
		r.Failures = append(r.Failures, "Dockerfile: no FROM stage on the golang image; if the build "+
			"stage moved to another base, this check no longer compares anything and has to be rewritten "+
			"rather than left passing")
		return
	}
	for _, from := range froms {
		if tag := from[1]; tag != r.Toolchain {
			r.Failures = append(r.Failures, fmt.Sprintf("Dockerfile: builds on golang:%s but go.mod's "+
				"toolchain directive is go%s; the shipped binary and the toolchain CI scans must be the "+
				"same one, so change both or neither", tag, r.Toolchain))
			continue
		}
		r.Passed++
	}
}

// checkWorkflows asserts that no workflow names a Go version or disables setup-go's preference for
// the toolchain directive, and that at least one setup-go step exists to be checked.
func (r *Result) checkWorkflows(workflows map[string]string) {
	if len(workflows) == 0 {
		r.Failures = append(r.Failures, "no workflow files were read; this check would then be asserting "+
			"nothing about CI")
		return
	}

	setupGoSteps := 0
	for _, path := range sortedKeys(workflows) {
		var doc any
		if err := yaml.Unmarshal([]byte(workflows[path]), &doc); err != nil {
			r.Failures = append(r.Failures, fmt.Sprintf("%s: not parsable as YAML: %v", path, err))
			continue
		}

		// The YAML is parsed rather than searched as text on purpose: a comment in a workflow that
		// explains GOTOOLCHAIN or names a Go version is prose, and a check that failed on it would
		// be punishing the explanation of the rule it enforces.
		walk(doc, func(m map[string]any) {
			if _, ok := m["GOTOOLCHAIN"]; ok {
				r.Failures = append(r.Failures, fmt.Sprintf("%s: sets GOTOOLCHAIN; actions/setup-go "+
					"falls back to go.mod's go directive when GOTOOLCHAIN is local, and any value here is a "+
					"second place naming a toolchain", path))
			}
			// The same variable set inline in a step's script, which is the other way a job can end
			// up on a toolchain nobody chose. Comment-only lines are skipped so that explaining the
			// rule in a script is not a way to break it.
			if script, ok := m["run"].(string); ok && mentionsGOTOOLCHAIN(script) {
				r.Failures = append(r.Failures, fmt.Sprintf("%s: a run script names GOTOOLCHAIN; the "+
					"toolchain comes from go.mod, and a step that overrides it runs on one nothing else "+
					"uses", path))
			}

			uses, _ := m["uses"].(string)
			if !strings.HasPrefix(uses, "actions/setup-go@") {
				return
			}
			setupGoSteps++
			with, _ := m["with"].(map[string]any)
			if _, ok := with["go-version"]; ok {
				r.Failures = append(r.Failures, fmt.Sprintf("%s: a setup-go step sets go-version; the "+
					"Go version must come from go.mod, so the only permitted input is "+
					"go-version-file: go.mod", path))
				return
			}
			if file, _ := with["go-version-file"].(string); file != "go.mod" {
				r.Failures = append(r.Failures, fmt.Sprintf("%s: a setup-go step reads its version from "+
					"%q, not go.mod", path, file))
				return
			}
			r.Passed++
		})
	}

	if setupGoSteps == 0 {
		r.Failures = append(r.Failures, "no workflow contains an actions/setup-go step; the jobs that "+
			"build and scan this module have to install the toolchain go.mod names, and a workflow that "+
			"installs none is using whatever the runner image happens to carry")
	}
}

// mentionsGOTOOLCHAIN reports whether a step's script names the variable, ignoring lines that are
// only a shell comment.
func mentionsGOTOOLCHAIN(script string) bool {
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.Contains(trimmed, "GOTOOLCHAIN") {
			return true
		}
	}
	return false
}

// walk calls fn for every mapping in a parsed YAML document, at any depth.
func walk(node any, fn func(map[string]any)) {
	switch n := node.(type) {
	case map[string]any:
		fn(n)
		for _, key := range sortedKeys(n) {
			walk(n[key], fn)
		}
	case []any:
		for _, item := range n {
			walk(item, fn)
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
