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
		return nil, nil, fmt.Errorf("%s/link.json is not readable: %w", linkDir, err)
	}
	var bl baseList
	b, err = os.ReadFile(filepath.Join(dir, linkDir, "base.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		if l.Base != "" {
			return nil, nil, failure("%s/base.json is missing, so this folder's changes cannot be told; run dropshelf pull", linkDir)
		}
		return &l, FileList{}, nil
	case err != nil:
		return nil, nil, err
	}
	if err := json.Unmarshal(b, &bl); err != nil {
		return nil, nil, fmt.Errorf("%s/base.json is not readable: %w", linkDir, err)
	}
	// The list names the version it is the list of, so a write interrupted between the two files
	// is found rather than read as another version's list.
	if bl.Base != l.Base {
		return nil, nil, failure("%s/base.json is the list of another version than the link's base; run dropshelf pull", linkDir)
	}
	if bl.Files == nil {
		bl.Files = FileList{}
	}
	return &l, bl.Files, nil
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
	if l, _, err := ReadLink(a.env.Dir); (l != nil || err != nil) && !*force {
		// A new link would make the folder's old files read as edits on the live version, which a
		// push --publish would then put over what was published since.
		return usage("this folder is already linked; dropshelf pull brings it up to date, and link --force replaces the link")
	}
	slug := pos[0]
	c, instance, err := a.client()
	if err != nil {
		return err
	}
	d, err := c.Drop(a.ctx, slug)
	if err != nil {
		return err
	}
	l := &Link{Instance: instance, Slug: d.Slug}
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
		return err
	}
	if l == nil {
		return a.out(map[string]any{"unlinked": false}, "This folder is not linked.")
	}
	if err := os.RemoveAll(filepath.Join(a.env.Dir, linkDir)); err != nil {
		return err
	}
	return a.out(map[string]any{"unlinked": true, "slug": l.Slug}, "Unlinked this folder from "+l.Slug+".")
}
