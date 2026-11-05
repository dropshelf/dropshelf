package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/limits"
	"github.com/dropshelf/dropshelf/internal/store"
)

// reportCap is how many conflicts and errors a report lists; the totals beside them count all.
const reportCap = 100

// ImportReportRepr is an import's answer, applied, refused or dry (data migration design 5.4).
type ImportReportRepr struct {
	DryRun         bool               `json:"dryRun"`
	Applied        bool               `json:"applied"`
	Created        int                `json:"created"`
	Recreated      int                `json:"recreated"`
	Replaced       int                `json:"replaced"`
	Unchanged      int                `json:"unchanged"`
	AuthoredByYou  int                `json:"authoredByYou"`
	Conflicts      []DocConflictRepr  `json:"conflicts"`
	ConflictsTotal int                `json:"conflictsTotal"`
	Errors         []LineErrorRepr    `json:"errors"`
	ErrorsTotal    int                `json:"errorsTotal"`
	Quota          string             `json:"quota,omitempty"`
	After          DocTotalsRepr      `json:"after"`
	Limits         DocTotalsLimitRepr `json:"limits"`
}

type DocConflictRepr struct {
	ID     string `json:"id"`
	Read   int64  `json:"read"`
	Stored int64  `json:"stored"`
}

type LineErrorRepr struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

type DocTotalsRepr struct {
	Docs        int   `json:"docs"`
	Bytes       int64 `json:"bytes"`
	Collections int   `json:"collections"`
}

type DocTotalsLimitRepr struct {
	Docs        int   `json:"docs"`
	Bytes       int64 `json:"bytes"`
	Collections int   `json:"collections"`
}

func conflictReprs(cs []store.DocConflict) []DocConflictRepr {
	out := make([]DocConflictRepr, 0, min(len(cs), reportCap))
	for _, c := range cs[:min(len(cs), reportCap)] {
		out = append(out, DocConflictRepr{ID: c.ID, Read: c.Read, Stored: c.Stored})
	}
	return out
}

// docLimits is the instance's document limits with the drop's effective byte cap (limits.For), the
// same limits the drop host holds a write to (serve.Platform.docLimits).
func (h *handlers) docLimits(r *http.Request, dropID string) (store.DocLimits, error) {
	l := h.Instance.Platform.DB.Limits
	if l == nil {
		return store.DocLimits{}, errors.New("api: the drop database is on but its limits are not wired")
	}
	lim := store.DocLimits{MaxCollectionsPerDrop: l.MaxCollectionsPerDrop, MaxDocsPerDrop: l.MaxDocsPerDrop,
		MaxDocsPerMember: l.MaxDocsPerMemberPerDrop, MaxBytesPerDrop: l.MaxBytesPerDrop, MaxDocBytes: l.MaxDocBytes}
	e, err := limits.For(r.Context(), h.Store, dropID, h.limitDefaults())
	if err != nil {
		return lim, err
	}
	lim.MaxBytesPerDrop = e.MaxDocBytes // Effective.MaxDocBytes is the drop's byte cap, not one document's
	return lim, nil
}

// importParse is what parseImport read: the documents, the first reportCap errors and how many
// there were, and whether it stopped because the file names more documents than can fit.
type importParse struct {
	docs      []store.ImportDoc
	errs      []store.LineError
	errsTotal int
	over      bool
}

// parseImport reads JSON Lines into the store's lines (design section 5.1). Blank lines are
// skipped and CR is trimmed, but every line keeps the number it has in the file, so an error points
// at the line an editor sees. A line with no id gets a new ULID.
//
// Its work is bounded by the drop, not by the body: an import only adds and replaces, so a file that
// names more distinct documents than maxDocs can only end in a 507, and parsing stops at the line
// that crosses it. Only the first reportCap errors are kept; the rest are counted. Without both, a
// body of tiny lines turns 16 MB into hundreds of megabytes before the store sees any of it.
func parseImport(body []byte, newID func() string, maxDocs int) importParse {
	var p importParse
	seen := map[string]int{}
	fail := func(n int, reason string) {
		p.errsTotal++
		if len(p.errs) < reportCap {
			p.errs = append(p.errs, store.LineError{Line: n, Reason: reason})
		}
	}
	// A byte order mark is how some editors start a UTF-8 file; it is not part of the first line.
	body = bytes.TrimPrefix(body, []byte("\xEF\xBB\xBF"))
	for n := 1; len(body) > 0; n++ {
		raw := body
		if i := bytes.IndexByte(body, '\n'); i >= 0 {
			raw, body = body[:i], body[i+1:]
		} else {
			body = nil
		}
		t := bytes.TrimSpace(raw)
		if len(t) == 0 {
			continue
		}
		// Go's decoder would quietly replace invalid UTF-8, so it is refused before decoding.
		if !utf8.Valid(t) {
			fail(n, "not valid UTF-8")
			continue
		}
		var m map[string]json.RawMessage
		if t[0] != '{' || json.Unmarshal(t, &m) != nil {
			fail(n, "not a JSON object")
			continue
		}
		d, reason := importLine(n, m)
		if reason != "" {
			fail(n, reason)
			continue
		}
		if d.ID == "" {
			d.ID = newID()
		}
		if first, dup := seen[d.ID]; dup {
			reason := ""
			if len(p.errs) < reportCap { // formatted only when it will be kept
				reason = fmt.Sprintf("id %s is also on line %d", d.ID, first)
			}
			fail(n, reason)
			continue
		}
		seen[d.ID] = n
		p.docs = append(p.docs, d)
		if len(p.docs) > maxDocs {
			p.over = true
			return p
		}
	}
	return p
}

