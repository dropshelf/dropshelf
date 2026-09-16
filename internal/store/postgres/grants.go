package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/dropshelf/dropshelf/internal/store"
)

type grants struct{ q querier }

const grantCols = "site_id, email, user_id, role, added_by, added_at"

func scanGrant(r scanner) (*store.Grant, error) {
	var g store.Grant
	var userID sql.NullString
	if err := r.Scan(&g.SiteID, &g.Email, &userID, &g.Role, &g.AddedBy, &g.AddedAt); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	g.AddedAt = g.AddedAt.UTC()
	if userID.Valid {
		v := userID.String
		g.UserID = &v
	}
	return &g, nil
}

// Add resolves the address against the users table before inserting, so a colleague who already has
// an account can open the site on their next request rather than their next login.
func (r *grants) Add(ctx context.Context, g *store.Grant) error {
	email := store.CanonicalEmail(g.Email)
	var userID any
	var id string
	switch err := r.q.QueryRowContext(ctx, `SELECT id FROM users WHERE lower(email) = $1`, email).Scan(&id); {
	case err == nil:
		userID = id
	case errors.Is(err, sql.ErrNoRows):
		userID = nullStrPtr(g.UserID)
	default:
		return err
	}
	role := g.Role
	if role == "" {
		role = store.RoleViewer
	}
	_, err := r.q.ExecContext(ctx, `INSERT INTO site_grants (`+grantCols+`) VALUES ($1, $2, $3, $4, $5, $6)`,
		g.SiteID, email, userID, role, g.AddedBy, ms(g.AddedAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *grants) Remove(ctx context.Context, siteID, email string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM site_grants WHERE site_id = $1 AND email = $2`, siteID, store.CanonicalEmail(email))
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (r *grants) ListBySite(ctx context.Context, siteID string) ([]store.Grant, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+grantCols+` FROM site_grants WHERE site_id = $1 ORDER BY added_at, email`, siteID)
	if err != nil {
		return nil, err
	}
	// rows.Err below is what reports a failure in the iteration; Close only releases the connection
	// and repeats that same error, so it has nothing of its own to say.
	defer func() { _ = rows.Close() }()
	var out []store.Grant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

func (r *grants) Has(ctx context.Context, siteID, userID string) (bool, error) {
	var one int
	err := r.q.QueryRowContext(ctx, `SELECT 1 FROM site_grants WHERE site_id = $1 AND user_id = $2 LIMIT 1`, siteID, userID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// ResolveForUser fills in the unresolved grants for this address and leaves the resolved ones alone.
// The user_id IS NULL clause is what makes that second half true, and it is not decoration: a user
// may change the address on their row, and a different person may later sign in with the address
// they left. Without the clause that person's login would re-point the first user's already resolved
// grants at themselves, which hands them access somebody else was given.
func (r *grants) ResolveForUser(ctx context.Context, userID, email string) error {
	_, err := r.q.ExecContext(ctx, `UPDATE site_grants SET user_id = $1 WHERE email = $2 AND user_id IS NULL`, userID, store.CanonicalEmail(email))
	return err
}

func (r *grants) DeleteBySite(ctx context.Context, siteID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM site_grants WHERE site_id = $1`, siteID)
	return err
}
