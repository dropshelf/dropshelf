package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// errRollback ends a transaction whose work is done but must not commit: a dry run, or an import or
// delete refused for its lines or conflicts. The caller hands back the result it filled in.
var errRollback = errors.New("postgres: roll back")

// usageIn is the drop's usage as q sees it, so an import reads its own uncommitted writes.
func usageIn(ctx context.Context, q querier, dropID string) (store.DocUsage, error) {
	var u store.DocUsage
	err := q.QueryRowContext(ctx, `SELECT COALESCE((SELECT docs FROM db_usage WHERE drop_id = $1), 0), COALESCE((SELECT bytes FROM db_usage WHERE drop_id = $1), 0),
		(SELECT COUNT(DISTINCT collection) FROM docs WHERE drop_id = $1)`, dropID).Scan(&u.Docs, &u.Bytes, &u.Collections)
	return u, err
}

func (r *docs) Import(ctx context.Context, dropID, collection string, in []store.ImportDoc, by store.Actor, now time.Time, lim store.DocLimits, opt store.ImportOptions) (store.ImportResult, error) {
	if r.db.tx != nil {
		return store.ImportResult{}, errors.New("postgres: Import opens its own transaction")
	}
	var res store.ImportResult
	err := r.db.Tx(ctx, func(tx store.Store) error {
		res = store.ImportResult{}
		q := tx.(*DB).q
		docsBefore, bytesBefore, err := lockUsage(ctx, q, dropID)
		if err != nil {
			return err
		}
		var isNew bool
		if err := q.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM docs WHERE drop_id = $1 AND collection = $2)`, dropID, collection).Scan(&isNew); err != nil {
			return err
		}
		changed := false
		for _, d := range in {
			wrote, err := r.importOne(ctx, q, dropID, collection, d, by, now, lim, opt, &res)
			if err != nil {
				return err
			}
			changed = changed || wrote
		}
		// After is read before any refusal, so a refused import reports the drop as it would stand,
		// never as empty.
		if res.After, err = usageIn(ctx, q, dropID); err != nil {
			return err
		}
		// The totals are checked once, on the final state, and only against growth: a drop an admin's
		// lowered cap left over its limit can still be changed by an import that does not grow it
		// (design section 5.2). They come before the refusal for conflicts and lines, and every line is
		// checked whatever the totals, so a refused import's result carries both and the caller can
		// say what is wrong before what is too big. The lines are bounded by the caller, which stops
		// parsing past the drop's document cap.
		switch {
		case int64(res.After.Docs) > docsBefore && res.After.Docs > lim.MaxDocsPerDrop:
			return &store.QuotaExceeded{Quota: "docs"}
		case res.After.Bytes > bytesBefore && res.After.Bytes > lim.MaxBytesPerDrop:
			return &store.QuotaExceeded{Quota: "bytes"}
		case isNew && changed && res.After.Collections > lim.MaxCollectionsPerDrop:
			return &store.QuotaExceeded{Quota: "collections"}
		}
		if len(res.Conflicts) > 0 || len(res.Errors) > 0 {
			return errRollback
		}
		if changed {
			// The wipe notification resets the collection's subscribers, who re-list: one event for the
			// whole import. Its seq is drawn after every imported rev (design section 5.5).
			var seq int64
			if err := q.QueryRowContext(ctx, `SELECT nextval('docs_events_seq')`).Scan(&seq); err != nil {
				return err
			}
			if err := r.notify(ctx, q, seq, dropID, collection, "", "wipe"); err != nil {
				return err
			}
		}
		if opt.DryRun {
			return errRollback
		}
		return nil
	})
	if errors.Is(err, errRollback) {
		return res, nil
	}
	// Applied only once the commit has succeeded.
	res.Applied = err == nil
	return res, err
}

// importOne applies one line and reports whether it wrote. A conflict or a refused line goes into
// res and writes nothing; Import rolls the whole import back when there is any.
func (r *docs) importOne(ctx context.Context, q querier, dropID, collection string, d store.ImportDoc, by store.Actor, now time.Time, lim store.DocLimits, opt store.ImportOptions, res *store.ImportResult) (bool, error) {
	var rev, oldSize int64
	var same bool
	// jsonb equality, so key order and 1 against 1.0 do not make a document look changed.
	err := notFoundIfNoRows(q.QueryRowContext(ctx, `SELECT rev, octet_length(data::text), data = $4::jsonb FROM docs WHERE drop_id = $1 AND collection = $2 AND id = $3 FOR UPDATE`,
		dropID, collection, d.ID, string(d.Data)).Scan(&rev, &oldSize, &same))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return r.importNew(ctx, q, dropID, collection, d, by, now, lim, opt, res)
	case err != nil:
		return false, err
	case same:
		res.Unchanged++
		return false, nil
	case d.Rev != 0 && d.Rev != rev && !opt.Force:
		res.Conflicts = append(res.Conflicts, store.DocConflict{ID: d.ID, Read: d.Rev, Stored: rev})
		return false, nil
	}
	size, err := storedSize(ctx, q, d.Data)
	if err != nil {
		return false, err
	}
	if size > lim.MaxDocBytes {
		res.Errors = append(res.Errors, store.LineError{Line: d.Line, Reason: "the document is over maxDocBytes"})
		return false, nil
	}
	if _, err := q.ExecContext(ctx, `UPDATE docs SET data = $4::jsonb, rev = nextval('docs_events_seq'), updated_by = $5, updated_at = $6 WHERE drop_id = $1 AND collection = $2 AND id = $3`,
		dropID, collection, d.ID, string(d.Data), by.UserID, ms(now)); err != nil {
		return false, err
	}
	if _, err := q.ExecContext(ctx, `UPDATE db_usage SET bytes = bytes + $2 WHERE drop_id = $1`, dropID, size-oldSize); err != nil {
		return false, err
	}
	res.Replaced++
	return true, nil
}

// importNew creates a line's document. Its author is the line's only under KeepAuthors (design
// section 6); an editor's is always the editor, and the lines that named someone else are counted.
func (r *docs) importNew(ctx context.Context, q querier, dropID, collection string, d store.ImportDoc, by store.Actor, now time.Time, lim store.DocLimits, opt store.ImportOptions, res *store.ImportResult) (bool, error) {
	author, created := by.UserID, now
	reattributed := d.CreatedBy != "" && d.CreatedBy != by.UserID && !opt.KeepAuthors
	if d.CreatedBy != "" && opt.KeepAuthors {
		author = d.CreatedBy
	}
	if opt.KeepAuthors && !d.CreatedAt.IsZero() {
		created = d.CreatedAt
	}
	member := func(id string) (bool, error) {
		var ok bool
		err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, id).Scan(&ok)
		return ok, err
	}
	if author != by.UserID {
		ok, err := member(author)
		if err != nil {
			return false, err
		}
		if !ok {
			res.Errors = append(res.Errors, store.LineError{Line: d.Line, Reason: "createdBy is not an existing user"})
			return false, nil
		}
	}
	// A user's id is that user's (site database design section 5.3): only that user, or an owner's
	// restore that keeps them as the author, creates a document under it.
	if d.ID != author {
		taken, err := member(d.ID)
		if err != nil {
			return false, err
		}
		if taken {
			res.Errors = append(res.Errors, store.LineError{Line: d.Line, Reason: "the id is another member's user id"})
			return false, nil
		}
	}
	size, err := storedSize(ctx, q, d.Data)
	if err != nil {
		return false, err
	}
	if size > lim.MaxDocBytes {
		res.Errors = append(res.Errors, store.LineError{Line: d.Line, Reason: "the document is over maxDocBytes"})
		return false, nil
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO docs (`+docCols+`) VALUES ($1, $2, $3, nextval('docs_events_seq'), $4::jsonb, $5, $6, $7, $8)`,
		dropID, collection, d.ID, string(d.Data), author, by.UserID, ms(created), ms(now)); err != nil {
		return false, err
	}
	if _, err := q.ExecContext(ctx, `UPDATE db_usage SET docs = docs + 1, bytes = bytes + $2 WHERE drop_id = $1`, dropID, size); err != nil {
		return false, err
	}
	if d.Rev != 0 {
		res.Recreated++
	} else {
		res.Created++
	}
	if reattributed {
		res.AuthoredByYou++
	}
	return true, nil
}

