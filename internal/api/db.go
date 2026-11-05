package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

func init() { RegisterFeature(Feature{Name: "db"}) }

var collectionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// DropDBRepr is what the owner's Data card shows: totals against the limits and a row per
// collection (design section 10).
type DropDBRepr struct {
	Docs        int                   `json:"docs"`
	Bytes       int64                 `json:"bytes"`
	Limits      *PlatformDBLimitsRepr `json:"limits"`
	Collections []CollectionRepr      `json:"collections"`
}

type CollectionRepr struct {
	Name  string `json:"name"`
	Docs  int    `json:"docs"`
	Bytes int64  `json:"bytes"`
}

// dbDrop is editedDrop behind the switch and, when a collection is named, its check.
func (h *handlers) dbDrop(w http.ResponseWriter, r *http.Request, withCollection bool) (*store.Drop, string, bool) {
	if !h.Instance.Platform.DB.Enabled {
		WriteProblem(w, r, http.StatusNotFound, "Not found", "this instance does not enable the drop database")
		return nil, "", false
	}
	drop, ok := h.editedDrop(w, r)
	if !ok {
		return nil, "", false
	}
	c := ""
	if withCollection {
		c = r.PathValue("collection")
		if !collectionPattern.MatchString(c) {
			WriteProblem(w, r, http.StatusBadRequest, "Invalid collection", "A collection is 1 to 64 lowercase letters, digits, hyphens and underscores, not starting with _.")
			return nil, "", false
		}
	}
	return drop, c, true
}

func (h *handlers) dropDB(w http.ResponseWriter, r *http.Request) {
	drop, _, ok := h.dbDrop(w, r, false)
	if !ok {
		return
	}
	usage, err := h.Store.Docs().Usage(r.Context(), drop.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	stats, err := h.Store.Docs().Collections(r.Context(), drop.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// The drop's effective byte cap, so the card shows what the drop is held to.
	lim := h.Instance.Platform.DB.Limits
	if lim != nil {
		e, err := limits.For(r.Context(), h.Store, drop.ID, h.limitDefaults())
		if err != nil {
			writeErr(w, r, err)
			return
		}
		own := *lim
		own.MaxBytesPerDrop = e.MaxDocBytes
		lim = &own
	}
	out := DropDBRepr{Docs: usage.Docs, Bytes: usage.Bytes, Limits: lim, Collections: make([]CollectionRepr, 0, len(stats))}
	for _, s := range stats {
		out.Collections = append(out.Collections, CollectionRepr{Name: s.Name, Docs: s.Docs, Bytes: s.Bytes})
	}
	writeJSON(w, http.StatusOK, out)
}

// exportWriteGrace is how long one line of an export may take to leave: a download that stops
// being read fails its write inside it, which ends the export.
const exportWriteGrace = 30 * time.Second

// exportCollection streams the collection as JSON Lines in createdAt order, one flat document per
// line, which is what a spreadsheet or a script wants. An owner takes one before a wipe, so a
// failure never looks like a complete file: the status waits for the first line, so a failure before
// it is a problem, and a failure after it aborts the transfer, which the client sees as incomplete.
func (h *handlers) exportCollection(w http.ResponseWriter, r *http.Request) {
	drop, c, ok := h.dbDrop(w, r, true)
	if !ok {
		return
	}
	started := false
	start := func() {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Content-Disposition", `attachment; filename="`+drop.Slug+"-"+c+`.jsonl"`)
		w.WriteHeader(http.StatusOK)
		started = true
	}
	enc := json.NewEncoder(w)
	// The controller reaches the connection through the middleware's wrappers, where a type
	// assertion on w would find no Flusher. A writer that cannot flush just buffers.
	rc := http.NewResponseController(w)
	err := h.Store.Docs().Export(r.Context(), drop.ID, c, func(d *store.Doc) error {
		if !started {
			start()
		}
		_ = rc.SetWriteDeadline(time.Now().Add(exportWriteGrace))
		if err := enc.Encode(d.Repr()); err != nil {
			return err
		}
		_ = rc.Flush()
		return nil
	})
	switch {
	case err != nil && !started:
		writeErr(w, r, err)
	case err != nil:
		h.logger().Error("export failed", "slug", drop.Slug, "collection", c, "error", err)
		panic(http.ErrAbortHandler)
	case !started:
		start() // an empty collection is an empty file
	}
}

func (h *handlers) wipeCollection(w http.ResponseWriter, r *http.Request) {
	drop, c, ok := h.dbDrop(w, r, true)
	if !ok {
		return
	}
	n, err := h.Store.Docs().DeleteCollection(r.Context(), drop.ID, c)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	h.dropEvent(r, "drop.db.wipe", drop, drop.Slug, map[string]any{"collection": c, "docs": n})
	w.WriteHeader(http.StatusNoContent)
}
