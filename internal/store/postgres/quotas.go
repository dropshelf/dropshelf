package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/dropshelf/dropshelf/internal/store"
)

type quotas struct{ q querier }

func (r *quotas) Get(ctx context.Context, userID string) (*store.Quota, error) {
	var ms, mb sql.NullInt64
	err := r.q.QueryRowContext(ctx, `SELECT max_drops, max_live_bytes FROM user_quotas WHERE user_id = $1`, userID).Scan(&ms, &mb)
	if errors.Is(err, sql.ErrNoRows) {
		return &store.Quota{UserID: userID}, nil
	}
	if err != nil {
		return nil, err
	}
	return quotaOf(userID, ms, mb), nil
}

func (r *quotas) List(ctx context.Context) (map[string]*store.Quota, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT user_id, max_drops, max_live_bytes FROM user_quotas`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]*store.Quota{}
	for rows.Next() {
		var id string
		var ms, mb sql.NullInt64
		if err := rows.Scan(&id, &ms, &mb); err != nil {
			return nil, err
		}
		out[id] = quotaOf(id, ms, mb)
	}
	return out, rows.Err()
}

// quotaOf is a stored row as a Quota: a NULL column is a nil field, the instance default.
func quotaOf(userID string, ms, mb sql.NullInt64) *store.Quota {
	q := &store.Quota{UserID: userID}
	if ms.Valid {
		n := int(ms.Int64)
		q.MaxDrops = &n
	}
	if mb.Valid {
		q.MaxLiveBytes = &mb.Int64
	}
	return q
}

// Set upserts through INSERT ... SELECT from users, so a user that does not exist is zero rows and
// ErrNotFound rather than a foreign-key violation. The casts are there because a parameter in a
// select list has no type to infer from, and a NULL one would otherwise arrive as text.
func (r *quotas) Set(ctx context.Context, q *store.Quota) error {
	var ms, mb any
	if q.MaxDrops != nil {
		ms = *q.MaxDrops
	}
	if q.MaxLiveBytes != nil {
		mb = *q.MaxLiveBytes
	}
	res, err := r.q.ExecContext(ctx, `INSERT INTO user_quotas (user_id, max_drops, max_live_bytes)
		SELECT id, $1::integer, $2::bigint FROM users WHERE id = $3
		ON CONFLICT (user_id) DO UPDATE SET max_drops = EXCLUDED.max_drops, max_live_bytes = EXCLUDED.max_live_bytes`, ms, mb, q.UserID)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}
