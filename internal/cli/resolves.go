package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	// Slug is the drop the numbers are on: a folder linked elsewhere later leaves them alone.
	Slug    string   `json:"slug"`
	Numbers []int    `json:"numbers"`
	Deploys []string `json:"deploys"`
	Note    string   `json:"note,omitempty"`
	// Replied are numbers already answered whose resolve failed: a retry only resolves them.
	Replied []int `json:"replied,omitempty"`
}

// A resolveGroup is change requests a push or publish names with --resolve and the answer they
// share (design 2026-11-20 part 1): "" for the version's own note.
type resolveGroup struct {
	Numbers []int
	Answer  string
}

// answerRoom is what "Fixed in v<number>: " may take of a reply, so an answer is checked against the
// instance's comment limit before anything is sent.
const answerRoom = 24

// parseResolves reads the --resolve values of one command. A value is numbers, 4 or 4,5,6, or
// numbers and an answer for them, 4=The title is twice as large: the first = ends the numbers. A
// number named with and without an answer takes the answer; two different answers for one number
// are refused. The groups come back in the order the numbers were first named, one per answer.
func parseResolves(values []string) ([]resolveGroup, error) {
	answers := map[int]string{}
	var order []int
	for _, v := range values {
		list, answer, has := strings.Cut(v, "=")
		numbers, err := parseNumbers(list)
		if err != nil {
			return nil, err
		}
		answer = strings.TrimSpace(answer)
		switch {
		case has && answer == "":
			return nil, usage("--resolve %s= has no answer after the =: give one, or name the number alone", strings.TrimSpace(list))
		case strings.ContainsAny(answer, "\r\n"):
			return nil, usage("an answer is one line: --resolve %s= has a line break in it", strings.TrimSpace(list))
		}
		for _, n := range numbers {
			was, seen := answers[n]
			switch {
			case !seen:
				order = append(order, n)
				answers[n] = answer
			case was != "" && answer != "" && was != answer:
				return nil, usage("#%d is given two answers; give it one", n)
			case answer != "":
				answers[n] = answer
			}
		}
	}
	var groups []resolveGroup
	at := map[string]int{}
	for _, n := range order {
		i, ok := at[answers[n]]
		if !ok {
			i = len(groups)
			at[answers[n]] = i
			groups = append(groups, resolveGroup{Answer: answers[n]})
		}
		groups[i].Numbers = append(groups[i].Numbers, n)
	}
	return groups, nil
}

// numbersOf is every number the groups name, in the order they were named.
func numbersOf(groups []resolveGroup) []int {
	var out []int
	for _, g := range groups {
		out = append(out, g.Numbers...)
	}
	return out
}

// checkAnswers refuses an answer the instance would not take as a reply, before anything is sent.
func (a *app) checkAnswers(c *client.Client, groups []resolveGroup) error {
	limit := 0
	for _, g := range groups {
		if g.Answer == "" {
			continue
		}
		if limit == 0 {
			inst, err := c.Instance(a.ctx)
			if err != nil {
				return err
			}
			if limit = inst.Social.MaxCommentBytes - answerRoom; limit <= 0 {
				return nil // the instance names no limit the CLI can check against
			}
		}
		if len(g.Answer) > limit {
			return usage("the answer for %s is too long: %d bytes, and a reply holds at most %d", numberList(g.Numbers), len(g.Answer), limit)
		}
	}
	return nil
}

// noteFor is the note a group's pending record carries: its answer, or the push's note.
func (g resolveGroup) noteFor(note string) string {
	if g.Answer != "" {
		return g.Answer
	}
	return note
}

// addPendingGroups records each group against deploy: one record per answer, in the file's one
// shape, so an older CLI working in the folder keeps every answer.
func (a *app) addPendingGroups(slug string, groups []resolveGroup, deploy, note string) error {
	for _, g := range groups {
		if err := a.addPending(slug, g.Numbers, deploy, g.noteFor(note)); err != nil {
			return err
		}
	}
	return nil
}

