package cli

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dropshelf/dropshelf/internal/client"
)

// publish, pull and checkout (design 2026-11-11 section 7.4).

func init() {
	commands["publish"] = command{(*app).publishCmd, "make a version live: publish [version] [--force]; no version is this folder's last push"}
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
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return usage("publish takes at most one version")
	}
	slug, l, _, err := a.target()
	if err != nil {
		return err
	}
	c, _, err := a.client()
	if err != nil {
		return err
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
		if v.Status != "ready" {
			return a.out(map[string]any{"slug": slug, "version": v.Version, "live": v.Live},
				fmt.Sprintf("The folder's last push, v%d, is %s; there is no draft to publish.", v.Version, versionWord(v)))
		}
	}
	if v.Live {
		return a.out(map[string]any{"slug": slug, "version": v.Version, "live": true}, fmt.Sprintf("v%d of %s is already live.", v.Version, slug))
	}
	d, err := c.Publish(a.ctx, slug, v.ID, *force)
	if r := client.RefusalOf(err); r != nil {
		_ = a.out(map[string]any{"refused": r}, "")
		return conflict("v%d of %s was not published: %s Run dropshelf pull, look at the result, then dropshelf push --publish; or publish --force to replace it.",
			v.Version, slug, a.refusalLines(r))
	}
	if err != nil {
		return err
	}
	return a.out(map[string]any{"slug": slug, "version": v.Version, "url": d.URL}, fmt.Sprintf("v%d of %s is live at %s.", v.Version, slug, d.URL))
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
		return a.out(map[string]any{"slug": l.Slug, "pulled": false}, l.Slug+" has no live version; there is nothing to pull.")
	}
	if l.Base == live.ID {
		return a.out(map[string]any{"slug": l.Slug, "pulled": false}, "Already up to date with v"+strconv.Itoa(live.Version)+".")
	}
	// The root's file list: base.json when the base is or was live, else the root's, from the server.
	var root FileList
	switch {
	case bv != nil && (bv.Status == "live" || bv.Status == "superseded"):
		root = base
	case bv != nil && bv.Root != "":
		if root, err = c.VersionFiles(a.ctx, l.Slug, bv.Root); err != nil {
			var p *client.Problem
			if !errors.As(err, &p) || (p.Status != 404 && p.Status != 410) {
				return err
			}
			root = nil
		}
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
	if len(conflicts) > 0 {
		_ = a.out(map[string]any{"conflicts": conflicts}, "")
		msg := "these files changed both here and in v" + strconv.Itoa(live.Version) + ", so nothing was written:\n  " + strings.Join(conflicts, "\n  ") +
			"\nLook at each, then run pull again with --theirs <path> to take the published file or --mine <path> to keep yours."
		if root == nil {
			msg += " The version this folder was started from is no longer kept, so every difference is listed."
		}
		return conflict("%s", msg)
	}
	if err := a.download(c, l.Slug, live.ID, take); err != nil {
		return err
	}
	for _, p := range remove {
		if err := os.Remove(filepath.Join(a.env.Dir, filepath.FromSlash(p))); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	// Only now, with the files in place, does the base move.
	if err := WriteLink(a.env.Dir, &Link{Instance: l.Instance, Slug: l.Slug, Base: live.ID}, liveList); err != nil {
		return err
	}
	text := fmt.Sprintf("Pulled v%d of %s: %d files taken, %d removed.", live.Version, l.Slug, len(take), len(remove))
	if d := Compare(liveList, mustScan(a.env.Dir, liveList)); !d.Empty() {
		text += " The folder's own changes are now changes on v" + strconv.Itoa(live.Version) + ": look at the site, then dropshelf push --publish."
	}
	return a.out(map[string]any{"slug": l.Slug, "base": live.ID, "version": live.Version, "taken": take, "removed": remove}, text)
}

func mustScan(dir string, base FileList) FileList {
	t, err := ScanTree(dir, base)
	if err != nil {
		return base
	}
	return t.Files
}

// download writes a version's files at paths into the folder: first into a temporary folder inside
// .dropshelf/, then moved into place, so a failed download leaves the folder as it was.
func (a *app) download(c *client.Client, slug, deployID string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	tmp, err := os.MkdirTemp(filepath.Join(a.env.Dir, linkDir), "pull-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
	}
	save := func(p string, r io.Reader) error {
		full := filepath.Join(tmp, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		f, err := os.Create(full)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		return errors.Join(err, f.Close())
	}
	if len(paths) > zipAbove {
		rc, err := c.Archive(a.ctx, slug, deployID)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return err
		}
		for _, f := range zr.File {
			if !want[f.Name] {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return err
			}
			err = save(f.Name, r)
			_ = r.Close()
			if err != nil {
				return err
			}
		}
	} else {
		for _, p := range paths {
			rc, err := c.File(a.ctx, slug, deployID, p)
			if err != nil {
				return err
			}
			err = save(p, rc)
			_ = rc.Close()
			if err != nil {
				return err
			}
		}
	}
	for _, p := range paths {
		dst := filepath.Join(a.env.Dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(tmp, filepath.FromSlash(p)), dst); err != nil {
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
	entries, err := os.ReadDir(a.env.Dir)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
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
	if err := a.download(c, slug, v.ID, paths); err != nil {
		_ = os.RemoveAll(filepath.Join(a.env.Dir, linkDir))
		return err
	}
	if err := WriteLink(a.env.Dir, &Link{Instance: instance, Slug: slug, Base: v.ID}, list); err != nil {
		return err
	}
	return a.out(map[string]any{"slug": slug, "version": v.Version, "base": v.ID, "files": len(list)},
		fmt.Sprintf("Wrote v%d of %s (%s, %d files) and linked this folder to it.", v.Version, slug, versionWord(v), len(list)))
}
