package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

func init() { RegisterFeature(Feature{Name: "files"}) }

// fileDeleteTimeout bounds the object delete after a file's row is released, which runs on past a
// client that hangs up.
const fileDeleteTimeout = 30 * time.Second

// FileRepr is one file a drop's visitor uploaded, as the drop host answers it: url is the drop-host
// path, relative to the drop's address.
type FileRepr struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Size      int64     `json:"size"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// DropFilesRepr is a page of a drop's files and the drop's usage against its effective caps, for the
// Files panel (design 2026-10-04 section 19).
type DropFilesRepr struct {
	Items []FileRepr    `json:"items"`
	Next  *string       `json:"next"`
	Usage FileUsageRepr `json:"usage"`
}

type FileUsageRepr struct {
	UsedBytes    int64 `json:"usedBytes"`
	MaxBytes     int64 `json:"maxBytes"`
	MaxFileBytes int64 `json:"maxFileBytes"`
}

// filesDrop is editedDrop behind the switch.
func (h *handlers) filesDrop(w http.ResponseWriter, r *http.Request) (*store.Drop, bool) {
	if !h.Instance.Platform.Files.Enabled {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "this instance does not enable file uploads")
		return nil, false
	}
	return h.editedDrop(w, r)
}

func (h *handlers) listDropFiles(w http.ResponseWriter, r *http.Request) {
	drop, ok := h.filesDrop(w, r)
	if !ok {
		return
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			WriteProblem(w, r, http.StatusBadRequest, "Bad limit", "limit is a whole number from 1 to 100.")
			return
		}
		limit = n
	}
	page, err := h.Store.Files().List(r.Context(), drop.ID, store.FileQuery{Limit: limit, After: r.URL.Query().Get("after")})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	used, err := h.Store.Files().Usage(r.Context(), drop.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	e, err := limits.For(r.Context(), h.Store, drop.ID, h.limitDefaults())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := DropFilesRepr{Items: make([]FileRepr, 0, len(page.Items)), Usage: FileUsageRepr{UsedBytes: used, MaxBytes: e.MaxFileBytes, MaxFileBytes: e.MaxFileSize}}
	for _, f := range page.Items {
		out.Items = append(out.Items, FileRepr{ID: f.ID, URL: "/_dropshelf/files/" + f.ID, Name: f.Name, Type: f.ContentType,
			Size: f.Size, CreatedBy: f.CreatedBy, CreatedAt: f.CreatedAt.UTC()})
	}
	if page.Next != "" {
		out.Next = &page.Next
	}
	writeJSON(w, http.StatusOK, out)
}

// deleteDropFile removes a file in the drop host's order: the row and its bytes first, then the
// object on a context the client cannot cancel. A failure in between leaves an object no row points
// at, which the drop's purge removes, never a listed file without bytes.
func (h *handlers) deleteDropFile(w http.ResponseWriter, r *http.Request) {
	drop, ok := h.filesDrop(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	f, err := h.Store.Files().Get(r.Context(), drop.ID, id)
	if err == nil && f.Status != store.FileReady {
		err = store.ErrNotFound
	}
	if err == nil {
		err = h.Store.Files().Release(r.Context(), drop.ID, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "No file with this id on this drop.")
		return
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), fileDeleteTimeout)
	defer cancel()
	if err := h.Blob.Delete(ctx, []string{deploy.FileKey(drop.ID, id)}); err != nil {
		h.logger().Warn("deleted file's object could not be deleted; the drop's purge will", "slug", drop.Slug, "file", id, "error", err)
	}
	h.dropEvent(r, "drop.file.delete", drop, drop.Slug, map[string]any{"file": id, "name": f.Name, "size": f.Size})
	w.WriteHeader(http.StatusNoContent)
}
