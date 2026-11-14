package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dropshelf/dropshelf/internal/client"
)

// Pending resolves (design 2026-11-14 sections 1.4 and 1.5): push --resolve on a draft records the
// comment numbers in the folder, and they ride with every version the folder pushes after it, so the
// fix resolves them whenever one of those versions goes live, however it is published. Any command
// that reads the drop in the folder catches up.

// pendingFile holds the folder's pending resolves, in its link folder.
const pendingFile = "resolves.json"

// A pendingResolve is comment numbers waiting for a version that carries their fix to go live:
// Deploys are the versions pushed from the folder since the numbers were given, Note what the
// resolving push said, which the "Fixed in" reply repeats.
type pendingResolve struct {
	Numbers []int    `json:"numbers"`
	Deploys []string `json:"deploys"`
	Note    string   `json:"note,omitempty"`
}

// readPending is the folder's pending resolves; none when the file is missing.
func readPending(dir string) ([]pendingResolve, error) {
	b, err := os.ReadFile(filepath.Join(dir, linkDir, pendingFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p []pendingResolve
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	return p, nil
}

// writePending saves the folder's pending resolves, and removes the file when none are left.
func writePending(dir string, p []pendingResolve) error {
	path := filepath.Join(dir, linkDir, pendingFile)
	if len(p) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// pending reads the folder's pending resolves; a file that cannot be read is ignored, with a note,
// and never fails the command.
func (a *app) pending() []pendingResolve {
	p, err := readPending(a.env.Dir)
	if err != nil {
		a.note("The pending resolves in %s could not be read and were ignored: %v", filepath.Join(linkDir, pendingFile), err)
		return nil
	}
	return p
}

// addPending records numbers a draft deploy will resolve when it, or a later version from the
// folder, goes live.
func (a *app) addPending(numbers []int, deploy, note string) error {
	p := append(a.pending(), pendingResolve{Numbers: numbers, Deploys: []string{deploy}, Note: note})
	return writePending(a.env.Dir, p)
}

// carryPending adds a version the folder just pushed to every pending record: it holds everything
// the folder held, the fixes included.
func (a *app) carryPending(deploy string) error {
	p := a.pending()
	if len(p) == 0 {
		return nil
	}
	for i := range p {
		if !contains(p[i].Deploys, deploy) {
			p[i].Deploys = append(p[i].Deploys, deploy)
		}
	}
	return writePending(a.env.Dir, p)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// catchUp closes the pending resolves of the folder linked to slug whose fix has gone live: each
// number still open gets the "Fixed in" reply and is resolved, numbers resolved meanwhile are dropped
// quietly, and the rest stay. versions may be nil, to read them. It answers what it closed, what it
// could not close and why, and the numbers still pending.
func (a *app) catchUp(c *client.Client, slug string, versions []client.Version) (closed []int, failed map[int]string, waiting []int) {
	failed = map[int]string{}
	l, _, err := ReadLink(a.env.Dir)
	if err != nil || l == nil || l.Slug != slug {
		return nil, failed, nil
	}
	p := a.pending()
	if len(p) == 0 {
		return nil, failed, nil
	}
	if versions == nil {
		if versions, err = c.Versions(a.ctx, slug); err != nil {
			return nil, failed, nil
		}
	}
	wentLive := map[string]int{} // deploy id -> version number, for every version that was ever live
	for _, v := range versions {
		if v.Status == "live" || v.Status == "superseded" {
			wentLive[v.ID] = v.Version
		}
	}
	open := map[int]bool{}
	list, err := c.Comments(a.ctx, slug, false)
	if err != nil {
		return nil, failed, nil
	}
	for _, x := range list {
		if x.Number != nil {
			open[*x.Number] = true
		}
	}
	var keep []pendingResolve
	for _, r := range p {
		var still []int
		for _, n := range r.Numbers {
			if open[n] {
				still = append(still, n)
			}
		}
		if len(still) == 0 {
			continue
		}
		version := 0
		for _, d := range r.Deploys {
			version = max(version, wentLive[d])
		}
		if version == 0 {
			r.Numbers = still
			keep = append(keep, r)
			waiting = append(waiting, still...)
			continue
		}
		done, bad := a.closeComments(c, slug, still, version, r.Note)
		closed = append(closed, done...)
		if len(bad) > 0 {
			var retry []int
			for n, why := range bad {
				failed[n] = why
				retry = append(retry, n)
			}
			r.Numbers = retry
			keep = append(keep, r)
		}
		if len(done) > 0 {
			a.note("Resolved %s on %s: the fix is live in v%d.", numberList(done), slug, version)
		}
	}
	for n, why := range failed {
		a.note("#%d could not be resolved (%s); dropshelf comments resolve %d does it.", n, why, n)
	}
	if err := writePending(a.env.Dir, keep); err != nil {
		a.note("The pending resolves could not be saved: %v", err)
	}
	return closed, failed, waiting
}

// waitingLine is the pending numbers as status says them.
func waitingLine(waiting []int) string {
	if len(waiting) == 0 {
		return ""
	}
	return commaList(waiting) + " will be resolved when this folder's next version goes live."
}

// nudge is the line push and status end with when the drop has open change requests.
func nudge(slug string, open int) string {
	switch open {
	case 0:
		return ""
	case 1:
		return "1 open change request on " + slug + ": dropshelf comments shows it."
	}
	return strconv.Itoa(open) + " open change requests on " + slug + ": dropshelf comments shows them."
}

// openRequests is the drop's count of open change requests, -1 when it cannot be read.
func openRequests(c *client.Client, a *app, slug string) int {
	d, err := c.Drop(a.ctx, slug)
	if err != nil {
		return -1
	}
	return d.Social.OpenChangeRequests
}

// unresolvedList is failed as the JSON output lists it.
func unresolvedList(failed map[int]string) []map[string]any {
	out := []map[string]any{}
	for n, why := range failed {
		out = append(out, map[string]any{"number": n, "reason": why})
	}
	return out
}

// drafted is the line a draft push with --resolve adds.
func drafted(numbers []int, version int) string {
	return fmt.Sprintf("%s will be resolved when v%d goes live.", commaList(numbers), version)
}

// commaList is #4, #5, #6: the comment numbers in the design's fixed copy for what waits.
func commaList(ns []int) string {
	sorted := append([]int(nil), ns...)
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, n := range sorted {
		parts[i] = "#" + strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

// checkOpen refuses numbers that are not open change requests on the drop.
func (a *app) checkOpen(c *client.Client, slug string, numbers []int) error {
	_, err := a.checkChangeRequests(c, slug, numbers, true)
	return err
}

// closeComments answers each change request "Fixed in vN: note" and resolves it, and answers which
// it closed and why each other one is still open.
func (a *app) closeComments(c *client.Client, slug string, numbers []int, version int, note string) (closed []int, failed map[int]string) {
	reply := fmt.Sprintf("Fixed in v%d.", version)
	if note = strings.TrimSpace(note); note != "" {
		reply = fmt.Sprintf("Fixed in v%d: %s", version, note)
	}
	failed = map[int]string{}
	for _, n := range numbers {
		ref := client.CommentRef(n)
		if _, err := c.Reply(a.ctx, slug, ref, reply); err != nil {
			failed[n] = err.Error()
			continue
		}
		if _, err := c.Resolve(a.ctx, slug, ref, false); err != nil {
			failed[n] = err.Error()
			continue
		}
		closed = append(closed, n)
	}
	return closed, failed
}

// withNudge adds the drop's open change requests to a command's JSON output.
func (a *app) withNudge(c *client.Client, slug string, out map[string]any) map[string]any {
	if n := openRequests(c, a, slug); n >= 0 {
		out["openChangeRequests"] = n
	}
	out["slug"] = slug
	return out
}

// nudgeLine is the nudge for output withNudge filled, after a newline, or "".
func (a *app) nudgeLine(out map[string]any) string {
	n, _ := out["openChangeRequests"].(int)
	slug, _ := out["slug"].(string)
	if line := nudge(slug, n); line != "" {
		return "\n" + line
	}
	return ""
}
