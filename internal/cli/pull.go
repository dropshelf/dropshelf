package cli

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/dropshelf/dropshelf/internal/client"
)

// publish, pull and checkout (design 2026-11-11 section 7.4).

func init() {
	commands["publish"] = command{(*app).publishCmd, "make a version live: publish [version] [--force] [--resolve N,... | N=TEXT]...; no version is this folder's last push"}
	commands["pull"] = command{(*app).pull, "bring what was published into the folder: pull [dir] [--theirs PATH]... [--mine PATH]..."}
	commands["checkout"] = command{(*app).checkout, "a kept version's files into an empty folder: checkout <version> [dir]"}
}

// target is the drop a command acts on: -d, else the folder's link.
func (a *app) target() (string, *Link, FileList, error) {
	l, base, err := ReadLink(a.env.Dir)
	if err != nil {
		return "", nil, nil, err
	}
	if a.drop != "" {
		if l != nil && l.Slug != a.drop {
			l, base = nil, nil
		}
		return a.drop, l, base, nil
	}
	if l == nil {
		return "", nil, nil, usage("this folder is not linked to a drop: run dropshelf link <slug>, or pass -d <slug>")
	}
	return l.Slug, l, base, nil
}

// numbersArg is numbers as --resolve takes them: 4,5,6.
func numbersArg(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ",")
}

// findVersion resolves a version as a person names it: a number, v3, or an id.
func findVersion(versions []client.Version, name string) (*client.Version, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(name), "v"))
	for i := range versions {
		v := &versions[i]
		if v.ID == name || (err == nil && v.Version == n) {
			return v, nil
		}
	}
	return nil, failure("no version %s: dropshelf versions lists them", name)
}

// multi is a repeatable flag.
type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

// publishCmd makes a version live. A refusal says who published what since, and exits 4.
func (a *app) publishCmd(args []string) error {
	fs := a.flags("publish")
	force := fs.Bool("force", false, "publish even though something was published since, replacing it")
	var resolveFlag multi
	fs.Var(&resolveFlag, "resolve", resolveUsage)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usage("publish takes at most one version")
	}
	var groups []resolveGroup
	if len(resolveFlag) > 0 {
		if groups, err = parseResolves(resolveFlag); err != nil {
			return err
		}
	}
	resolve := numbersOf(groups)
	slug, l, _, err := a.target()
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	// Refused before anything is published: a wrong number changes nothing.
	if len(resolve) > 0 {
		if err := a.checkAnswers(c, groups); err != nil {
			return err
		}
		if err := a.checkOpen(c, slug, resolve); err != nil {
			return err
		}
	}
	versions, err := c.Versions(a.ctx, slug)
	if err != nil {
		return err
	}
	var v *client.Version
	if len(pos) == 1 {
		if v, err = findVersion(versions, pos[0]); err != nil {
			return err
		}
	} else {
		if l == nil || l.Base == "" {
			return usage("name the version to publish: dropshelf publish <version>")
		}
		if v, err = findVersion(versions, l.Base); err != nil {
			return failure("the folder's last push is no longer listed: dropshelf versions lists what can be published")
		}
		if v.Status != "ready" && len(resolve) > 0 {
			// Nothing is published here, so nothing vouches that the fix is in a version: push does.
			return usage("the folder's last push, v%d, is %s, so there is no draft to publish and nothing was resolved; dropshelf push --resolve %s answers them from this folder",
				v.Version, versionWord(v), numbersArg(resolve))
		}
		if v.Status != "ready" {
			return a.out(map[string]any{"slug": slug, "version": v.Version, "live": v.Live},
				fmt.Sprintf("The folder's last push, v%d, is %s; there is no draft to publish.", v.Version, versionWord(v)))
		}
	}
	if v.Live {
		out := map[string]any{"slug": slug, "version": v.Version, "live": true}
		closed, failed := a.resolveLive(c, slug, v, versions, groups)
		if len(resolve) > 0 {
			out["resolved"] = closed
			if len(failed) > 0 {
				out["unresolved"] = unresolvedList(failed)
			}
		}
		return a.out(out, fmt.Sprintf("v%d of %s is already live.", v.Version, slug))
	}
	d, err := c.Publish(a.ctx, slug, v.ID, *force)
	if r := client.RefusalOf(err); r != nil {
		return detailed(conflict("v%d of %s was not published: %s Run dropshelf pull, look at the result, then dropshelf push --publish; or publish --force to replace it.",
			v.Version, slug, a.refusalLines(c, slug, r, versions)), map[string]any{"refused": r})
	}
	if err != nil {
		return err
	}
	// Its fixes are live now: the folder's pending resolves that ride with it are closed, and the
	// change requests this publish names.
	closed, failed := a.resolveLive(c, slug, v, nil, groups)
	out := map[string]any{"slug": slug, "version": v.Version, "url": d.URL, "resolved": closed}
	if len(failed) > 0 {
		out["unresolved"] = unresolvedList(failed)
	}
	return a.out(out, fmt.Sprintf("v%d of %s is live at %s.", v.Version, slug, d.URL))
}

