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

func (r *users) Create(ctx context.Context, u *store.User) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO users (`+userCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		u.ID, u.Email, u.Name, u.Picture, u.IsAdmin, msPtr(u.DisabledAt), ms(u.CreatedAt), ms(u.LastLoginAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *users) Get(ctx context.Context, id string) (*store.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

func (r *users) GetByEmail(ctx context.Context, email string) (*store.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = $1`, email))
}

// Update writes every mutable column, disabled_at included. The two concurrent writers on a user row
// use UpdateProfile and SetDisabled instead: see the interface comments in package store. This driver
// is where that matters, because READ COMMITTED takes no row lock on the read that precedes the write.
func (r *users) Update(ctx context.Context, u *store.User) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET email = $1, name = $2, picture = $3, is_admin = $4, disabled_at = $5, last_login_at = $6 WHERE id = $7`,
		u.Email, u.Name, u.Picture, u.IsAdmin, msPtr(u.DisabledAt), ms(u.LastLoginAt), u.ID)
	if isUnique(err) {
		return store.ErrConflict
	}
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// UpdateProfile owns email, name, picture, is_admin and last_login_at. disabled_at is absent from the
// SET list on purpose: u.DisabledAt is whatever the caller read, and writing it back would revert a
// disable that committed in between.
func (r *users) UpdateProfile(ctx context.Context, u *store.User) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET email = $1, name = $2, picture = $3, is_admin = $4, last_login_at = $5 WHERE id = $6`,
		u.Email, u.Name, u.Picture, u.IsAdmin, ms(u.LastLoginAt), u.ID)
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
