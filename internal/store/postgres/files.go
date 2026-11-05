package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// files is the FileRepo (design 2026-10-04 section 15). Reservations and releases run in a
// transaction of their own unless the caller is already in one, the way the document writes do.
type files struct{ db *DB }

const fileCols = "drop_id, id, name, content_type, size, sha256, status, created_by, created_at"

func scanFile(r scanner) (*store.File, error) {
	var f store.File
	var sha sql.NullString
	if err := r.Scan(&f.DropID, &f.ID, &f.Name, &f.ContentType, &f.Size, &sha, &f.Status, &f.CreatedBy, &f.CreatedAt); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	f.SHA256 = sha.String
	f.CreatedAt = f.CreatedAt.UTC()
	return &f, nil
}

func (r *files) tx(ctx context.Context, fn func(q querier) error) error {
	if r.db.tx != nil {
		return fn(r.db.q)
	}
	return r.db.Tx(ctx, func(tx store.Store) error { return fn(tx.(*DB).q) })
}

// Reserve takes the drop's bytes with a conditional update, so two uploads racing for the last room
// cannot both pass: the database decides, not a read before the write.
func (r *files) Reserve(ctx context.Context, f *store.File, maxBytes int64) error {
	// The caller's copy says what was stored, so the 201 an upload answers with matches what a read of
	// the row gives back later.
	f.CreatedAt, f.Status = ms(f.CreatedAt), store.FilePending
	return r.tx(ctx, func(q querier) error {
		if _, err := q.ExecContext(ctx, `INSERT INTO file_usage (drop_id) VALUES ($1) ON CONFLICT (drop_id) DO NOTHING`, f.DropID); err != nil {
			return err
		}
		res, err := q.ExecContext(ctx, `UPDATE file_usage SET bytes = bytes + $2 WHERE drop_id = $1 AND bytes + $2 <= $3`, f.DropID, f.Size, maxBytes)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return &store.QuotaExceeded{Quota: "files"}
		}
		_, err = q.ExecContext(ctx, `INSERT INTO drop_files (drop_id, id, name, content_type, size, status, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, 'pending', $6, $7)`, f.DropID, f.ID, f.Name, f.ContentType, f.Size, f.CreatedBy, ms(f.CreatedAt))
		return err
	})
}

func (r *files) MarkReady(ctx context.Context, dropID, id, sha256 string) error {
	res, err := r.db.q.ExecContext(ctx, `UPDATE drop_files SET status = 'ready', sha256 = $3 WHERE drop_id = $1 AND id = $2 AND status = 'pending'`, dropID, id, sha256)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// Release deletes the row and gives its bytes back in one transaction. The delete's RETURNING is
// what makes a second release free nothing: only the statement that removed the row learns its size.
func (r *files) Release(ctx context.Context, dropID, id string) error {
	return r.release(ctx, `DELETE FROM drop_files WHERE drop_id = $1 AND id = $2 RETURNING size`, dropID, id)
}

func (r *files) ReleasePending(ctx context.Context, dropID, id string) error {
	return r.release(ctx, `DELETE FROM drop_files WHERE drop_id = $1 AND id = $2 AND status = 'pending' RETURNING size`, dropID, id)
}

func (r *files) release(ctx context.Context, del, dropID, id string) error {
	return r.tx(ctx, func(q querier) error {
		var size int64
		err := q.QueryRowContext(ctx, del, dropID, id).Scan(&size)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = q.ExecContext(ctx, `UPDATE file_usage SET bytes = bytes - $2 WHERE drop_id = $1`, dropID, size)
		return err
	})
}

func (r *files) Get(ctx context.Context, dropID, id string) (*store.File, error) {
	return scanFile(r.db.q.QueryRowContext(ctx, `SELECT `+fileCols+` FROM drop_files WHERE drop_id = $1 AND id = $2`, dropID, id))
}

func (r *files) List(ctx context.Context, dropID string, q store.FileQuery) (store.FilePage, error) {
	limit := clampLimit(q.Limit)
	cu, cid, hasCursor, err := decodeCursor(q.After)
	if err != nil {
		return store.FilePage{}, err
	}
	args := []any{dropID}
	where := "drop_id = $1 AND status = 'ready'"
	if q.CreatedBy != "" {
		args = append(args, q.CreatedBy)
		where += fmt.Sprintf(" AND created_by = $%d", len(args))
	}
	if hasCursor {
		args = append(args, cu, cid)
		where += fmt.Sprintf(" AND (created_at, id) < ($%d, $%d)", len(args)-1, len(args))
	}
	args = append(args, limit+1)
	rows, err := r.db.q.QueryContext(ctx, `SELECT `+fileCols+` FROM drop_files WHERE `+where+
		fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return store.FilePage{}, err
	}
	defer func() { _ = rows.Close() }()
	var page store.FilePage
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return store.FilePage{}, err
		}
		page.Items = append(page.Items, *f)
	}
	if err := rows.Err(); err != nil {
		return store.FilePage{}, err
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[limit-1]
		page.Next = encodeCursor(last.CreatedAt, last.ID)
	}
	return page, nil
}

