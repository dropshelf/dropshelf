package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type tokens struct{ q querier }

const tokenCols = "id, user_id, name, token_hash, prefix, expires_at, last_used_at, created_at"

func scanToken(r scanner) (*store.Token, error) {
	var t store.Token
	var expires, created string
	var used sql.NullString
	if err := r.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenHash, &t.Prefix, &expires, &used, &created); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	var err error
	if t.ExpiresAt, err = dec(expires); err != nil {
		return nil, err
	}
	if t.LastUsedAt, err = decNull(used); err != nil {
		return nil, err
	}
	if t.CreatedAt, err = dec(created); err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *tokens) Create(ctx context.Context, t *store.Token) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO api_tokens (`+tokenCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.UserID, t.Name, t.TokenHash, t.Prefix, enc(t.ExpiresAt), encPtr(t.LastUsedAt), enc(t.CreatedAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *tokens) GetByHash(ctx context.Context, hash string) (*store.Token, error) {
	return scanToken(r.q.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE token_hash = ?`, hash))
}

func (r *tokens) ListByUser(ctx context.Context, userID string) ([]store.Token, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE user_id = ? ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	// rows.Err below is what reports a failure in the iteration; Close only releases the connection
	// and repeats that same error, so it has nothing of its own to say.
	defer func() { _ = rows.Close() }()
	var out []store.Token
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (r *tokens) Delete(ctx context.Context, id, userID string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (r *tokens) TouchUsed(ctx context.Context, id string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, enc(at), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}
