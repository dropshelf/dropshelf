package api

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"sort"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/store"
)

// Reading a version's files (design 2026-11-11 section 6.7): the owner, editors and admins list a
// version, fetch one file, or take the whole version as a zip. The bytes are always an attachment
// in a sandbox, so the control plane origin never renders anything a drop holds.

// VersionFileRepr is one file of a version.
type VersionFileRepr struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
	Reserved    bool   `json:"reserved,omitempty"`
}

// versionManifest resolves the version in the path for a caller who edits the drop: a finished
// version of this drop whose files are kept. A version of another drop, or one that is not finished,
// is a 404; a purged one is 410.
func (h *handlers) versionManifest(w http.ResponseWriter, r *http.Request) (*store.Drop, *store.Deploy, *deploy.Manifest, bool) {
	drop, ok := h.editedDrop(w, r)
	if !ok {
		return nil, nil, nil, false
	}
	d, err := h.Store.Deploys().Get(r.Context(), r.PathValue("id"))
	if err == nil && (d.DropID != drop.ID || (d.Status != store.DeployReady && d.Status != store.DeployLive && d.Status != store.DeploySuperseded)) {
		err = store.ErrNotFound
	}
	if err != nil {
		writeErr(w, r, err)
		return nil, nil, nil, false
	}
	gone := func() {
		WriteProblem(w, r, http.StatusGone, "Version gone", "That version's files are no longer kept.")
	}
	if d.PurgedAt != nil || d.PurgingAt != nil {
		gone()
		return nil, nil, nil, false
	}
	m, err := deploy.ReadManifest(r.Context(), h.Deploys.Blob, drop.ID, d.ID)
	if errors.Is(err, blob.ErrNotFound) {
		gone()
		return nil, nil, nil, false
	}
	if err != nil {
		writeErr(w, r, err)
		return nil, nil, nil, false
	}
	return drop, d, m, true
}

func sortedPaths(m *deploy.Manifest) []string {
	paths := make([]string, 0, len(m.Files))
	for p := range m.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// attachment sets the headers every byte route answers with.
func attachment(w http.ResponseWriter, contentType, filename string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
}

func (h *handlers) listVersionFiles(w http.ResponseWriter, r *http.Request) {
	_, _, m, ok := h.versionManifest(w, r)
	if !ok {
		return
	}
	out := PageRepr[VersionFileRepr]{Items: make([]VersionFileRepr, 0, len(m.Files))}
	for _, p := range sortedPaths(m) {
		f := m.Files[p]
		out.Items = append(out.Items, VersionFileRepr{Path: p, Size: f.Size, SHA256: f.SHA256, ContentType: f.ContentType, Reserved: f.Reserved})
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handlers) getVersionFile(w http.ResponseWriter, r *http.Request) {
	drop, d, m, ok := h.versionManifest(w, r)
	if !ok {
		return
	}
	p := r.PathValue("path")
	f, ok := m.Files[p]
	if !ok {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "That version has no such file.")
		return
	}
	o, err := h.Deploys.Blob.Get(r.Context(), deploy.ObjectKey(drop.ID, d.ID, p), blob.GetOptions{})
	if errors.Is(err, blob.ErrNotFound) {
		// Pruned between the manifest read and this one.
		WriteProblem(w, r, http.StatusGone, "Version gone", "That version's files are no longer kept.")
		return
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	defer func() { _ = o.Body.Close() }()
	attachment(w, "application/octet-stream", path.Base(p))
	w.Header().Set("Content-Length", fmt.Sprint(f.Size))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, o.Body)
}

// getVersionArchive streams the version as a zip, every file in path order, straight to the
// response. Once the first byte is sent a failure can only cut the stream short, which the client's
// zip reader then refuses.
func (h *handlers) getVersionArchive(w http.ResponseWriter, r *http.Request) {
	drop, d, m, ok := h.versionManifest(w, r)
	if !ok {
		return
	}
	attachment(w, "application/zip", fmt.Sprintf("%s-v%d.zip", drop.Slug, d.Version))
	w.WriteHeader(http.StatusOK)
	zw := zip.NewWriter(w)
	for _, p := range sortedPaths(m) {
		if err := h.archiveOne(r, zw, deploy.ObjectKey(drop.ID, d.ID, p), p); err != nil {
			if r.Context().Err() == nil {
				h.logger().Warn("version archive cut short", "drop", drop.Slug, "deploy", d.ID, "path", p, "error", err)
			}
			// Abort the response, so the client sees a broken transfer rather than a short zip that
			// ended cleanly.
			panic(http.ErrAbortHandler)
		}
	}
	_ = zw.Close()
}

func (h *handlers) archiveOne(r *http.Request, zw *zip.Writer, key, p string) error {
	o, err := h.Deploys.Blob.Get(r.Context(), key, blob.GetOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = o.Body.Close() }()
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: p, Method: zip.Deflate})
	if err != nil {
		return err
	}
	_, err = io.Copy(fw, o.Body)
	return err
}
