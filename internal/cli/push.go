package cli

import (
	"archive/zip"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dropshelf/dropshelf/internal/client"
)

// push saves what the folder holds as a version (design 2026-11-11 section 7.4): it sends what
// changed since the folder's base, as changes built on it, the bytes the server asks for, and
// commits.

const (
	// inlineFileMax and inlineTotal decide which files go inside the plan: text files up to 256 KB,
	// until the plan carries 4 MB; the rest go by hash and are sent when asked for.
	inlineFileMax = 256 << 10
	inlineTotal   = 4 << 20
	// zipAbove is how many needed files make one zip rather than one request each.
	zipAbove = 20
	// zipBudget is the most one zip send carries, well under any instance's cap on a zip (100 MB by
	// default), since the CLI does not know the instance's own.
	zipBudget = 16 << 20
)

func init() {
	commands["push"] = command{(*app).push, "save the folder as a version: push [dir] [--note TEXT] [--publish | --draft] [--resolve N,... | N=TEXT]... [--dry-run]"}
}

type pushOpts struct {
	note, typ, slug, name, visibility, retention string
	resolve                                      multi
	publish, draft, dryRun                       bool
}

// resolveUsage is the --resolve flag's help on push and publish.
const resolveUsage = "the change requests this version fixes, as 4 or 4,5,6, answered with the version's note, or 4=TEXT to give one its own answer; may be repeated"

// folderArg makes a positional folder the one the command works in.
func (a *app) folderArg(pos []string) error {
	if len(pos) > 1 {
		return usage("give at most one folder")
	}
	if len(pos) == 1 {
		dir := pos[0]
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(a.env.Dir, dir)
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return usage("%s is not a folder", pos[0])
		}
		a.env.Dir = dir
	}
	return nil
}

func (a *app) push(args []string) error {
	fs := a.flags("push")
	var o pushOpts
	fs.StringVar(&o.note, "note", "", "one line on what this version changes")
	fs.BoolVar(&o.publish, "publish", false, "go live when made, if nothing was published since the folder's base")
	fs.BoolVar(&o.draft, "draft", false, "on a first push, make a draft instead of going live")
	fs.BoolVar(&o.dryRun, "dry-run", false, "list what would be sent and what is left out, and send nothing")
	fs.StringVar(&o.typ, "type", "", "a new drop's type, such as site")
	fs.StringVar(&o.slug, "slug", "", "a new drop's address")
	fs.StringVar(&o.name, "name", "", "a new drop's name")
	fs.StringVar(&o.visibility, "visibility", "", "a new drop's visibility: public, restricted or private")
	fs.StringVar(&o.retention, "retention", "", "a new drop's retention: 1d to 365d, or forever")
	fs.Var(&o.resolve, "resolve", resolveUsage)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := a.folderArg(pos); err != nil {
		return err
	}
	if o.publish && o.draft {
		return usage("--publish and --draft cannot both be given")
	}
	return a.pushOnce(o, true)
}

// busyWait is how long a commit waits after a 503 before trying again, and busyTries how often it
// tries: the instance's Retry-After is 5 seconds, and a full replica frees a slot within minutes.
var busyWait, busyTries = 5 * time.Second, 24

// commit commits a plan, waiting and trying again while the instance answers 503: the plan and the
// files sent for it are kept meanwhile, and abandoning them would throw the sends away.
func (a *app) commit(c *client.Client, deployID string) (*client.Deploy, error) {
	for try := 1; ; try++ {
		dep, err := c.Commit(a.ctx, deployID)
		var p *client.Problem
		if try >= busyTries || !errors.As(err, &p) || p.Status != http.StatusServiceUnavailable {
			return dep, err
		}
		if try == 1 {
			a.note("The instance is busy; waiting to commit.")
		}
		select {
		case <-a.ctx.Done():
			return nil, a.ctx.Err()
		case <-time.After(busyWait):
		}
	}
}

// errChangedWhileSending is a file that changed between the scan and its send: scan and try again.
var errChangedWhileSending = errors.New("a file changed while it was sent")

