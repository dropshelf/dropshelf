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
}

// Lookup returns the entry for an exact path.
func (m *Manifest) Lookup(path string) (FileEntry, bool) {
	e, ok := m.Files[path]
	return e, ok
}

func SitePrefix(siteID string) string                { return "sites/" + siteID + "/" }
func DeployPrefix(siteID, deployID string) string    { return SitePrefix(siteID) + deployID + "/" }
func ObjectKey(siteID, deployID, path string) string { return DeployPrefix(siteID, deployID) + path }
func ManifestKey(siteID, deployID string) string {
	return ObjectKey(siteID, deployID, ReservedPrefix+"manifest.json")
}

// maxPathBytes leaves room for "sites/<26>/<26>/" inside blob.MaxKeyBytes. Identifiers are ULIDs as
// 26 characters of text, so the prefix an entry path has to live inside is a fixed 60 bytes.
const maxPathBytes = blob.MaxKeyBytes - len("sites/") - 26 - 1 - 26 - 1
