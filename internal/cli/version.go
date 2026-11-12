package cli

import (
	"fmt"
	"runtime"

	"github.com/dropshelf/dropshelf/internal/compat"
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
	default:
		text += fmt.Sprintf("%s runs %s\n", instance, server)
	}
	return a.out(out, text)
}

var verdictName = map[compat.Verdict]string{compat.Unknown: "unknown", compat.Match: "match", compat.Differ: "differ", compat.TooOld: "too-old"}