func (a *app) pushOnce(o pushOpts, retry bool) error {
	l, base, err := ReadLink(a.env.Dir)
	if err != nil {
		return err
	}
	tree, err := ScanTree(a.env.Dir, base)
	if err != nil {
		return err
	}
	if len(tree.Files) == 0 {
		return failure("nothing to push: the folder holds no files, or every file is left out (dropshelf push --dry-run lists them)")
	}
	if l == nil && a.drop != "" {
		return usage("-d names a drop for commands that read one; to push to it, run dropshelf link %s first", a.drop)
	}
	if l != nil && a.drop != "" && a.drop != l.Slug {
		return usage("this folder is linked to %s, not %s; a push goes to the folder's drop (dropshelf link %s --force links it there)", l.Slug, a.drop, a.drop)
	}
	c, instance, err := a.client()
	if err != nil {
		return err
	}
	// The change requests this version fixes are checked before anything is sent.
	var groups []resolveGroup
	var resolve []int
	if len(o.resolve) > 0 {
		if l == nil {
			return usage("--resolve answers a drop's change requests, and a first push creates the drop, which has none yet")
		}
		if groups, err = parseResolves(o.resolve); err != nil {
			return err
		}
		resolve = numbersOf(groups)
		if err := a.checkAnswers(c, groups); err != nil {
			return err
		}
		if err := a.checkOpen(c, l.Slug, resolve); err != nil {
			return err
		}
	}
	var diff Diff
	if l != nil {
		diff = Compare(base, tree.Files)
	} else {
		diff = Compare(nil, tree.Files)
	}
	if o.dryRun {
		return a.dryRun(diff, tree)
	}
	if l != nil && l.Base != "" && diff.Empty() {
		a.leftOutNote(tree)
		return a.unchangedPush(c, l.Slug, l.Base, groups, o.note,
			map[string]any{"unchanged": true, "slug": l.Slug, "base": l.Base, "leftOut": tree.Skipped}, "Nothing changed since the folder's base; nothing was pushed.")
	}

	body := client.Plan{Note: client.NonZero(o.note), Changes: map[string]*client.PlanFile{}}
	if l != nil {
		body.Base = client.NonZero(l.Base)
		if o.publish {
			t := true
			body.Publish = &t
		}
		// What was published since the base was started: a draft push says so, a publishing push
		// is refused before anything is sent (section 7.4).
		versions, err := c.Versions(a.ctx, l.Slug)
		if err != nil {
			return err
		}
		if _, live := published(versions, l.Base); live != nil {
			msg := a.publishedSinceLine(live)
			if o.publish || l.Base == "" {
				return conflict("%s Run dropshelf pull, look at the result, then dropshelf push --publish. Nothing was sent.", msg)
			}
			a.note("%s Pull before publishing.", msg)
		}
	} else {
		if err := a.newDropFields(&body, o); err != nil {
			return err
		}
	}
	if err := a.addChanges(&body, diff, tree.Files); err != nil {
		return err
	}

	slug := ""
	if l != nil {
		slug = l.Slug
	}
	plan, err := c.Plan(a.ctx, slug, body)
	if err != nil {
		var p *client.Problem
		if errors.As(err, &p) && p.Status == http.StatusConflict && p.Title == "Base gone" {
			return conflict("the version this folder is built on is no longer kept: run dropshelf pull, then push again")
		}
		return err
	}
	if plan.Unchanged {
		base := ""
		if l != nil {
			base = l.Base
		}
		return a.unchangedPush(c, slug, base, groups, o.note,
			map[string]any{"unchanged": true, "slug": slug, "leftOut": tree.Skipped}, "Nothing changed: the folder already holds what its base holds.")
	}
	if err := a.sendNeeded(c, plan.Deploy, plan.Need, tree.Files); err != nil {
		_ = c.Abandon(a.ctx, plan.Deploy)
		if errors.Is(err, errChangedWhileSending) && retry {
			a.note("A file changed while it was sent; scanning the folder again.")
			return a.pushOnce(o, false)
		}
		return err
	}
	dep, err := a.commit(c, plan.Deploy)
	var p *client.Problem
	if errors.As(err, &p) && p.Status == http.StatusConflict {
		var need []string
		if p.Field("need", &need) && len(need) > 0 {
			// A file to be copied was pruned since the plan: send it from the folder and commit once more.
			if err = a.sendNeeded(c, plan.Deploy, need, tree.Files); err == nil {
				dep, err = a.commit(c, plan.Deploy)
			}
		}
	}
	if err != nil && !errors.As(err, &p) {
		// The answer was lost, not refused: the commit may have been taken. The version says.
		if d, gerr := c.DeployStatus(a.ctx, plan.Deploy); gerr == nil && d.Status != "planned" && d.Status != "failed" {
			dep, err = d, nil
		}
	}
	if err != nil {
		_ = c.Abandon(a.ctx, plan.Deploy)
		return err
	}

	// The folder's base moves as soon as the commit is accepted, before waiting, so a lost answer
	// still leaves the folder built on what it sent (plan Review Focus 5).
	prevLink, prevBase := l, base
	next := &Link{Instance: instance, Slug: plan.Slug, Base: plan.Deploy}
	if err := WriteLink(a.env.Dir, next, tree.Files); err != nil {
		return err
	}
	a.leftOutNote(tree)
	final, err := c.WaitDeploy(a.ctx, plan.Deploy)
	if err != nil {
		return failure("v%d of %s was accepted, but its outcome could not be read: %v; dropshelf versions shows it", dep.Version, plan.Slug, err)
	}
	switch final.Status {
	case "failed", "planned":
		if prevLink != nil {
			_ = WriteLink(a.env.Dir, prevLink, prevBase)
		} else {
			_ = os.RemoveAll(filepath.Join(a.env.Dir, linkDir))
		}
		if final.Status == "planned" {
			return failure("a file the version was to copy is no longer kept; push again")
		}
		return failure("the version was refused: %s", client.Val(final.Error))
	}
	// The version holds the folder's fixes: the ones this push names, and those still waiting.
	if len(resolve) > 0 {
		if err := a.addPendingGroups(plan.Slug, groups, final.ID, o.note); err != nil {
			a.note("The comments to resolve could not be recorded: %v", err)
		}
	}
	if err := a.carryPending(plan.Slug, final.ID); err != nil {
		a.note("The pending resolves could not be saved: %v", err)
	}
	if final.Status == "live" {
		url := plan.Slug
		if final.Drop != nil && final.Drop.URL != "" {
			url = final.Drop.URL
		}
		out := map[string]any{"slug": plan.Slug, "deploy": final.ID, "version": final.Version, "published": true, "leftOut": tree.Skipped}
		closed, failed, _ := a.catchUp(c, plan.Slug, nil)
		out["resolved"] = closed
		if len(failed) > 0 {
			out["unresolved"] = unresolvedList(failed)
		}
		text := fmt.Sprintf("v%d of %s is live at %s.", final.Version, plan.Slug, url)
		// A push that made the drop says who can open it: the instance chose, unless --visibility did.
		if l == nil && final.Drop != nil && visibilityLabel[final.Drop.Visibility] != "" {
			out["visibility"] = final.Drop.Visibility
			text += "\n" + openTo(final.Drop.Visibility, true)
		}
		out = a.withNudge(c, plan.Slug, out)
		return a.out(out, text+a.pushNudge(out, len(resolve) > 0))
	}
	// The list read after the commit is the one that holds the new version, and so its preview.
	after, _ := c.Versions(a.ctx, plan.Slug)
	preview := previewOf(after, final.ID)
	out := map[string]any{"slug": plan.Slug, "deploy": final.ID, "version": final.Version, "published": false, "previewUrl": preview, "leftOut": tree.Skipped}
	if final.Held != nil {
		a.catchUp(c, plan.Slug, after)
		out["held"] = final.Held
		// Under --json the draft's details travel in the one error document.
		if !a.json {
			_ = a.out(out, fmt.Sprintf("v%d of %s was kept as a draft: %s Run dropshelf pull, then dropshelf push --publish.",
				final.Version, plan.Slug, a.refusalLines(c, plan.Slug, final.Held, after)))
		}
		return detailed(&exitError{code: ExitConflict, msg: "publishing was refused because something was published since this folder's base"}, out)
	}
	a.catchUp(c, plan.Slug, after)
	text := fmt.Sprintf("v%d of %s is a draft", final.Version, plan.Slug)
	if preview != "" {
		text += "; preview at " + preview
	}
	text += ". dropshelf publish makes it live."
	// A push that made the drop as a draft says who will be able to open it, as a live one does.
	if l == nil {
		if d, err := c.Drop(a.ctx, plan.Slug); err == nil && visibilityLabel[d.Visibility] != "" {
			out["visibility"] = d.Visibility
			text += "\n" + openTo(d.Visibility, false)
		}
	}
	if preview != "" {
		text += "\n" + previewWritesLive
		if !a.json && a.instanceHas(c, "browserLinks") {
			text += fmt.Sprintf("\ndropshelf open --link --version %d gives a link your own browser can open without signing in.", final.Version)
		}
	}
	if len(resolve) > 0 {
		out["willResolve"] = resolve
		text += "\n" + drafted(resolve, final.Version)
	}
	out = a.withNudge(c, plan.Slug, out)
	return a.out(out, text+a.pushNudge(out, len(resolve) > 0))
}