// Merge decides a pull (section 7.4) for every path that differs between root, what was live when
// this line of work started, and live: take the live file (or remove it, when live has none) where
// the folder still holds the root's, leave it where the folder already holds the live one, and call
// it a conflict where the folder changed it too, unless theirs or mine settles it. A root of nil is
// a root whose files are gone: every path where the folder differs from live is then a conflict.
func Merge(root, live, local FileList, theirs, mine []string) (take, remove, conflicts []string) {
	in := func(list []string, p string) bool {
		for _, x := range list {
			if x == p {
				return true
			}
		}
		return false
	}
	same := func(a, b FileList, p string) bool {
		x, okx := a[p]
		y, oky := b[p]
		return okx == oky && (!okx || x.SHA256 == y.SHA256)
	}
	theirsFor := func(p string) {
		if _, ok := live[p]; ok {
			take = append(take, p)
		} else {
			remove = append(remove, p)
		}
	}
	paths := map[string]bool{}
	for p := range live {
		paths[p] = true
	}
	if root != nil {
		for p := range root {
			paths[p] = true
		}
	} else {
		for p := range local {
			paths[p] = true
		}
	}
	for p := range paths {
		if root != nil && same(root, live, p) {
			continue // not published since
		}
		switch {
		case same(local, live, p):
		case root != nil && same(local, root, p):
			theirsFor(p)
		case in(theirs, p):
			theirsFor(p)
		case in(mine, p):
		default:
			conflicts = append(conflicts, p)
		}
	}
	sort.Strings(take)
	sort.Strings(remove)
	sort.Strings(conflicts)
	return take, remove, conflicts
}

// pull brings what was published into the folder, then moves its base to the live version.
func (a *app) pull(args []string) error {
	fs := a.flags("pull")
	var theirs, mine multi
	fs.Var(&theirs, "theirs", "take the live file at this path (repeatable)")
	fs.Var(&mine, "mine", "keep the folder's file at this path (repeatable)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := a.folderArg(pos); err != nil {
		return err
	}
	l, base, err := ReadLink(a.env.Dir)
	if err != nil {
		return err
	}
	if l == nil {
		if a.drop == "" {
			return usage("this folder is not linked: dropshelf pull -d <slug> downloads a drop into an empty folder")
		}
		return a.fetchInto(a.drop, "")
	}
	c, _, err := a.client()
	if err != nil {
		return err
	}
	versions, err := c.Versions(a.ctx, l.Slug)
	if err != nil {
		return err
	}
	var live, bv *client.Version
	for i := range versions {
		if versions[i].Live {
			live = &versions[i]
		}
		if versions[i].ID == l.Base {
			bv = &versions[i]
		}
	}
	if live == nil {
		a.catchUp(c, l.Slug, versions)
		return a.out(map[string]any{"slug": l.Slug, "pulled": false}, l.Slug+" has no live version; there is nothing to pull.")
	}
	// Nothing was published since the folder's base was started: a base that is the live version,
	// or the folder's own draft built on it, which stays its base.
	if l.Base == live.ID || (bv != nil && client.Val(bv.Root) == live.ID) {
		a.catchUp(c, l.Slug, versions)
		return a.out(map[string]any{"slug": l.Slug, "pulled": false}, "Already up to date: nothing was published since this folder's base (v"+strconv.Itoa(live.Version)+" is live).")
	}
	// The root's file list: base.json when the base is or was live, else the root's, from the server.
	var root FileList
	switch {
	case l.Base == "":
		// Linked while the drop held only drafts: the folder is built on no files at all.
		root = FileList{}
	case bv != nil && (bv.Status == "live" || bv.Status == "superseded"):
		root = base
	case bv != nil && client.Val(bv.Root) != "":
		if root, err = c.VersionFiles(a.ctx, l.Slug, *bv.Root); err != nil {
			var p *client.Problem
			if !errors.As(err, &p) || (p.Status != 404 && p.Status != 410) {
				return err
			}
			root = nil
		}
	case bv != nil:
		// A draft made while nothing was live, as the folder's first push to a drafts-only drop is:
		// it is built on no files at all, not on a version that is gone.
		root = FileList{}
	}
	liveList, err := c.VersionFiles(a.ctx, l.Slug, live.ID)
	if err != nil {
		return err
	}
	tree, err := ScanTree(a.env.Dir, base)
	if err != nil {
		return err
	}
	take, remove, conflicts := Merge(root, liveList, tree.Files, theirs, mine)
	// What a push leaves out, a pull does not write either (section 7.5).
	take, remove, conflicts = keptOut(a.env.Dir, take), keptOut(a.env.Dir, remove), keptOut(a.env.Dir, conflicts)
	if len(conflicts) > 0 {
		msg := "these files changed both here and in v" + strconv.Itoa(live.Version) + ", so nothing was written:\n  " + strings.Join(conflicts, "\n  ") +
			"\nLook at each, then run pull again with --theirs <path> to take the published file or --mine <path> to keep yours."
		if root == nil {
			msg += " The version this folder was started from is no longer kept, so every difference is listed."
		}
		return detailed(conflict("%s", msg), map[string]any{"conflicts": conflicts})
	}
	if err := a.download(c, l.Slug, live.ID, take, remove, liveList); err != nil {
		return err
	}
	// Only now, with the files in place, does the base move.
	if err := WriteLink(a.env.Dir, &Link{Instance: l.Instance, Slug: l.Slug, Base: live.ID}, liveList); err != nil {
		return err
	}
	text := fmt.Sprintf("Pulled v%d of %s: %d files taken, %d removed.", live.Version, l.Slug, len(take), len(remove))
	if !a.json {
		if d := Compare(liveList, mustScan(a.env.Dir, liveList)); !d.Empty() {
			text += " The folder's own changes are now changes on v" + strconv.Itoa(live.Version) + ": look at the site, then dropshelf push --publish."
		}
	}
	a.catchUp(c, l.Slug, versions)
	return a.out(map[string]any{"slug": l.Slug, "base": live.ID, "version": live.Version, "taken": take, "removed": remove}, text)
}

