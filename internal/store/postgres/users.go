package postgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type users struct{ q querier }

const userCols = "id, email, name, picture, is_admin, disabled_at, created_at, last_login_at"

func scanUser(r scanner) (*store.User, error) {
	var u store.User
	var disabled sql.NullTime
	if err := r.Scan(&u.ID, &u.Email, &u.Name, &u.Picture, &u.IsAdmin, &disabled, &u.CreatedAt, &u.LastLoginAt); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	u.CreatedAt, u.LastLoginAt = u.CreatedAt.UTC(), u.LastLoginAt.UTC()
	u.DisabledAt = timePtr(disabled)
	return &u, nil
}

// Create stores the canonical form of the address, not the form the caller passed, so one address is
// one row whatever case or spacing reaches this method. u itself is left alone.
func (r *users) Create(ctx context.Context, u *store.User) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO users (`+userCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		u.ID, store.CanonicalEmail(u.Email), u.Name, u.Picture, u.IsAdmin, msPtr(u.DisabledAt), ms(u.CreatedAt), ms(u.LastLoginAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *users) Get(ctx context.Context, id string) (*store.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

// GetByEmail canonicalises the argument in Go and compares it against the same lower(email) the
// unique index in migration 0002 is built on. Canonicalising here rather than leaning on Postgres's
// lower() is what keeps this driver's answer independent of how the cluster was initialised, and
// identical to the SQLite driver's: every stored address is already canonical, so lower(email) is
// the identity on it. The store's own contract is what guarantees one address is one row, so a
// caller that did not canonicalise finds the row rather than being told the address is free.
func (r *users) GetByEmail(ctx context.Context, email string) (*store.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE lower(email) = $1`, store.CanonicalEmail(email)))
}

// UpdateProfile owns email, name, picture, is_admin and last_login_at. disabled_at is absent from the
// SET list on purpose: u.DisabledAt is whatever the caller read, and writing it back would revert a
// disable that committed in between. The address is canonicalised as it is in Create, so a profile
// move cannot leave a non-canonical row behind for a later lookup to miss.
func (r *users) UpdateProfile(ctx context.Context, u *store.User) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET email = $1, name = $2, picture = $3, is_admin = $4, last_login_at = $5 WHERE id = $6`,
		store.CanonicalEmail(u.Email), u.Name, u.Picture, u.IsAdmin, ms(u.LastLoginAt), u.ID)
	if isUnique(err) {
		return store.ErrConflict
	}
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// SetDisabled owns disabled_at and touches no other column, so a concurrent login's profile write
// survives it.
func (r *users) SetDisabled(ctx context.Context, id string, at *time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET disabled_at = $1 WHERE id = $2`, msPtr(at), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

type identities struct{ q querier }

func (r *identities) Get(ctx context.Context, subject string) (*store.Identity, error) {
	var id store.Identity
	err := r.q.QueryRowContext(ctx, `SELECT subject, user_id, created_at, last_login_at FROM user_identities WHERE subject = $1`, subject).
		Scan(&id.Subject, &id.UserID, &id.CreatedAt, &id.LastLoginAt)
	if err != nil {
		return nil, notFoundIfNoRows(err)
	}
	id.CreatedAt, id.LastLoginAt = id.CreatedAt.UTC(), id.LastLoginAt.UTC()
	return &id, nil
}

func (r *identities) Create(ctx context.Context, id *store.Identity) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO user_identities (subject, user_id, created_at, last_login_at) VALUES ($1, $2, $3, $4)`,
		id.Subject, id.UserID, ms(id.CreatedAt), ms(id.LastLoginAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *identities) Touch(ctx context.Context, subject string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE user_identities SET last_login_at = $1 WHERE subject = $2`, ms(at), subject)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}