// newDropFields fills in what a first push needs to create the drop.
// previewWritesLive is what a draft push says about its preview: the files are the draft's, the
// documents and assets are the drop's one live set.
const previewWritesLive = "The preview reads and writes the drop's live data: what you save or delete there, visitors see."

func (a *app) newDropFields(body *client.Plan, o pushOpts) error {
	typ := o.typ
	if typ == "" {
		_, err := os.Stat(filepath.Join(a.env.Dir, "index.html"))
		if !a.env.IsTerminal || err != nil {
			return usage("this folder is not linked to a drop; to create one, name its type: dropshelf push --type site")
		}
		_, _ = fmt.Fprint(a.env.Stderr, "This folder is not linked to a drop. Create a new site from it? [y/N] ")
		answer, _ := a.input().ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return usage("nothing was pushed; dropshelf push --type site creates the drop")
		}
		typ = "site"
	}
	body.Type, body.Slug = client.NonZero(typ), client.NonZero(o.slug)
	body.Visibility, body.Retention = client.NonZero(o.visibility), client.NonZero(o.retention)
	if o.name != "" {
		body.Name = &o.name
	}
	if o.draft {
		f := false
		body.Publish = &f
	}
	return nil
}

// addChanges puts every added and modified file in the plan, inline or by hash, and every removal.
func (a *app) addChanges(body *client.Plan, d Diff, files FileList) error {
	changed := append(append([]string{}, d.Added...), d.Modified...)
	sort.Strings(changed)
	var inline int64
	for _, p := range changed {
		ref := files[p]
		f := &client.PlanFile{SHA256: client.Ptr(ref.SHA256), Size: client.Ptr(ref.Size)}
		if ref.Size <= inlineFileMax && inline+ref.Size <= inlineTotal {
			// The budget is what the plan carries, JSON-encoded, which is what the API's body cap
			// counts.
			b, err := os.ReadFile(filepath.Join(a.env.Dir, filepath.FromSlash(p)))
			if err != nil {
				return err
			}
			if int64(len(b)) == ref.Size && utf8.Valid(b) {
				s := string(b)
				enc, _ := client.Encode(s)
				if inline+int64(len(enc)) > inlineTotal {
					body.Changes[p] = f
					continue
				}
				f = &client.PlanFile{Content: &s, SHA256: client.Ptr(ref.SHA256), Size: client.Ptr(ref.Size)}
				inline += int64(len(enc))
			} else if int64(len(b)) == ref.Size && ref.Size <= inlineFileMax/4 {
				s := base64.StdEncoding.EncodeToString(b)
				f = &client.PlanFile{Content: &s, Encoding: client.Ptr("base64"), SHA256: client.Ptr(ref.SHA256), Size: client.Ptr(ref.Size)}
				inline += int64(len(s))
			}
		}
		body.Changes[p] = f
	}
	for _, p := range d.Removed {
		body.Changes[p] = nil
	}
	return nil
}