// releasePending takes numbers out of the folder's pending resolves for slug, so that what named
// them last answers them. A number already answered whose resolve failed stays: its record retries
// the resolve without a second reply.
func (a *app) releasePending(slug string, numbers []int) {
	l, _, err := ReadLink(a.env.Dir)
	if err != nil || l == nil || l.Slug != slug || len(numbers) == 0 {
		return
	}
	p := a.pending()
	if len(p) == 0 {
		return
	}
	var keep []pendingResolve
	changed := false
	for _, r := range p {
		if r.Slug != slug {
			keep = append(keep, r)
			continue
		}
		var rest []int
		for _, n := range r.Numbers {
			if slices.Contains(numbers, n) && !slices.Contains(r.Replied, n) {
				changed = true
				continue
			}
			rest = append(rest, n)
		}
		if len(rest) > 0 {
			r.Numbers = rest
			keep = append(keep, r)
		}
	}
	if changed {
		if err := writePending(a.env.Dir, keep); err != nil {
			a.note("The pending resolves could not be saved: %v", err)
		}
	}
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

// addPending records numbers a deploy of slug will resolve when it, or a later version from the
// folder, goes live. A number is pending once, so it is answered once. A push that names a pending
// number again with a note takes the number over: it keeps the versions that already held its fix
// and is answered with the later note. Named again without a note, it stays as it was. Numbers are
// never merged into one record across sources, so no number rides with a version that came before
// its own fix: each record that gives numbers up gets a successor of its own, and numbers new to
// the folder get a record that starts at this deploy.
func (a *app) addPending(slug string, numbers []int, deploy, note string) error {
	p := a.pending()
	named := map[int]bool{}
	for _, n := range numbers {
		named[n] = true
	}
	takeOver := strings.TrimSpace(note) != ""
	pendingNow := map[int]bool{}
	var keep, taken []pendingResolve
	for _, r := range p {
		if r.Slug != slug {
			keep = append(keep, r)
			continue
		}
		succ := pendingResolve{Slug: slug, Deploys: append([]string(nil), r.Deploys...), Note: note}
		var rest, restReplied []int
		for _, n := range r.Numbers {
			pendingNow[n] = true
			if named[n] && takeOver {
				succ.Numbers = append(succ.Numbers, n)
			} else {
				rest = append(rest, n)
			}
		}
		for _, n := range r.Replied {
			if named[n] && takeOver {
				succ.Replied = append(succ.Replied, n)
			} else {
				restReplied = append(restReplied, n)
			}
		}
		if len(rest) > 0 {
			r.Numbers, r.Replied = rest, restReplied
			keep = append(keep, r)
		}
		if len(succ.Numbers) > 0 {
			if !contains(succ.Deploys, deploy) {
				succ.Deploys = append(succ.Deploys, deploy)
			}
			taken = append(taken, succ)
		}
	}
	fresh := pendingResolve{Slug: slug, Deploys: []string{deploy}, Note: note}
	for _, n := range numbers {
		if !pendingNow[n] {
			fresh.Numbers = append(fresh.Numbers, n)
		}
	}
	if len(taken) == 0 && len(fresh.Numbers) == 0 {
		return nil
	}
	keep = append(keep, taken...)
	if len(fresh.Numbers) > 0 {
		keep = append(keep, fresh)
	}
	return writePending(a.env.Dir, keep)
}

// carryPending adds a version the folder just pushed to every pending record: it holds everything
// the folder held, the fixes included.
func (a *app) carryPending(slug, deploy string) error {
	p := a.pending()
	if len(p) == 0 {
		return nil
	}
	for i := range p {
		if p[i].Slug == slug && !contains(p[i].Deploys, deploy) {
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
	closed, failed = []int{}, map[int]string{}
	l, _, err := ReadLink(a.env.Dir)
	if err != nil || l == nil || l.Slug != slug {
		return closed, failed, nil
	}
	p := a.pending()
	if len(p) == 0 {
		return closed, failed, nil
	}
	if versions == nil {
		if versions, err = c.Versions(a.ctx, slug); err != nil {
			return closed, failed, nil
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
		return closed, failed, nil
	}
	for _, x := range list {
		if x.Number != nil {
			open[*x.Number] = true
		}
	}
	var keep []pendingResolve
	for _, r := range p {
		if r.Slug != slug {
			keep = append(keep, r) // another drop's: left as it is
			continue
		}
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
		replied := map[int]bool{}
		for _, n := range r.Replied {
			replied[n] = true
		}
		done, answered, bad := a.closeComments(c, slug, still, version, r.Note, replied)
		closed = append(closed, done...)
		for _, n := range done {
			delete(open, n) // a number pending twice is answered once
		}
		if len(bad) > 0 {
			var retry []int
			for n, why := range bad {
				failed[n] = why
				retry = append(retry, n)
			}
			sort.Ints(retry)
			r.Numbers = retry
			r.Replied = nil
			for _, n := range answered {
				if bad[n] != "" {
					r.Replied = append(r.Replied, n)
				}
			}
			keep = append(keep, r)
		}
		if len(done) > 0 {
			a.note("Resolved %s on %s: the fix is live in v%d.", numberList(done), slug, version)
		}
	}
	for _, n := range sortedKeys(failed) {
		a.note("#%d could not be resolved (%s); dropshelf comments resolve %d does it.", n, failed[n], n)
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

// howToResolve is what push adds to the nudge when it made a version and named no comments.
const howToResolve = "A push or publish with --resolve <numbers> answers the ones it fixes."

// pushNudge is the nudge after a push that made a version: it also says how to answer the change
// requests, unless the push named some.
func (a *app) pushNudge(out map[string]any, named bool) string {
	line := a.nudgeLine(out)
	if line == "" || named {
		return line
	}
	return line + " " + howToResolve
}

// resolveLive answers and resolves the groups against v, a version that is live. A number named
// here with an answer is taken out of the folder's pending resolves first, since the answer is the
// last word on it. Then the pending resolves catch up, and each named number still open gets the
// "Fixed in" reply with its answer, or with the version's note, so a number in both is answered
// once. versions may be nil, to read them.
func (a *app) resolveLive(c *client.Client, slug string, v *client.Version, versions []client.Version, groups []resolveGroup) (closed []int, failed map[int]string) {
	var answered []int
	for _, g := range groups {
		if g.Answer != "" {
			answered = append(answered, g.Numbers...)
		}
	}
	a.releasePending(slug, answered)
	closed, failed, _ = a.catchUp(c, slug, versions)
	if len(groups) == 0 {
		return closed, failed
	}
	// A number the pending resolves just closed, or tried to, is theirs: they hold what was
	// answered, and retry it without a second reply.
	theirs := func(n int) bool {
		_, tried := failed[n]
		return tried || slices.Contains(closed, n)
	}
	var open map[int]bool
	for _, g := range groups {
		var mine []int
		for _, n := range g.Numbers {
			if !theirs(n) {
				mine = append(mine, n)
			}
		}
		if len(mine) == 0 {
			continue
		}
		if open == nil {
			list, err := c.Comments(a.ctx, slug, false)
			if err != nil {
				var rest []int
				for _, n := range numbersOf(groups) {
					if !theirs(n) {
						failed[n] = err.Error()
						rest = append(rest, n)
					}
				}
				a.note("%s could not be resolved (%v); dropshelf comments resolve does it.", numberList(rest), err)
				return closed, failed
			}
			open = map[int]bool{}
			for _, x := range list {
				if x.Number != nil {
					open[*x.Number] = true
				}
			}
		}
		var still []int
		for _, n := range mine {
			if open[n] {
				still = append(still, n)
			}
		}
		done, answered, bad := a.closeComments(c, slug, still, v.Version, g.noteFor(client.Val(v.Note)), nil)
		closed = append(closed, done...)
		a.keepForRetry(slug, v.ID, g.noteFor(client.Val(v.Note)), sortedKeys(bad), answered)
		if len(done) > 0 {
			a.note("Resolved %s on %s: the fix is live in v%d.", numberList(done), slug, v.Version)
		}
		for _, n := range sortedKeys(bad) {
			failed[n] = bad[n]
			a.note("#%d could not be resolved (%s); dropshelf comments resolve %d does it.", n, bad[n], n)
		}
	}
	return closed, failed
}

// keepForRetry records numbers a live version could not close as pending resolves of the folder, so
// its next command that reads the drop tries again with the same answer; replied are the ones whose
// reply went in, which a retry only resolves. Outside a folder linked to slug there is nowhere to
// keep them, and the note that names dropshelf comments resolve is all there is.
func (a *app) keepForRetry(slug, deploy, note string, failed, replied []int) {
	l, _, err := ReadLink(a.env.Dir)
	if err != nil || l == nil || l.Slug != slug || len(failed) == 0 {
		return
	}
	rec := pendingResolve{Slug: slug, Numbers: failed, Deploys: []string{deploy}, Note: note}
	for _, n := range replied {
		if slices.Contains(failed, n) {
			rec.Replied = append(rec.Replied, n)
		}
	}
	if err := writePending(a.env.Dir, append(a.pending(), rec)); err != nil {
		a.note("The pending resolves could not be saved: %v", err)
	}
}

// unresolvedList is failed as the JSON output lists it.
func unresolvedList(failed map[int]string) []map[string]any {
	out := []map[string]any{}
	for _, n := range sortedKeys(failed) {
		out = append(out, map[string]any{"number": n, "reason": failed[n]})
	}
	return out
}

// sortedKeys is m's numbers in order, so notes and JSON come out the same on every run.
func sortedKeys(m map[int]string) []int {
	out := make([]int, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Ints(out)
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

// closeComments answers each change request "Fixed in vN: note" and resolves it, skipping the
// answer for numbers in replied, which were answered before. It answers which it closed, which it
// answered (this time or before), and why each other one is still open.
func (a *app) closeComments(c *client.Client, slug string, numbers []int, version int, note string, replied map[int]bool) (closed, answered []int, failed map[int]string) {
	reply := fmt.Sprintf("Fixed in v%d.", version)
	if note = strings.TrimSpace(note); note != "" {
		reply = fmt.Sprintf("Fixed in v%d: %s", version, note)
	}
	failed = map[int]string{}
	for _, n := range numbers {
		ref := client.CommentRef(n)
		if !replied[n] {
			if _, err := c.Reply(a.ctx, slug, ref, reply); err != nil {
				failed[n] = err.Error()
				continue
			}
		}
		answered = append(answered, n)
		if _, err := c.Resolve(a.ctx, slug, ref, false); err != nil {
			failed[n] = err.Error()
			continue
		}
		closed = append(closed, n)
	}
	return closed, answered, failed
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

// unchangedPush answers a push that had nothing new to send. Numbers it was asked to resolve are
// recorded against the folder's base, which holds the fix: resolved at once when the base is or
// was live, else when it, or a later version from the folder, goes live.
func (a *app) unchangedPush(c *client.Client, slug, base string, groups []resolveGroup, note string, out map[string]any, text string) error {
	resolve := numbersOf(groups)
	if len(resolve) > 0 && base == "" {
		a.note("Nothing was pushed, so there is no version to resolve %s with; push the fix first.", numberList(resolve))
	}
	if len(resolve) > 0 && base != "" {
		if err := a.addPendingGroups(slug, groups, base, note); err != nil {
			a.note("The comments to resolve could not be recorded: %v", err)
		}
		versions, _ := c.Versions(a.ctx, slug)
		closed, failed, waiting := a.catchUp(c, slug, versions)
		out["resolved"] = closed
		if len(failed) > 0 {
			out["unresolved"] = unresolvedList(failed)
		}
		var mine []int
		for _, n := range waiting {
			if slices.Contains(resolve, n) {
				mine = append(mine, n)
			}
		}
		if len(mine) > 0 {
			out["willResolve"] = mine
			for _, v := range versions {
				if v.ID == base {
					text += "\n" + drafted(mine, v.Version)
				}
			}
		}
	}
	return a.out(a.withNudge(c, slug, out), text+a.nudgeLine(out))
}
