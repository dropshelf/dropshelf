package cli

import (
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/dropshelf/dropshelf/internal/client"
	"github.com/dropshelf/dropshelf/internal/compat"
)

// The CLI and the instance's version: every control-plane answer names the server's version, so the
// first answer of a run tells the CLI where it stands, with no request of its own. After the command,
// a minor or major apart prints one line on stderr suggesting dropshelf upgrade; a patch apart, a
// build no tag made, --json and DROPSHELF_NO_VERSION_WARNING say nothing.

// seenVersion is the first version header a run's answers carried.
type seenVersion struct {
	mu                    sync.Mutex
	instance, server, min string
}

// watchVersion is the run's HTTP client, recording the version header of the first answer that
// carries one.
func (a *app) watchVersion(instance string) *http.Client {
	hc := *a.env.HTTP
	base := hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	hc.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		res, err := base.RoundTrip(r)
		if err == nil {
			if v := res.Header.Get(compat.VersionHeader); v != "" {
				a.seen.mu.Lock()
				if a.seen.server == "" {
					a.seen.instance, a.seen.server, a.seen.min = instance, v, res.Header.Get(compat.MinCLIHeader)
				}
				a.seen.mu.Unlock()
			}
		}
		return res, err
	})
	return &hc
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// versionHint prints the one line, when there is one to print. A refusal for being too old has said
// it already, in the server's own words.
func (a *app) versionHint(err error) {
	var p *client.Problem
	if a.json || a.env.Getenv("DROPSHELF_NO_VERSION_WARNING") != "" || (errors.As(err, &p) && p.Status == http.StatusUpgradeRequired) {
		return
	}
	a.seen.mu.Lock()
	instance, server, min := a.seen.instance, a.seen.server, a.seen.min
	a.seen.mu.Unlock()
	if compat.Check(a.env.Version, server, min) == compat.Differ {
		_, _ = fmt.Fprintf(a.env.Stderr, "This CLI is %s and %s runs %s: run dropshelf upgrade to match it.\n", a.env.Version, instance, server)
	}
}
