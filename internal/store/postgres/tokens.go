package postgres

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
	var used sql.NullTime
	if err := r.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenHash, &t.Prefix, &t.ExpiresAt, &used, &t.CreatedAt); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	t.ExpiresAt, t.CreatedAt = t.ExpiresAt.UTC(), t.CreatedAt.UTC()
	t.LastUsedAt = timePtr(used)
	return &t, nil
}

func (r *tokens) Create(ctx context.Context, t *store.Token) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO api_tokens (`+tokenCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		t.ID, t.UserID, t.Name, t.TokenHash, t.Prefix, ms(t.ExpiresAt), msPtr(t.LastUsedAt), ms(t.CreatedAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *tokens) GetByHash(ctx context.Context, hash string) (*store.Token, error) {
	return scanToken(r.q.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE token_hash = $1`, hash))
}

func (r *tokens) ListByUser(ctx context.Context, userID string) ([]store.Token, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+tokenCols+` FROM api_tokens WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, userID)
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
	res, err := r.q.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (r *tokens) TouchUsed(ctx context.Context, id string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = $1 WHERE id = $2`, ms(at), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}