func mustScan(dir string, base FileList) FileList {
	t, err := ScanTree(dir, base)
	if err != nil {
		return base
	}
	return t.Files
}

// download writes a version's files at paths into the folder, and removes the paths in remove. The
// files are fetched into a temporary folder inside .dropshelf/ and checked against the version's
// hashes first, so a failed download changes nothing; then removals go first, emptied folders with
// them, so a path that turned from a file into a folder or back can take its place. Every write goes
// through an os.Root on the folder, so nothing is written outside it; keptOut has already dropped
// every path that runs through a symlink inside it.
func (a *app) download(c *client.Client, slug, deployID string, paths, remove []string, want FileList) error {
	root, err := os.OpenRoot(a.env.Dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(linkDir, 0o755); err != nil {
		return err
	}
	tmp := path.Join(linkDir, fmt.Sprintf("pull-%d", os.Getpid()))
	_ = root.RemoveAll(tmp)
	defer func() { _ = root.RemoveAll(tmp) }()
	need := map[string]bool{}
	for _, p := range paths {
		if !client.SafePath(p) {
			return failure("refusing to write %q, which would leave the folder", p)
		}
		need[p] = true
	}
	var mu sync.Mutex // need is read and written by the parallel fetches
	save := func(p string, r io.Reader) error {
		full := path.Join(tmp, p)
		if err := root.MkdirAll(path.Dir(full), 0o755); err != nil {
			return err
		}
		f, err := root.Create(full)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(f, h), r)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		if ref, ok := want[p]; ok && hex.EncodeToString(h.Sum(nil)) != ref.SHA256 {
			return failure("%s did not arrive as the version lists it; run the command again", p)
		}
		mu.Lock()
		delete(need, p)
		mu.Unlock()
		return nil
	}
	if useArchive(paths, want) {
		// The archive is spooled to a file beside the staged files, not held in memory: a version
		// can be large.
		spool := tmp + ".zip"
		defer func() { _ = root.Remove(spool) }()
		f, err := root.Create(spool)
		if err != nil {
			return err
		}
		rc, err := c.Archive(a.ctx, slug, deployID)
		if err != nil {
			_ = f.Close()
			return err
		}
		size, err := io.Copy(f, rc)
		_ = rc.Close()
		if err != nil {
			_ = f.Close()
			return err
		}
		zr, err := zip.NewReader(f, size)
		if err != nil {
			_ = f.Close()
			return err
		}
		for _, zf := range zr.File {
			if !need[zf.Name] {
				continue
			}
			r, err := zf.Open()
			if err == nil {
				err = save(zf.Name, r)
				_ = r.Close()
			}
			if err != nil {
				_ = f.Close()
				return err
			}
		}
		if err := f.Close(); err != nil {
			return err
		}
	} else {
		// A few files of a large version: each on its own, fetchWorkers at a time; the first
		// failure stops the rest, and nothing staged is moved into the folder.
		g, ctx := errgroup.WithContext(a.ctx)
		g.SetLimit(fetchWorkers)
		for _, p := range paths {
			g.Go(func() error {
				rc, err := c.File(ctx, slug, deployID, p)
				if err != nil {
					return err
				}
				defer func() { _ = rc.Close() }()
				return save(p, rc)
			})
		}
		if err := g.Wait(); err != nil {
			return err
		}
	}
	if len(need) > 0 {
		return failure("the version's archive lacks files it lists; run the command again")
	}
	for _, p := range remove {
		if !client.SafePath(p) {
			continue
		}
		if err := root.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			if root.Remove(d) != nil {
				break // not empty, or not there
			}
		}
	}
	for _, p := range paths {
		if err := root.MkdirAll(path.Dir(p), 0o755); err != nil {
			return err
		}
		if err := root.Rename(path.Join(tmp, p), p); err != nil {
			return err
		}
	}
	return nil
}

