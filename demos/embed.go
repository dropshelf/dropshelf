// Package demos holds the demo drops a first install shows (design 2026-09-29 identity, agent
// discovery and demo sites, Part C): embedded, so the binary is all a chart hook or a Compose
// one-shot needs, and shared with the browser suite and the platform guide's examples, so there is
// one copy of each. dropshelf-server demo install deploys them as the system user below.
package demos

import (
	"archive/zip"
	"bytes"
	"embed"
	"io/fs"
	"sort"
	"strings"
)

// all: keeps demo-signups/_dropshelf/ and demo-issues/_dropshelf/, which a plain pattern skips as it
// skips every name starting with _.
//
//go:embed welcome all-hands photo-wall all:demo-signups all:demo-issues
var files embed.FS

// The system user that owns the demos: keyed by an identity row like the none driver's local user,
// on a domain no provider can issue, and disabled from the moment it is created, so nothing can
// ever act as it (design section 13). Its identity row is also the install marker.
const (
	Subject = "demo|system"
	Email   = "demo@dropshelf.invalid"
	Name    = "dropshelf demo"
)

// Demo is one demo drop.
type Demo struct {
	Slug        string // the drop's name
	Dir         string // the folder under demos/
	Title       string
	NeedsDB     bool // installed only when platform.db.enabled is true
	NeedsAssets bool // installed only when platform.assets.enabled is true
	// NeedsConnectors installs it only when connectors.enabled is true and a demo warehouse is named.
	NeedsConnectors bool
	// NeedsTracker installs it only when connectors.enabled is true and the demo tracker, an MCP
	// server that asks nobody to sign in, is named.
	NeedsTracker bool
	// Docs are written to the drop's database as its owner once it is live, so only the owner, an
	// editor or an admin can change them.
	Docs []Doc
}

// Doc is one document a demo starts with.
type Doc struct {
	Collection, ID string
	Data           string // a JSON object
}

// All is every demo, in install order. The slugs carry the demo- prefix so they are recognisable in
// a drop list and unlikely to be names a member wanted.
var All = []Demo{
	{Slug: "demo-welcome", Dir: "welcome", Title: "Welcome"},
	{Slug: "demo-all-hands", Dir: "all-hands", Title: "All-hands Q&A", NeedsDB: true},
	{Slug: "demo-photo-wall", Dir: "photo-wall", Title: "Photo wall", NeedsDB: true, NeedsAssets: true,
		Docs: []Doc{{Collection: "board", ID: "title", Data: `{"title":"Our photo wall"}`}}},
	{Slug: "demo-signups", Dir: "demo-signups", Title: "Signups by channel", NeedsConnectors: true},
	{Slug: "demo-issues", Dir: "demo-issues", Title: "Issues", NeedsTracker: true},
}

// Zip is the demo folder's contents, index.html at the top, as POST /api/v1/drops takes it. Entries
// are written in name order, so the archive and the deploy's inspection of it are the same on every
// run.
func Zip(d Demo) ([]byte, error) {
	var names []string
	err := fs.WalkDir(files, d.Dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range names {
		b, err := files.ReadFile(p)
		if err != nil {
			return nil, err
		}
		w, err := zw.Create(strings.TrimPrefix(p, d.Dir+"/"))
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(b); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
