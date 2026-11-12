package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dropshelf/dropshelf/internal/client"
)

// dropshelf assets (design 2026-11-11 section 7.8): what a drop's visitors uploaded.

func init() {
	commands["assets"] = command{(*app).assets, "a drop's uploaded assets: assets [get <id> [-o PATH] | pull [-o DIR] | rm <id>... --yes]"}
}

func (a *app) assets(args []string) error {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "get":
			return a.assetsGet(args[1:])
		case "pull":
			return a.assetsPull(args[1:])
		case "rm":
			return a.assetsRm(args[1:])
		}
		return usage("unknown assets command %q: assets, assets get <id>, assets pull, assets rm <id>... --yes", args[0])
	}
	fs := a.flags("assets")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	list, usage, err := c.Assets(a.ctx, slug)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, x := range list {
		rows = append(rows, []string{x.ID, x.Name, x.Type, fmt.Sprint(x.Size), x.CreatedBy, ago(a.env.Now(), x.CreatedAt)})
	}
	if list == nil {
		list = []client.Asset{}
	}
	text := table([]string{"ID", "NAME", "TYPE", "SIZE", "BY", "AGE"}, rows)
	if usage != nil {
		text += fmt.Sprintf("Using %d of %d bytes; one asset may be at most %d bytes.\n", usage.UsedBytes, usage.MaxBytes, usage.MaxFileBytes)
	}
	return a.out(map[string]any{"items": list, "usage": usage}, text)
}

// assetSource is the client, the drop's address and its assets.
func (a *app) assetSource() (*client.Client, string, []client.Asset, error) {
	c, slug, err := a.dbClient()
	if err != nil {
		return nil, "", nil, err
	}
	d, err := c.Drop(a.ctx, slug)
	if err != nil {
		return nil, "", nil, err
	}
	list, _, err := c.Assets(a.ctx, slug)
	return c, d.URL, list, err
}

// saveAsset writes one asset's bytes, from the drop's own host, to path.
func (a *app) saveAsset(c *client.Client, dropURL string, x client.Asset, path string) error {
	rc, err := c.AssetBytes(a.ctx, dropURL, x.URL)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, rc)
	return errors.Join(err, f.Close())
}

func (a *app) abs(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(a.env.Dir, p)
}

func (a *app) assetsGet(args []string) error {
	fs := a.flags("assets get")
	out := fs.String("o", "", "where to write it; the asset's name when omitted, - for stdout")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usage("assets get takes an asset id")
	}
	c, dropURL, list, err := a.assetSource()
	if err != nil {
		return err
	}
	for _, x := range list {
		if x.ID != pos[0] {
			continue
		}
		if *out == "-" {
			rc, err := c.AssetBytes(a.ctx, dropURL, x.URL)
			if err != nil {
				return err
			}
			defer func() { _ = rc.Close() }()
			_, err = io.Copy(a.env.Stdout, rc)
			return err
		}
		path := *out
		if path == "" {
			path = filepath.Base(x.Name)
		}
		if err := a.saveAsset(c, dropURL, x, a.abs(path)); err != nil {
			return err
		}
		return a.out(map[string]any{"id": x.ID, "path": a.abs(path)}, "Wrote "+path+".")
	}
	return failure("no asset %s on this drop", pos[0])
}

func (a *app) assetsPull(args []string) error {
	fs := a.flags("assets pull")
	out := fs.String("o", "assets", "the folder to write into")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, dropURL, list, err := a.assetSource()
	if err != nil {
		return err
	}
	dir := a.abs(*out)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, x := range list {
		// The id first, so two assets with one name do not overwrite each other.
		name := x.ID + "-" + filepath.Base(x.Name)
		if err := a.saveAsset(c, dropURL, x, filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("%s: %w", x.ID, err)
		}
	}
	return a.out(map[string]any{"dir": dir, "count": len(list)}, fmt.Sprintf("Wrote %d assets to %s.", len(list), dir))
}

func (a *app) assetsRm(args []string) error {
	fs := a.flags("assets rm")
	yes := fs.Bool("yes", false, "really delete them")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return usage("assets rm takes asset ids")
	}
	if !*yes {
		return usage("assets rm deletes %d uploaded assets for good; run it again with --yes", len(pos))
	}
	c, slug, err := a.dbClient()
	if err != nil {
		return err
	}
	for _, id := range pos {
		if err := c.DeleteAsset(a.ctx, slug, id); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
	}
	return a.out(map[string]any{"deleted": pos}, fmt.Sprintf("Deleted %d assets.", len(pos)))
}
