// Package compat is how the dropshelf CLI and the server it talks to agree on versions. Both are
// released together from one tag, and the server names its version on every control-plane answer,
// so the CLI learns it from whatever request a command already makes, with no extra round trip.
//
// The rule before 1.0: a CLI a patch apart from the instance is the same release line and says
// nothing; a minor or major apart, it prints one line suggesting dropshelf upgrade; below the minimum
// the server declares, the server refuses it with 426. A build no tag made (dev, a describe of an
// untagged commit) is never refused or nagged.
//
// It uses the standard library only, so the CLI can import it without any of the server.
package compat

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

const (
	// VersionHeader carries the server's version on every control-plane answer.
	VersionHeader = "Dropshelf-Version"
	// MinCLIHeader carries the oldest CLI the server accepts, when it has a minimum.
	MinCLIHeader = "Dropshelf-Min-Cli-Version"
	// UserAgentPrefix is how the CLI names itself and its version in User-Agent.
	UserAgentPrefix = "dropshelf-cli/"
)

// MinCLI is the oldest CLI this server accepts. A release raises it only when its API change breaks
// older CLIs, and says so in its notes; empty accepts every CLI.
var MinCLI = ""

// Version is a version a release tag made: vMAJOR.MINOR.PATCH with an optional pre-release.
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

var released = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$`)

// Parse reads a released version. Anything else (dev, a git describe of an untagged commit, build
// metadata) is not one, and ok is false.
func Parse(s string) (v Version, ok bool) {
	m := released.FindStringSubmatch(s)
	if m == nil || strings.Contains(m[4], "-g") {
		return Version{}, false
	}
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	v.Pre = m[4]
	return v, true
}

// Less is semantic-version precedence: a pre-release comes before its release.
func (v Version) Less(o Version) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}
	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}
	if v.Patch != o.Patch {
		return v.Patch < o.Patch
	}
	switch {
	case v.Pre == o.Pre:
		return false
	case v.Pre == "":
		return false
	case o.Pre == "":
		return true
	}
	return lessPre(v.Pre, o.Pre)
}

// lessPre orders pre-release identifiers: numeric ones numerically and below alphanumeric ones, and a
// shorter list first when one is a prefix of the other.
func lessPre(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if as[i] == bs[i] {
			continue
		}
		an, aerr := strconv.Atoi(as[i])
		bn, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil:
			return an < bn
		case aerr == nil:
			return true
		case berr == nil:
			return false
		}
		return as[i] < bs[i]
	}
	return len(as) < len(bs)
}

// Verdict is how a CLI stands with the instance it talks to.
type Verdict int

const (
	// Unknown: one of the two is not a released version, so nothing is said.
	Unknown Verdict = iota
	// Match: the same release line, at most a patch apart.
	Match
	// Differ: a minor or major apart; dropshelf upgrade brings the CLI to the instance's version.
	Differ
	// TooOld: below the minimum the server declares; it refuses the CLI.
	TooOld
)

// Check is the verdict for a CLI of version cli against a server of version server that declares min
// (empty for none).
func Check(cli, server, min string) Verdict {
	c, ok := Parse(cli)
	if !ok {
		return Unknown
	}
	if m, ok := Parse(min); ok && c.Less(m) {
		return TooOld
	}
	s, ok := Parse(server)
	if !ok {
		return Unknown
	}
	if c.Major == s.Major && c.Minor == s.Minor {
		return Match
	}
	return Differ
}

// Middleware names version on every answer, and min when there is one, and refuses with 426 a
// request from a released CLI older than min, before it reaches anything.
func Middleware(version, min string) func(http.Handler) http.Handler {
	minimum, hasMin := Parse(min)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(VersionHeader, version)
			if hasMin {
				w.Header().Set(MinCLIHeader, min)
				if cli, ok := strings.CutPrefix(r.UserAgent(), UserAgentPrefix); ok {
					if v, ok := Parse(cli); ok && v.Less(minimum) {
						w.Header().Set("Content-Type", "application/problem+json")
						w.WriteHeader(http.StatusUpgradeRequired)
						_ = json.NewEncoder(w).Encode(map[string]any{
							"type": "about:blank", "title": "CLI too old", "status": http.StatusUpgradeRequired,
							"detail": "This instance needs dropshelf " + min + " or newer, and this is " + cli +
								". Run dropshelf upgrade to match the instance.",
							"minimumVersion": min,
						})
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