// checkout writes a kept version into an empty folder and links it, that version its base.
func (a *app) checkout(args []string) error {
	fs := a.flags("checkout")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 || len(pos) > 2 {
		return usage("checkout takes a version and, optionally, a folder: dropshelf checkout -d <slug> <version> [dir]")
	}
	if len(pos) == 2 {
		// The folder is made when it is missing: checkout writes into an empty one anyway.
		dir := pos[1]
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(a.env.Dir, dir)
		}
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
	}
	if err := a.folderArg(pos[1:]); err != nil {
		return err
	}
	slug := a.drop
	if slug == "" {
		if l, _, err := ReadLink(a.env.Dir); err == nil && l != nil {
			slug = l.Slug
		}
	}
	if slug == "" {
		return usage("name the drop: dropshelf checkout -d <slug> <version>")
	}
	return a.fetchInto(slug, pos[0])
}

// fetchInto writes a version (the live one when version is "") of slug into the empty folder and
// links it.
func (a *app) fetchInto(slug, version string) error {
	if empty, err := holdsNoSite(a.env.Dir); err != nil {
		return err
	} else if !empty {
		return usage("the folder is not empty; checkout and a first pull write into an empty folder")
	}
	c, instance, err := a.client()
	if err != nil {
		return err
	}
	versions, err := c.Versions(a.ctx, slug)
	if err != nil {
		return err
	}
	var v *client.Version
	if version == "" {
		for i := range versions {
			if versions[i].Live {
				v = &versions[i]
			}
		}
		if v == nil {
			return failure("%s has no live version; dropshelf checkout -d %s <version> takes one by number", slug, slug)
		}
	} else if v, err = findVersion(versions, version); err != nil {
		return err
	}
	list, err := c.VersionFiles(a.ctx, slug, v.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(a.env.Dir, linkDir), 0o755); err != nil {
		return err
	}
	paths := make([]string, 0, len(list))
	for p := range list {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if err := a.download(c, slug, v.ID, keptOut(a.env.Dir, paths), nil, list); err != nil {
		_ = os.RemoveAll(filepath.Join(a.env.Dir, linkDir))
		return err
	}
	if err := WriteLink(a.env.Dir, &Link{Instance: instance, Slug: slug, Base: v.ID}, list); err != nil {
		return err
	}
	return a.out(map[string]any{"slug": slug, "version": v.Version, "base": v.ID, "files": len(list)},
		fmt.Sprintf("Wrote v%d of %s (%s, %d files) and linked this folder to it.", v.Version, slug, versionWord(v), len(list)))
}

// holdsNoSite says whether a folder has nothing a push would send and no link: it is empty, or holds
// only what a push leaves out, such as Finder's .DS_Store or a .git folder.
func holdsNoSite(dir string) (bool, error) {
	if _, err := os.Lstat(filepath.Join(dir, linkDir)); err == nil {
		return false, nil
	}
	t, err := ScanTree(dir, nil)
	if err != nil {
		return false, err
	}
	return len(t.Files) == 0, nil
}

// fetchWorkers is how many single files a pull or checkout fetches at once.
const fetchWorkers = 6

// useArchive is whether to fetch the whole version as one archive rather than the needed files one
// by one: when they hold at least half of the version's bytes.
func useArchive(need []string, want FileList) bool {
	if len(need) == 0 {
		return false
	}
	var total, needed int64
	for _, ref := range want {
		total += ref.Size
	}
	for _, p := range need {
		needed += want[p].Size
	}
	return total == 0 || 2*needed >= total
}
