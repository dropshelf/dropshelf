package connector

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/dropshelf/dropshelf/internal/store"
)

// The sql kind's side of grants: a scope is schemas and tables, and a served statement is decided
// from the relations it reads and names against the source's catalog.

// ValidateScope holds a grant to everything or a list of schemas and tables.
func (sqlKind) ValidateScope(g store.SourceGrant) error {
	key := g.Kind + ":" + g.Value
	switch {
	case g.All && len(g.Scope) > 0:
		return errors.New(key + " may read everything or a list of tables, not both.") //nolint:staticcheck // shown to the admin as is
	case !g.All && len(g.Scope) == 0:
		return errors.New("Choose what " + key + " may read: everything, or schemas and tables.") //nolint:staticcheck // shown to the admin as is
	}
	for _, e := range g.Scope {
		if e.Method != "" || e.Path != "" {
			return errors.New("A database's grant names schemas and tables, not methods and paths.") //nolint:staticcheck // shown to the admin as is
		}
		if e.Schema == "" {
			return errors.New("Every scope entry names a schema.") //nolint:staticcheck // shown to the admin as is
		}
	}
	return nil
}

// Recheck decides every statement from what it was bound to, what it reads and names, and the
// grants (grants addendum 5). It reads the catalog afresh, falls back on the last one read, and
// closes on doubt without one. A statement recorded before bindings were, or whose relations do
// not parse, gets no verdict.
func (sqlKind) Recheck(ctx context.Context, rt *Runtime, src *store.ConnectorSource, grants []store.SourceGrant, qs []store.ServedQuery) Rechecked {
	var out Rechecked
	cat, err := rt.Catalog(ctx, src)
	haveCat := err == nil
	if !haveCat {
		if old, at, ok := rt.LastCatalog(src.ID); ok {
			cat, haveCat = old, true
			out.Stale = &at
		}
	}
	out.Verdicts = make([]Verdict, 0, len(qs))
	for _, q := range qs {
		if len(q.BoundTo) == 0 {
			continue // recorded before bindings were
		}
		var rels, named Relations
		if json.Unmarshal(q.Relations, &rels) != nil || json.Unmarshal(q.Named, &named) != nil {
			continue
		}
		v := Verdict{Query: q}
		var outside, through Relations
		gone := false
		switch {
		case haveCat:
			outside, through, gone = Uncovered(q.BoundTo, grants, cat, rels, named)
			v.OK = !gone && len(outside) == 0 && len(through) == 0
		case !BoundGrantsExist(q.BoundTo, grants):
			// A grant that is gone decides without a catalog.
			gone = true
		default:
			if v.OK = Covers(q.BoundTo, grants, Catalog{}, rels, named); !v.OK {
				v.Unchecked = true
			}
		}
		if !v.OK {
			v.Reason = sqlBlockReason(q, v.Unchecked, gone, outside, through)
		}
		out.Verdicts = append(out.Verdicts, v)
	}
	return out
}

// sqlBlockReason says why, for the drop's managers and admins only (viewers get a generic line).
func sqlBlockReason(q store.ServedQuery, unchecked, gone bool, outside, through Relations) string {
	if unchecked {
		return UncheckedPrefix + ": the source did not list its tables; it is checked again in the background"
	}
	words := "runs under " + RefsWords(q.BoundTo)
	switch {
	case gone:
		return words + ", which was removed"
	case len(outside) > 0:
		return words + ", which no longer covers " + relationWords(outside)
	}
	return words + ", which admits " + relationWords(through) + " only through a view; read it through the view"
}

func relationWords(rs Relations) string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.String()
	}
	return strings.Join(out, ", ")
}
