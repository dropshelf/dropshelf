package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// oauthGrants holds the OAuth sign-ins of design 2026-10-03. It takes the DB rather than a querier
// because three of its writes are a grant and a token together, and have to land or fail as one.
type oauthGrants struct{ db *DB }

const oauthGrantCols = "id, user_id, client_id, client_name, refresh_hash, refresh_sealed, prev_refresh_hash, rotated_at, idle_expires_at, expires_at, created_at, kind"

func scanOAuthGrant(r scanner) (*store.OAuthGrant, error) {
	var g store.OAuthGrant
	var prev sql.NullString
	var rotated sql.NullTime
	if err := r.Scan(&g.ID, &g.UserID, &g.ClientID, &g.ClientName, &g.RefreshHash, &g.RefreshSealed, &prev, &rotated,
		&g.IdleExpiresAt, &g.ExpiresAt, &g.CreatedAt, &g.Kind); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	if prev.Valid {
		g.PrevRefreshHash = &prev.String
	}
	g.RotatedAt = timePtr(rotated)
	g.IdleExpiresAt, g.ExpiresAt, g.CreatedAt = g.IdleExpiresAt.UTC(), g.ExpiresAt.UTC(), g.CreatedAt.UTC()
	return &g, nil
}

func (r *oauthGrants) tx(ctx context.Context, fn func(q querier) error) error {
	return r.db.Tx(ctx, func(tx store.Store) error { return fn(tx.(*DB).q) })
}

func (r *oauthGrants) Create(ctx context.Context, g *store.OAuthGrant, first *store.Token) error {
	return r.tx(ctx, func(q querier) error {
		_, err := q.ExecContext(ctx, `INSERT INTO oauth_grants (`+oauthGrantCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			g.ID, g.UserID, g.ClientID, g.ClientName, g.RefreshHash, g.RefreshSealed, nullStrPtr(g.PrevRefreshHash), msPtr(g.RotatedAt),
			ms(g.IdleExpiresAt), ms(g.ExpiresAt), ms(g.CreatedAt), grantKind(g.Kind))
		if isUnique(err) {
			return store.ErrConflict
		}
		if err != nil {
			return err
		}
		first.GrantID = &g.ID
		return insertToken(ctx, q, first)
	})
}

func (r *oauthGrants) GetByRefreshHash(ctx context.Context, hash string) (*store.OAuthGrant, bool, error) {
	g, err := scanOAuthGrant(r.db.q.QueryRowContext(ctx,
		`SELECT `+oauthGrantCols+` FROM oauth_grants WHERE refresh_hash = $1 OR prev_refresh_hash = $1`, hash))
	if err != nil {
		return nil, false, err
	}
	return g, g.RefreshHash != hash, nil
}

func (r *oauthGrants) Rotate(ctx context.Context, rot store.OAuthRotation) error {
	return r.tx(ctx, func(q querier) error {
		// The compare-and-swap on refresh_hash is the whole concurrency story: of two refreshes that
		// read the same grant, the second finds the hash already moved and changes nothing.
		res, err := q.ExecContext(ctx, `UPDATE oauth_grants SET prev_refresh_hash = refresh_hash, refresh_hash = $1, refresh_sealed = $2,
  rotated_at = $3, idle_expires_at = $4 WHERE id = $5 AND refresh_hash = $6`,
			rot.NewHash, rot.NewSealed, ms(rot.Now), ms(rot.IdleExpiresAt), rot.ID, rot.Expect)
		if err != nil {
			return err
		}
		if ok, err := affected(res); err != nil {
			return err
		} else if !ok {
			return r.goneOrConflict(ctx, q, rot.ID)
		}
		if _, err := q.ExecContext(ctx, `UPDATE api_tokens SET expires_at = $1 WHERE grant_id = $2 AND expires_at > $1`,
			ms(rot.SupersedeAt), rot.ID); err != nil {
			return err
		}
		return r.addToken(ctx, q, rot.ID, rot.Now, rot.Next)
	})
}