// sendNeeded sends the files the server asked for: one zip when there are many, else one each.
// Only paths of the push are read: a path the scan did not find, or one it left out, is refused
// before any file is opened, whatever the server asked for.
func (a *app) sendNeeded(c *client.Client, deployID string, need []string, files FileList) error {
	if len(need) == 0 {
		return nil
	}
	for _, p := range need {
		if _, ok := files[p]; !ok || leftOut(p, false, nil) != "" {
			return failure("the instance asked for %q, which is not a file of this push; nothing was sent", p)
		}
	}
	check := func(err error) error {
		var p *client.Problem
		if errors.As(err, &p) && p.Status == http.StatusUnprocessableEntity {
			return fmt.Errorf("%w: %s", errChangedWhileSending, p.Detail)
		}
		return err
	}
	if len(need) > zipAbove {
		// Many files go as zips of at most zipBudget each; a file too big to share one goes alone.
		var batch, alone []string
		var size int64
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			err := a.sendZip(c, deployID, batch)
			batch, size = nil, 0
			return check(err)
		}
		for _, p := range need {
			info, err := os.Stat(filepath.Join(a.env.Dir, filepath.FromSlash(p)))
			if err != nil {
				return err
			}
			if info.Size() > zipBudget/2 {
				alone = append(alone, p)
				continue
			}
			if size+info.Size() > zipBudget {
				if err := flush(); err != nil {
					return err
				}
			}
			batch, size = append(batch, p), size+info.Size()+1024
		}
		if err := flush(); err != nil {
			return err
		}
		need = alone
	}
	for _, p := range need {
		f, err := os.Open(filepath.Join(a.env.Dir, filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return err
		}
		err = c.SendFile(a.ctx, deployID, p, f, info.Size())
		_ = f.Close()
		if err != nil {
			return check(err)
		}
	}
	return nil
}

