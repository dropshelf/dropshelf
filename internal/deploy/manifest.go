// Package deploy turns an uploaded zip into an immutable deploy (spec section 9.1).
package deploy

import "github.com/dropshelf/dropshelf/internal/blob"

// ReservedPrefix is never accepted in uploads and never served.
const ReservedPrefix = "_dropshelf/"

type FileEntry struct {
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
}

type Manifest struct {
	Version    int                  `json:"version"`
	DeployID   string               `json:"deployId"`
	FileCount  int                  `json:"fileCount"`
	TotalBytes int64                `json:"totalBytes"`
	Files      map[string]FileEntry `json:"files"`
	Warnings   []string             `json:"warnings,omitempty"`
	// Title and Description are what the root index.html says about itself (PageMeta), kept with
	// the version so a later reader (the backfill, a listing) need not open the page again. Empty
	// when there is no index.html or it says nothing.
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// Lookup returns the entry for an exact path.
func (m *Manifest) Lookup(path string) (FileEntry, bool) {
	e, ok := m.Files[path]
	return e, ok
}

func DropPrefix(dropID string) string { return "drops/" + dropID + "/" }

// AssetKey is where an uploaded asset lives (design 2026-10-04 section 15). Deploy ids are ULIDs, so
// "_assets" cannot collide with a deploy prefix, and the purge's DeleteDropObjects takes it with the drop.
func AssetKey(dropID, assetID string) string         { return DropPrefix(dropID) + "_assets/" + assetID }
func DeployPrefix(dropID, deployID string) string    { return DropPrefix(dropID) + deployID + "/" }
func ObjectKey(dropID, deployID, path string) string { return DeployPrefix(dropID, deployID) + path }
func ManifestKey(dropID, deployID string) string {
	return ObjectKey(dropID, deployID, ReservedPrefix+"manifest.json")
}

// maxPathBytes leaves room for "drops/<26>/<26>/" inside blob.MaxKeyBytes. Identifiers are ULIDs as
// 26 characters of text, so the prefix an entry path has to live inside is a fixed 60 bytes.
const maxPathBytes = blob.MaxKeyBytes - len("drops/") - 26 - 1 - 26 - 1
