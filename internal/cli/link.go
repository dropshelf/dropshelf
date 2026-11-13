package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dropshelf/dropshelf/internal/client"
)

// A folder is linked to a drop by .dropshelf/ (design 2026-11-11 section 7.1), as a Git checkout
// holds its HEAD: link.json names the instance, the drop and the base version; base.json is that
// version's file list, which is how the CLI knows what the folder changed since.

// linkDir is the folder's link directory.
const linkDir = ".dropshelf"

// Link is a folder's link to a drop. Base is the version the folder last pushed or pulled, "" before
// the first.
type Link struct {
	Instance string `json:"instance"`
	Slug     string `json:"slug"`
	Base     string `json:"base,omitempty"`
}

// baseList is base.json: the base version's id and its file list.
type baseList struct {
	Base  string   `json:"base"`
	Files FileList `json:"files"`
}

// FileList and FileRef are a version's files by path.
type (
	FileList = client.FileList
	FileRef  = client.FileRef
)

// ReadLink reads a folder's link and base file list; (nil, nil, nil) when it is not linked.
func ReadLink(dir string) (*Link, FileList, error) {
	b, err := os.ReadFile(filepath.Join(dir, linkDir, "link.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var l Link
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, nil, failure("%s/link.json is not readable (%v); dropshelf unlink removes the link, and dropshelf link <slug> --force replaces it", linkDir, err)
	}
	var bl baseList
	b, err = os.ReadFile(filepath.Join(dir, linkDir, "base.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		if l.Base != "" {
			return nil, nil, failure("%s/base.json is missing, so this folder's changes cannot be told; %s", linkDir, relink(l.Slug))
		}
		return &l, FileList{}, nil
	case err != nil:
		return nil, nil, err
	}
	if err := json.Unmarshal(b, &bl); err != nil {
		return nil, nil, failure("%s/base.json is not readable (%v); %s", linkDir, err, relink(l.Slug))
	}
	// The list names the version it is the list of, so a write interrupted between the two files
	// is found rather than read as another version's list.
	if bl.Base != l.Base {
		return nil, nil, failure("%s/base.json is the list of another version than the link's base; %s", linkDir, relink(l.Slug))
	}
	if bl.Files == nil {
		bl.Files = FileList{}
	}
	return &l, bl.Files, nil
}

// relink is the repair for a link whose base list cannot be read: a pull reads the link as well, so
// only a new link runs, on the live version, after which status shows what the folder changed.
func relink(slug string) string {
	return fmt.Sprintf("dropshelf link %s --force links the folder again, its base the live version", slug)
}

// linkInstance is the instance a link names, read on its own: a link whose base list is broken
// still names where to link again.
func linkInstance(dir string) string {
	var l Link
	if b, err := os.ReadFile(filepath.Join(dir, linkDir, "link.json")); err == nil && json.Unmarshal(b, &l) == nil {
		return l.Instance
	}
	return ""
}

// WriteLink writes a folder's link and base file list, each atomically: a temporary file, then a
// rename, so an interrupted write leaves the old one. The file list goes first, so a link never
// names a base whose list is missing.
func WriteLink(dir string, l *Link, base FileList) error {
	d := filepath.Join(dir, linkDir)
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	if base == nil {
		base = FileList{}
	}
	if err := writeAtomic(filepath.Join(d, "base.json"), baseList{Base: l.Base, Files: base}); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(d, "link.json"), l)
}

func writeAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(append(b, '\n'))
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp)
		return errors.Join(werr, cerr)
	}
	return os.Rename(tmp, path)
}

func init() {
	folderLinkHook = func(a *app) (*Link, error) {
		if a.replacingLink {
			// The link being replaced cannot be read whole: only the instance it names counts, and
			// it counts as the link's, never as one the person named.
			if inst := linkInstance(a.env.Dir); inst != "" {
				return &Link{Instance: inst}, nil
			}
			return nil, nil
		}
		l, _, err := ReadLink(a.env.Dir)
		return l, err
	}
	commands["link"] = command{(*app).link, "link this folder to a drop: link <slug>"}
	commands["unlink"] = command{(*app).unlink, "remove this folder's link"}
}

// link links the folder to a drop, its base the live version, which the caller must be able to edit.
func (a *app) link(args []string) error {
	fs := a.flags("link")
	force := fs.Bool("force", false, "replace this folder's link, and with it its base")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("link takes the drop's slug: dropshelf link <slug>")
	}
	l, _, err := ReadLink(a.env.Dir)
	if (l != nil || err != nil) && !*force {
		// A new link would make the folder's old files read as edits on the live version, which a
		// push --publish would then put over what was published since.
		return usage("this folder is already linked; dropshelf pull brings it up to date, and link --force replaces the link")
	}
	// A link being replaced that cannot be read decides nothing but the instance it names.
	a.replacingLink = err != nil
	slug := pos[0]
	c, instance, err := a.client()
	if err != nil {
		return err
	}
	d, err := c.Drop(a.ctx, slug)
	if err != nil {
		return err
	}
	if d.CurrentDeploy != nil && l == nil && !a.replacingLink {
		// An empty folder takes the live files: left empty, it would read as every file removed, and
		// its next push would take them off the drop.
		if empty, err := holdsNoSite(a.env.Dir); err != nil {
			return err
		} else if empty {
			return a.fetchInto(d.Slug, "")
		}
	}
	l = &Link{Instance: instance, Slug: d.Slug}
	base := FileList{}
	if d.CurrentDeploy != nil {
		l.Base = d.CurrentDeploy.ID
		// The file list is for those who may edit the drop, which is what linking is for.
		if base, err = c.VersionFiles(a.ctx, d.Slug, l.Base); err != nil {
			return err
		}
	}
	if err := WriteLink(a.env.Dir, l, base); err != nil {
		return err
	}
	msg := fmt.Sprintf("Linked this folder to %s on %s.", d.Slug, instance)
	if d.CurrentDeploy != nil {
		msg += fmt.Sprintf(" Its base is v%d, the live version; dropshelf status shows how this folder differs from it.", d.CurrentDeploy.Version)
	}
	return a.out(l, msg)
}

func (a *app) unlink(args []string) error {
	fs := a.flags("unlink")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	l, _, err := ReadLink(a.env.Dir)
	if err != nil {
		// A link that cannot be read is still removed: that is the repair the error names.
		if err := os.RemoveAll(filepath.Join(a.env.Dir, linkDir)); err != nil {
			return err
		}
		return a.out(map[string]any{"unlinked": true}, "Removed this folder's link, which could not be read.")
	}
	if l == nil {
		return a.out(map[string]any{"unlinked": false}, "This folder is not linked.")
	}
	if err := os.RemoveAll(filepath.Join(a.env.Dir, linkDir)); err != nil {
		return err
	}
	return a.out(map[string]any{"unlinked": true, "slug": l.Slug}, "Unlinked this folder from "+l.Slug+".")
}
