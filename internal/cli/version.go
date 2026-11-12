package cli

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/dropshelf/dropshelf/internal/compat"
	"github.com/dropshelf/dropshelf/internal/release"
)

// dropshelf version: this build's version, and the instance's. The two are released together from one
// tag, so a CLI of the instance's own version is the one tested against it.

func init() {
	commands["version"] = command{(*app).version, "the CLI's version and the instance's: version (--version prints the CLI's alone)"}
}

// versionLine is this build: version, commit and platform.
func (a *app) versionLine() string {
	return fmt.Sprintf("dropshelf %s (%s) %s/%s", a.env.Version, a.env.Commit, runtime.GOOS, runtime.GOARCH)
}

func (a *app) version(args []string) error {
	fs := a.flags("version")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	out := map[string]any{"cli": map[string]any{"version": a.env.Version, "commit": a.env.Commit, "os": runtime.GOOS, "arch": runtime.GOARCH}}
	text := a.versionLine() + "\n"
	instance, err := a.instanceURL()
	if err != nil {
		text += "No instance to compare with: dropshelf login <instance> names one.\n"
		return a.out(out, text)
	}
	inst := map[string]any{"url": instance}
	out["instance"] = inst
	c, _, err := a.client()
	if err == nil {
		_, err = c.Instance(a.ctx)
	}
	// The version header arrives on every answer, a refusal included, so the verdict stands even
	// when the instance turned the CLI away for being too old.
	a.seen.mu.Lock()
	server, min := a.seen.server, a.seen.min
	a.seen.mu.Unlock()
	if server == "" {
		// The CLI's own version is known whatever the instance says, so this is not a failure.
		if exitFor(err) == ExitSignIn {
			inst["error"] = "not signed in"
			text += fmt.Sprintf("Its version is unknown: not signed in to %s.\n", instance)
		} else {
			inst["error"] = a.describe(err)
			text += fmt.Sprintf("Could not read %s's version: %s\n", instance, a.describe(err))
		}
		return a.out(out, text)
	}
	inst["version"] = server
	if min != "" {
		inst["minimumCli"] = min
	}
	verdict := compat.Check(a.env.Version, server, min)
	out["verdict"] = verdictName[verdict]
	switch verdict {
	case compat.TooOld:
		text += fmt.Sprintf("%s runs %s and needs dropshelf %s or newer: run dropshelf upgrade.\n", instance, server, min)
	case compat.Differ:
		text += fmt.Sprintf("%s runs %s\nThe CLI is %s and the instance %s: run dropshelf upgrade to match it.\n", instance, server, a.env.Version, server)
	case compat.Match:
		text += fmt.Sprintf("%s runs %s\nThe CLI matches the instance.\n", instance, server)
		if next := a.newerPatch(server); next != "" {
			out["available"] = next
			sv, _ := compat.Parse(server)
			text += fmt.Sprintf("dropshelf %s is available in the instance's v%d.%d line: dropshelf upgrade installs it.\n", next, sv.Major, sv.Minor)
		}
	default:
		text += fmt.Sprintf("%s runs %s\n", instance, server)
	}
	return a.out(out, text)
}

// newerPatch is the newest release in server's line when it is newer than this CLI, or "". It is a
// courtesy: with no trusted key, no network or no answer within a few seconds, it says nothing.
func (a *app) newerPatch(server string) string {
	cur, ok := compat.Parse(a.env.Version)
	sv, ok2 := compat.Parse(server)
	if !ok || !ok2 || len(release.TrustedKeys) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	defer cancel()
	index, err := a.releaseIndexCtx(ctx, a.downloadBase())
	if err != nil {
		return ""
	}
	next := newestInLine(index, sv)
	if nv, ok := compat.Parse(next); ok && cur.Less(nv) {
		return next
	}
	return ""
}

var verdictName = map[compat.Verdict]string{compat.Unknown: "unknown", compat.Match: "match", compat.Differ: "differ", compat.TooOld: "too-old"}
