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

func init() { RegisterFeature(Feature{Name: "assets"}) }

// assetDeleteTimeout bounds the object delete after a file's row is released, which runs on past a
// client that hangs up.
const assetDeleteTimeout = 30 * time.Second

// AssetRepr is one file a drop's visitor uploaded, as the drop host answers it: url is the drop-host
// path, relative to the drop's address.
type AssetRepr struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Size      int64     `json:"size"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// DropAssetsRepr is a page of a drop's files and the drop's usage against its effective caps, for the
// Assets panel (design 2026-10-04 section 19).
type DropAssetsRepr struct {
	Items []AssetRepr    `json:"items"`
	Next  *string        `json:"next"`
	Usage AssetUsageRepr `json:"usage"`
}

type AssetUsageRepr struct {
	UsedBytes    int64 `json:"usedBytes"`
	MaxBytes     int64 `json:"maxBytes"`
	MaxFileBytes int64 `json:"maxFileBytes"`
}

// assetsDrop is editedDrop behind the switch.
func (h *handlers) assetsDrop(w http.ResponseWriter, r *http.Request) (*store.Drop, bool) {
	if !h.Instance.Platform.Assets.Enabled {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "this instance does not enable uploaded assets")
		return nil, false
	}
	return h.editedDrop(w, r)
}

func (h *handlers) listDropAssets(w http.ResponseWriter, r *http.Request) {
	drop, ok := h.assetsDrop(w, r)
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
	page, err := h.Store.Assets().List(r.Context(), drop.ID, store.AssetQuery{Limit: limit, After: r.URL.Query().Get("after")})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	used, err := h.Store.Assets().Usage(r.Context(), drop.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	e, err := limits.For(r.Context(), h.Store, drop.ID, h.limitDefaults())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := DropAssetsRepr{Items: make([]AssetRepr, 0, len(page.Items)), Usage: AssetUsageRepr{UsedBytes: used, MaxBytes: e.MaxAssetBytes, MaxFileBytes: e.MaxAssetSize}}
	for _, f := range page.Items {
		out.Items = append(out.Items, AssetRepr{ID: f.ID, URL: "/_dropshelf/assets/" + f.ID, Name: f.Name, Type: f.ContentType,
			Size: f.Size, CreatedBy: f.CreatedBy, CreatedAt: f.CreatedAt.UTC()})
	}
	if page.Next != "" {
		out.Next = &page.Next
	}
	writeJSON(w, http.StatusOK, out)
}

// deleteDropAsset removes a file in the drop host's order: the row and its bytes first, then the
// object on a context the client cannot cancel. A failure in between leaves an object no row points
// at, which the drop's purge removes, never a listed file without bytes.
func (h *handlers) deleteDropAsset(w http.ResponseWriter, r *http.Request) {
	drop, ok := h.assetsDrop(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	f, err := h.Store.Assets().Get(r.Context(), drop.ID, id)
	if err == nil && f.Status != store.AssetReady {
		err = store.ErrNotFound
	}
	if err == nil {
		err = h.Store.Assets().Release(r.Context(), drop.ID, id)
	}
	if errors.Is(err, store.ErrNotFound) {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "No asset with this id on this drop.")
		return
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), assetDeleteTimeout)
	defer cancel()
	if err := h.Blob.Delete(ctx, []string{deploy.AssetKey(drop.ID, id)}); err != nil {
		h.logger().Warn("deleted file's object could not be deleted; the drop's purge will", "slug", drop.Slug, "file", id, "error", err)
	}
	h.dropEvent(r, "drop.asset.delete", drop, drop.Slug, map[string]any{"asset": id, "name": f.Name, "size": f.Size})
	w.WriteHeader(http.StatusNoContent)
}