// importLine reads one object's reserved keys and keeps the rest as the document's data. A reason
// is the first thing wrong with the line.
func importLine(n int, m map[string]json.RawMessage) (store.ImportDoc, string) {
	d := store.ImportDoc{Line: n}
	str := func(k string) (string, bool) {
		v, has := m[k]
		if !has {
			return "", true
		}
		var s string
		return s, json.Unmarshal(v, &s) == nil
	}
	id, ok := str("id")
	if _, has := m["id"]; has && (!ok || !store.ValidDocID(id)) {
		return d, "id is not a valid document id"
	}
	d.ID = id
	if v, has := m["rev"]; has {
		if json.Unmarshal(v, &d.Rev) != nil || d.Rev < 1 {
			return d, "rev is not a positive integer"
		}
		if d.ID == "" {
			return d, "rev without id"
		}
	}
	if d.CreatedBy, ok = str("createdBy"); !ok {
		return d, "createdBy is not a string"
	}
	at, ok := str("createdAt")
	if !ok {
		return d, "createdAt is not a string"
	}
	if at != "" {
		ts, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return d, "createdAt is not an RFC 3339 time"
		}
		d.CreatedAt = ts.UTC()
	}
	for _, k := range []string{"updatedBy", "updatedAt"} {
		if _, ok := str(k); !ok {
			return d, k + " is not a string"
		}
	}
	// The data is rebuilt from decoded values, so what Postgres's jsonb refuses is a line error here
	// rather than a failed transaction. A lone surrogate escape, which JavaScript writes for a cut
	// emoji, decodes to U+FFFD and is stored as that. A NUL in a key or a string, and a number beyond
	// float64's range (slightly tighter than numeric's, which no real document meets), are refused.
	data := make(map[string]any, len(m))
	for k, raw := range m {
		if store.ReservedDocKey(k) {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) != nil {
			return d, "not a JSON object"
		}
		data[k] = v
	}
	if reason := storable(data); reason != "" {
		return d, reason
	}
	d.Data, _ = json.Marshal(data)
	return d, ""
}

// numberFits reports whether a JSON number is within what jsonb stores, using float64 as the bound:
// a value it overflows, a nonzero value it underflows to 0 (1e-20000), and a literal too long to be
// a real document's number are refused, since Postgres's numeric refuses some of each and the
// failure would otherwise be a 500 for the whole import.
func numberFits(lit string) bool {
	if len(lit) > 1000 {
		return false
	}
	f, err := strconv.ParseFloat(lit, 64)
	if err != nil {
		return false
	}
	if f == 0 {
		mantissa, _, _ := strings.Cut(strings.ToLower(lit), "e")
		return strings.Trim(mantissa, "-+0.") == ""
	}
	return true
}

// storable walks a decoded value for what jsonb cannot hold.
func storable(v any) string {
	switch x := v.(type) {
	case string:
		if strings.ContainsRune(x, 0) {
			return "a string holds a NUL character"
		}
	case json.Number:
		if !numberFits(string(x)) {
			return "a number too large or too small to store"
		}
	case []any:
		for _, e := range x {
			if r := storable(e); r != "" {
				return r
			}
		}
	case map[string]any:
		for k, e := range x {
			if r := storable(k); r != "" {
				return r
			}
			if r := storable(e); r != "" {
				return r
			}
		}
	}
	return ""
}

// boolQuery reads a true or false query parameter, absent meaning false.
func boolQuery(r *http.Request, name string) (bool, bool) {
	switch r.URL.Query().Get(name) {
	case "", "false":
		return false, true
	case "true":
		return true, true
	}
	return false, false
}