// goneOrConflict tells a compare-and-swap that lost a race from one aimed at a grant that has gone.
func (r *oauthGrants) goneOrConflict(ctx context.Context, q querier, id string) error {
	var one int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM oauth_grants WHERE id = $1`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return store.ErrNotFound
	}
	if err != nil {
		return err
	}
	return store.ErrConflict
}

func (r *oauthGrants) AddToken(ctx context.Context, id string, idleExpiresAt, now time.Time, next *store.Token) error {
	return r.tx(ctx, func(q querier) error {
		res, err := q.ExecContext(ctx, `UPDATE oauth_grants SET idle_expires_at = GREATEST(idle_expires_at, $1) WHERE id = $2`, ms(idleExpiresAt), id)
		if err != nil {
			return err
		}
		if err := affectedOrNotFound(res); err != nil {
			return err
		}
		return r.addToken(ctx, q, id, now, next)
	})
}

// addToken drops the grant's access tokens that have already expired and inserts next. The rows a
// grant holds are therefore its current token plus those superseded within the last SupersedeAt
// window, however long the client has been refreshing.
func (r *oauthGrants) addToken(ctx context.Context, q querier, id string, now time.Time, next *store.Token) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM api_tokens WHERE grant_id = $1 AND expires_at <= $2`, id, ms(now)); err != nil {
		return err
	}
	next.GrantID = &id
	return insertToken(ctx, q, next)
}

func (r *oauthGrants) Delete(ctx context.Context, id string) error {
	res, err := r.db.q.ExecContext(ctx, `DELETE FROM oauth_grants WHERE id = $1`, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (r *oauthGrants) ConsumeCode(ctx context.Context, jti string, expiresAt time.Time) error {
	_, err := r.db.q.ExecContext(ctx, `INSERT INTO oauth_codes (jti, expires_at) VALUES ($1, $2)`, jti, ms(expiresAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *oauthGrants) DeleteExpired(ctx context.Context, now time.Time, limit int) (int, error) {
	// A LIMIT of zero would select nothing and the reaper would never progress; a negative one is an
	// error. Either is a caller bug, answered with nothing done rather than a query that fails.
	if limit <= 0 {
		return 0, nil
	}
	// A code past its expiry is refused before anything looks for its record, so the record has
	// nothing left to guard.
	if _, err := r.db.q.ExecContext(ctx, `DELETE FROM oauth_codes WHERE jti IN (
  SELECT jti FROM oauth_codes WHERE expires_at <= $1 ORDER BY expires_at LIMIT $2)`, ms(now), limit); err != nil {
		return 0, err
	}
	res, err := r.db.q.ExecContext(ctx, `DELETE FROM oauth_grants WHERE id IN (
  SELECT id FROM oauth_grants WHERE LEAST(idle_expires_at, expires_at) <= $1 ORDER BY LEAST(idle_expires_at, expires_at) LIMIT $2)`,
		ms(now), limit)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func (r *oauthGrants) Get(ctx context.Context, id string) (*store.OAuthGrant, error) {
	return scanOAuthGrant(r.db.q.QueryRowContext(ctx, `SELECT `+oauthGrantCols+` FROM oauth_grants WHERE id = $1`, id))
}

func (r *oauthGrants) NewestLive(ctx context.Context, userID string, now time.Time) (*store.OAuthGrant, error) {
	return scanOAuthGrant(r.db.q.QueryRowContext(ctx, `SELECT `+oauthGrantCols+` FROM oauth_grants
		WHERE user_id = $1 AND kind = 'mcp' AND idle_expires_at > $2 AND expires_at > $2 ORDER BY created_at DESC, id DESC LIMIT 1`, userID, ms(now)))
}

// grantKind is the kind a grant is written with: MCP unless it says otherwise.
func grantKind(k string) string {
	if k == "" {
		return store.GrantKindMCP
	}
	return k
}