func (r *docs) DeleteDocs(ctx context.Context, dropID, collection string, targets []store.DocTarget, force bool) (store.DeleteResult, error) {
	if r.db.tx != nil {
		return store.DeleteResult{}, errors.New("postgres: DeleteDocs opens its own transaction")
	}
	var res store.DeleteResult
	err := r.db.Tx(ctx, func(tx store.Store) error {
		res = store.DeleteResult{}
		q := tx.(*DB).q
		if _, _, err := lockUsage(ctx, q, dropID); err != nil {
			return err
		}
		var gone []string
		for _, t := range targets {
			var rev int64
			err := notFoundIfNoRows(q.QueryRowContext(ctx, `SELECT rev FROM docs WHERE drop_id = $1 AND collection = $2 AND id = $3 FOR UPDATE`,
				dropID, collection, t.ID).Scan(&rev))
			switch {
			case errors.Is(err, store.ErrNotFound):
				res.Missing = append(res.Missing, t.ID)
				continue
			case err != nil:
				return err
			case t.Rev != 0 && t.Rev != rev && !force:
				res.Conflicts = append(res.Conflicts, store.DocConflict{ID: t.ID, Read: t.Rev, Stored: rev})
				continue
			}
			gone = append(gone, t.ID)
		}
		if len(res.Conflicts) > 0 {
			return errRollback
		}
		if len(gone) == 0 {
			return nil
		}
		// The count and the bytes come from what the statement deleted, as in DeleteCollection, so an id
		// named twice is counted once and the usage row stays exact whatever the caller sent.
		var freed int64
		if err := q.QueryRowContext(ctx, `WITH gone AS (DELETE FROM docs WHERE drop_id = $1 AND collection = $2 AND id = ANY($3) RETURNING octet_length(data::text) AS b)
			SELECT COUNT(*), COALESCE(SUM(b), 0) FROM gone`, dropID, collection, gone).Scan(&res.Deleted, &freed); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `UPDATE db_usage SET docs = docs - $2, bytes = bytes - $3 WHERE drop_id = $1`, dropID, res.Deleted, freed); err != nil {
			return err
		}
		// One reset for the collection's subscribers, as a wipe and an import send.
		var seq int64
		if err := q.QueryRowContext(ctx, `SELECT nextval('docs_events_seq')`).Scan(&seq); err != nil {
			return err
		}
		return r.notify(ctx, q, seq, dropID, collection, "", "wipe")
	})
	if errors.Is(err, errRollback) {
		return res, nil
	}
	if err != nil {
		return store.DeleteResult{}, err
	}
	return res, nil
}
