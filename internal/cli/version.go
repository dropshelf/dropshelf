package cli

import (
	"fmt"
	"regexp"
	"runtime"

	"github.com/dropshelf/dropshelf/internal/client"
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

// released is a version a tag made, as opposed to dev or a describe of an untagged commit.
var released = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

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
		var got *client.Instance
		if got, err = c.Instance(a.ctx); err == nil {
			inst["version"] = got.Version
			text += fmt.Sprintf("%s runs %s\n", instance, got.Version)
			if released.MatchString(a.env.Version) && released.MatchString(got.Version) && a.env.Version != got.Version {
				text += fmt.Sprintf("The CLI is %s and the instance %s: they are released together, and the CLI of the instance's version is the one tested against it.\n",
					a.env.Version, got.Version)
			}
			return a.out(out, text)
		}
	}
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