func (r *files) Usage(ctx context.Context, dropID string) (int64, error) {
	var n int64
	err := r.db.q.QueryRowContext(ctx, `SELECT bytes FROM file_usage WHERE drop_id = $1`, dropID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func (r *files) ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]store.File, error) {
	rows, err := r.db.q.QueryContext(ctx, `SELECT `+fileCols+` FROM drop_files WHERE status = 'pending' AND created_at < $1
		ORDER BY created_at, drop_id, id LIMIT $2`, ms(cutoff), clampLimit(limit))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []store.File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, rows.Err()
}

func (r *files) DeleteByDrop(ctx context.Context, dropID string) error {
	return r.tx(ctx, func(q querier) error {
		if _, err := q.ExecContext(ctx, `DELETE FROM drop_files WHERE drop_id = $1`, dropID); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, `DELETE FROM file_usage WHERE drop_id = $1`, dropID)
		return err
	})
}

// dropLimits is the DropLimitsRepo: one nullable column per limit a drop may have of its own.
type dropLimits struct{ q querier }

func nullInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func (r *dropLimits) Get(ctx context.Context, dropID string) (*store.DropLimits, error) {
	l := &store.DropLimits{DropID: dropID}
	var a, b, c sql.NullInt64
	err := r.q.QueryRowContext(ctx, `SELECT max_file_size, max_file_bytes, max_doc_bytes FROM drop_limits WHERE drop_id = $1`, dropID).Scan(&a, &b, &c)
	if errors.Is(err, sql.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	for _, p := range []struct {
		v   sql.NullInt64
		dst **int64
	}{{a, &l.MaxFileSize}, {b, &l.MaxFileBytes}, {c, &l.MaxDocBytes}} {
		if p.v.Valid {
			n := p.v.Int64
			*p.dst = &n
		}
	}
	return l, nil
}

func (r *dropLimits) Set(ctx context.Context, l *store.DropLimits) error {
	if l.MaxFileSize == nil && l.MaxFileBytes == nil && l.MaxDocBytes == nil {
		return r.DeleteByDrop(ctx, l.DropID)
	}
	_, err := r.q.ExecContext(ctx, `INSERT INTO drop_limits (drop_id, max_file_size, max_file_bytes, max_doc_bytes) VALUES ($1, $2, $3, $4)
		ON CONFLICT (drop_id) DO UPDATE SET max_file_size = EXCLUDED.max_file_size, max_file_bytes = EXCLUDED.max_file_bytes,
		max_doc_bytes = EXCLUDED.max_doc_bytes`, l.DropID, nullInt64(l.MaxFileSize), nullInt64(l.MaxFileBytes), nullInt64(l.MaxDocBytes))
	return err
}

func (r *dropLimits) DeleteByDrop(ctx context.Context, dropID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM drop_limits WHERE drop_id = $1`, dropID)
	return err
}
