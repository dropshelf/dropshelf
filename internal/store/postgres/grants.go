package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/dropshelf/dropshelf/internal/store"
)

type grants struct{ q querier }

const grantCols = "drop_id, email, user_id, role, added_by, added_at"

func scanGrant(r scanner) (*store.Grant, error) {
	var g store.Grant
	var userID sql.NullString
	if err := r.Scan(&g.DropID, &g.Email, &userID, &g.Role, &g.AddedBy, &g.AddedAt); err != nil {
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
// an account can open the drop on their next request rather than their next login.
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
	insertRole := role
	if insertRole == "" {
		insertRole = store.RoleViewer
	}
	// An empty role on conflict keeps what is stored, so re-adding an editor without naming a role
	// never demotes them. added_by and added_at stay those of the first add, and a resolved user_id is
	// never re-pointed, for the reason ResolveForUser gives; a pending one is filled when a user now holds
	// the address.
	_, err := r.q.ExecContext(ctx, `INSERT INTO drop_grants (`+grantCols+`) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (drop_id, email) DO UPDATE SET role = CASE WHEN $7 = '' THEN drop_grants.role ELSE $7 END,
			user_id = COALESCE(drop_grants.user_id, EXCLUDED.user_id)`,
		g.DropID, email, userID, insertRole, g.AddedBy, ms(g.AddedAt), role)
	return err
}

func (r *grants) Remove(ctx context.Context, dropID, email string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM drop_grants WHERE drop_id = $1 AND email = $2`, dropID, store.CanonicalEmail(email))
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (r *grants) ListByDrop(ctx context.Context, dropID string) ([]store.Grant, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+grantCols+` FROM drop_grants WHERE drop_id = $1 ORDER BY added_at, email`, dropID)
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

func (r *grants) CountByDrop(ctx context.Context, dropID string) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT count(*) FROM drop_grants WHERE drop_id = $1`, dropID).Scan(&n)
	return n, err
}

// Role answers the stronger role when one user holds two resolved grants on a drop, which happens when
// a login rewrites their address and the grant to the old one stays theirs.
func (r *grants) Role(ctx context.Context, dropID, userID string) (string, error) {
	var role string
	err := r.q.QueryRowContext(ctx, `SELECT role FROM drop_grants WHERE drop_id = $1 AND user_id = $2 ORDER BY (role = 'editor') DESC LIMIT 1`, dropID, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// RolesFor is Role for a page of drops in one statement, so a listing costs one lookup and not one
// per row.
func (r *grants) RolesFor(ctx context.Context, userID string, dropIDs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(dropIDs) == 0 || userID == "" {
		return out, nil
	}
	rows, err := r.q.QueryContext(ctx, `SELECT DISTINCT ON (drop_id) drop_id, role FROM drop_grants WHERE user_id = $1 AND drop_id = ANY($2)
		ORDER BY drop_id, (role = 'editor') DESC`, userID, dropIDs)
	if err != nil {
		return nil, err
	}
	// rows.Err below reports a failure in the iteration; Close only releases the connection.
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, role string
		if err := rows.Scan(&id, &role); err != nil {
			return nil, err
		}
		out[id] = role
	}
	return out, rows.Err()
}

// ResolveForUser fills in the unresolved grants for this address and leaves the resolved ones alone.
// The user_id IS NULL clause is what makes that second half true, and it is not decoration: a user
// may change the address on their row, and a different person may later sign in with the address
// they left. Without the clause that person's login would re-point the first user's already resolved
// grants at themselves, which hands them access somebody else was given.
func (r *grants) ResolveForUser(ctx context.Context, userID, email string) error {
	_, err := r.q.ExecContext(ctx, `UPDATE drop_grants SET user_id = $1 WHERE email = $2 AND user_id IS NULL`, userID, store.CanonicalEmail(email))
	return err
}

func (r *grants) DeleteByDrop(ctx context.Context, dropID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM drop_grants WHERE drop_id = $1`, dropID)
	return err
}