// importCollection is design 2026-10-04 (data migration) section 5: the body is read and parsed
// before the store's transaction starts, so the drop's lock is never held while a client sends.
func (h *handlers) importCollection(w http.ResponseWriter, r *http.Request) {
	drop, c, ok := h.dbDrop(w, r, true)
	if !ok {
		return
	}
	force, ok1 := boolQuery(r, "force")
	dryRun, ok2 := boolQuery(r, "dryRun")
	if !ok1 || !ok2 {
		WriteProblem(w, r, http.StatusBadRequest, "Invalid query", "force and dryRun are true or false.")
		return
	}
	lim, err := h.docLimits(r, drop.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	maxBody := h.Instance.Platform.DB.Limits.MaxImportBytes
	tooLarge := func() {
		w.Header().Set("Connection", "close")
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "Import too large", fmt.Sprintf("An import is at most %d bytes; split it into several.", maxBody))
	}
	// A declared length over the cap is refused before anything is read, so a client that waits for
	// 100 Continue never sends the body.
	if r.ContentLength > maxBody {
		tooLarge()
		return
	}
	// An import may be many megabytes, more than the server's default body deadline allows a slow
	// link, so it reads under the upload budget instead. A real-clock deadline, as uploadRequest's.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(h.UploadTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		tooLarge()
		return
	case err != nil:
		WriteProblem(w, r, http.StatusBadRequest, "Unreadable body", "The body could not be read.")
		return
	}
	// The parser stops past the larger of the drop's document cap and what it holds now: a drop an
	// admin's lowered cap left over it can still be rewritten without growing. The count is read
	// outside the store's transaction, so a concurrent import that creates the same ids can turn
	// this one's replaces into a 507; a retry sees the new count.
	usage, err := h.Store.Docs().Usage(r.Context(), drop.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	// An empty body imports nothing and says so: the export of an empty collection is an empty file,
	// and importing it back must change nothing (design goal 1).
	parsed := parseImport(body, func() string { return ulid.Make().String() }, max(lim.MaxDocsPerDrop, usage.Docs))
	var res store.ImportResult
	if parsed.over {
		// More distinct documents than can fit: the store is not asked to write what can only be
		// refused.
		res.After, err = usage, &store.QuotaExceeded{Quota: "docs"}
	} else {
		// With lines that did not parse the import cannot apply, but the store still checks the rest
		// as a dry run, so one report names everything wrong with the file (design section 5.4).
		p := principal(r)
		res, err = h.Store.Docs().Import(r.Context(), drop.ID, c, parsed.docs, store.Actor{UserID: p.UserID, Editor: true}, h.Now().UTC(), lim,
			store.ImportOptions{Force: force, DryRun: dryRun || parsed.errsTotal > 0, KeepAuthors: access.CanAdminister(p, drop)})
	}
	errorsTotal := parsed.errsTotal + len(res.Errors)
	if parsed.errsTotal > 0 {
		res.Errors = append(parsed.errs, res.Errors...)
		slices.SortStableFunc(res.Errors, func(a, b store.LineError) int { return a.Line - b.Line })
	}
	// A file that is wrong says so before it says it is too big: fixing it comes before splitting it,
	// and the quota rides along in the report.
	var qe *store.QuotaExceeded
	status := http.StatusOK
	switch {
	case err != nil && !errors.As(err, &qe):
		writeErr(w, r, err)
		return
	case len(res.Errors) > 0:
		status = http.StatusUnprocessableEntity
	case len(res.Conflicts) > 0:
		status = http.StatusConflict
	case qe != nil:
		status = http.StatusInsufficientStorage
	}
	out := ImportReportRepr{DryRun: dryRun, Applied: res.Applied, Created: res.Created, Recreated: res.Recreated, Replaced: res.Replaced,
		Unchanged: res.Unchanged, AuthoredByYou: res.AuthoredByYou, Conflicts: conflictReprs(res.Conflicts), ConflictsTotal: len(res.Conflicts),
		Errors: make([]LineErrorRepr, 0, min(len(res.Errors), reportCap)), ErrorsTotal: errorsTotal,
		After:  DocTotalsRepr{Docs: res.After.Docs, Bytes: res.After.Bytes, Collections: res.After.Collections},
		Limits: DocTotalsLimitRepr{Docs: lim.MaxDocsPerDrop, Bytes: lim.MaxBytesPerDrop, Collections: lim.MaxCollectionsPerDrop}}
	for _, e := range res.Errors[:min(len(res.Errors), reportCap)] {
		out.Errors = append(out.Errors, LineErrorRepr{Line: e.Line, Reason: e.Reason})
	}
	if qe != nil {
		out.Quota = qe.Quota
	}
	if !dryRun {
		h.dropEvent(r, "drop.db.import", drop, drop.Slug, map[string]any{"collection": c, "force": force, "applied": res.Applied, "quota": out.Quota,
			"created": res.Created, "recreated": res.Recreated, "replaced": res.Replaced, "unchanged": res.Unchanged,
			"authoredByYou": res.AuthoredByYou, "conflicts": len(res.Conflicts), "errors": errorsTotal})
	}
	writeJSON(w, status, out)
}