// sendZip sends paths as one zip, written to a temporary file first rather than held in memory.
func (a *app) sendZip(c *client.Client, deployID string, paths []string) error {
	tmp, err := os.CreateTemp("", "dropshelf-push-*.zip")
	if err != nil {
		return err
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	zw := zip.NewWriter(tmp)
	for _, p := range paths {
		w, err := zw.Create(p)
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(a.env.Dir, filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	n, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return c.SendZip(a.ctx, deployID, tmp, n)
}

// leftOutNote says how many paths the push left out, and how many of them are symlinks.
func (a *app) leftOutNote(tree *Tree) {
	n, links := 0, 0
	for _, s := range tree.Skipped {
		if s.Path == linkDir {
			continue // the CLI's own folder, not part of the site
		}
		n++
		if s.Reason == "symlink" {
			links++
		}
	}
	if n == 0 {
		return
	}
	msg := fmt.Sprintf("Left out %d %s", n, plural(n, "path", "paths"))
	if links > 0 {
		msg += fmt.Sprintf(" (%d %s)", links, plural(links, "symlink", "symlinks"))
	}
	a.note("%s; dropshelf push --dry-run lists them.", msg)
}

func (a *app) dryRun(d Diff, tree *Tree) error {
	var b strings.Builder
	for _, p := range d.Added {
		fmt.Fprintf(&b, "would add      %s\n", p)
	}
	for _, p := range d.Modified {
		fmt.Fprintf(&b, "would change   %s\n", p)
	}
	for _, p := range d.Removed {
		fmt.Fprintf(&b, "would remove   %s\n", p)
	}
	for _, s := range tree.Skipped {
		fmt.Fprintf(&b, "left out       %s (%s)\n", s.Path, s.Reason)
	}
	if d.Empty() {
		b.WriteString("Nothing would change.\n")
	}
	b.WriteString("Nothing was sent.\n")
	return a.out(map[string]any{"changes": d, "leftOut": tree.Skipped}, b.String())
}

// publishedSinceLine names what was published since: who, when, their note.
func (a *app) publishedSinceLine(live *client.Version) string {
	at := live.CreatedAt
	if live.FinishedAt != nil {
		at = *live.FinishedAt
	}
	s := fmt.Sprintf("v%d was published since this folder's base, by %s, %s", live.Version, live.CreatedBy.Display(), ago(a.env.Now(), at))
	if note := client.Val(live.Note); note != "" {
		s += fmt.Sprintf(": %q", note)
	}
	return s + "."
}

// refusalLines is a refused publish as sentences: who, when, the note and the files that changed.
// versions is the list the caller already read; it is read again only when it lacks the version
// that was published (one published after it was read).
func (a *app) refusalLines(c *client.Client, slug string, r *client.LiveMoved, versions []client.Version) string {
	// The refusal names the publisher by member id; the versions list has their name.
	by := r.Live.By
	find := func(vs []client.Version) bool {
		for _, v := range vs {
			if v.ID == r.Live.Deploy {
				by = v.CreatedBy.Display()
				return true
			}
		}
		return false
	}
	if !find(versions) {
		if vs, err := c.Versions(a.ctx, slug); err == nil {
			find(vs)
		}
	}
	s := fmt.Sprintf("v%d was published since by %s, %s", r.Live.Version, by, ago(a.env.Now(), r.Live.At))
	if note := client.Val(r.Live.Note); note != "" {
		s += fmt.Sprintf(": %q", note)
	}
	s += "."
	if client.Val(r.RootGone) {
		return s + " The version this one was started from is no longer kept, so the files that changed cannot be listed."
	}
	var paths []string
	for _, c := range r.Changed {
		paths = append(paths, c.Path+" ("+c.Change+")")
	}
	if len(paths) > 0 {
		s += " Changed since: " + strings.Join(paths, ", ") + "."
	}
	return s
}

// previewOf is a version's preview address from the versions list, "" when it has none.
func previewOf(vs []client.Version, id string) string {
	for _, v := range vs {
		if v.ID == id {
			return client.Val(v.PreviewURL)
		}
	}
	return ""
}

// plural is one or many, by n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
