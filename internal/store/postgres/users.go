package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type users struct{ q querier }

const userCols = "id, email, name, picture, is_admin, disabled_at, created_at, last_login_at, bio, avatar_hash, avatar_type, sessions_valid_after, agent_read_comments_at"

// userSelect reads groups as JSON, which database/sql scans into bytes on every driver.
const userSelect = userCols + ", to_json(groups)"

func scanUser(r scanner) (*store.User, error) {
	var u store.User
	var disabled sql.NullTime
	var avatarHash sql.NullString
	var validAfter, agentRead sql.NullTime
	var groups []byte
	if err := r.Scan(&u.ID, &u.Email, &u.Name, &u.Picture, &u.IsAdmin, &disabled, &u.CreatedAt, &u.LastLoginAt, &u.Bio, &avatarHash, &u.AvatarType, &validAfter, &agentRead, &groups); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	if err := json.Unmarshal(groups, &u.Groups); err != nil {
		return nil, err
	}
	if u.Groups == nil {
		u.Groups = []string{}
	}
	u.CreatedAt, u.LastLoginAt = u.CreatedAt.UTC(), u.LastLoginAt.UTC()
	u.DisabledAt = timePtr(disabled)
	u.SessionsValidAfter = timePtr(validAfter)
	u.AgentReadCommentsAt = timePtr(agentRead)
	if avatarHash.Valid {
		u.AvatarHash = &avatarHash.String
	}
	return &u, nil
}

// Create stores the canonical form of the address, not the form the caller passed, so one address is
// one row whatever case or spacing reaches this method. u itself is left alone.
func (r *users) Create(ctx context.Context, u *store.User) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO users (`+userCols+`, groups) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14::text[])`,
		u.ID, store.CanonicalEmail(u.Email), u.Name, u.Picture, u.IsAdmin, msPtr(u.DisabledAt), ms(u.CreatedAt), ms(u.LastLoginAt),
		u.Bio, nullStrPtr(u.AvatarHash), u.AvatarType, msPtr(u.SessionsValidAfter), msPtr(u.AgentReadCommentsAt), groupsArg(u.Groups))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *users) Get(ctx context.Context, id string) (*store.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT `+userSelect+` FROM users WHERE id = $1`, id))
}

func (r *users) GetMany(ctx context.Context, ids []string) (map[string]*store.User, error) {
	out := map[string]*store.User{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.q.QueryContext(ctx, `SELECT `+userSelect+` FROM users WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out[u.ID] = u
	}
	return out, rows.Err()
}

// GetByEmail canonicalises the argument in Go and compares it against the same lower(email) the
// users_email_lower unique index is built on. Canonicalising here rather than leaning on Postgres's
// lower() is what keeps this driver's answer independent of how the cluster was initialised: every
// stored address is already canonical, so lower(email) is the identity on it. The store's own
// contract is what guarantees one address is one row, so a caller that did not canonicalise finds
// the row rather than being told the address is free.
func (r *users) GetByEmail(ctx context.Context, email string) (*store.User, error) {
	return scanUser(r.q.QueryRowContext(ctx, `SELECT `+userSelect+` FROM users WHERE lower(email) = $1`, store.CanonicalEmail(email)))
}

// UpdateProfile owns email, name, picture, is_admin and last_login_at. disabled_at is absent from the
// SET list on purpose: u.DisabledAt is whatever the caller read, and writing it back would revert a
// disable that committed in between. The address is canonicalised as it is in Create, so a profile
// move cannot leave a non-canonical row behind for a later lookup to miss.
func (r *users) UpdateProfile(ctx context.Context, u *store.User) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET email = $1, name = $2, picture = $3, is_admin = $4, last_login_at = $5, groups = $7::text[] WHERE id = $6`,
		store.CanonicalEmail(u.Email), u.Name, u.Picture, u.IsAdmin, ms(u.LastLoginAt), u.ID, groupsArg(u.Groups))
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

// SetSessionsValidAfter owns sessions_valid_after and nothing else, for the reason SetDisabled owns
// disabled_at: a login that read the row before this write must not carry the old NULL back.
func (r *users) SetSessionsValidAfter(ctx context.Context, id string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET sessions_valid_after = $1 WHERE id = $2`, ms(at), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// SetProfile owns bio and touches no other column, so a login's profile write survives it and it
// survives the login's.
func (r *users) SetProfile(ctx context.Context, id, bio string) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET bio = $1 WHERE id = $2`, bio, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// SetAvatar owns avatar_hash and avatar_type and touches no other column. A nil hash clears both:
// a type left behind would describe an object that is no longer there. The type is coerced here
// rather than trusted from the caller, so "no avatar" has one shape in the table whatever a caller
// passes alongside the nil.
func (r *users) SetAvatar(ctx context.Context, id string, hash *string, contentType string) error {
	if hash == nil {
		contentType = ""
	}
	res, err := r.q.ExecContext(ctx, `UPDATE users SET avatar_hash = $1, avatar_type = $2 WHERE id = $3`, nullStrPtr(hash), contentType, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// List reads the whole table in one query, ordered by the canonical address every row holds.
func (r *users) List(ctx context.Context) ([]store.User, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+userSelect+` FROM users ORDER BY email`)
	if err != nil {
		return nil, err
	}
	// rows.Err below is what reports a failure in the iteration; Close only releases the connection
	// and repeats that same error, so it has nothing of its own to say.
	defer func() { _ = rows.Close() }()
	var out []store.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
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

func (r *users) MarkAgentReadComments(ctx context.Context, id string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE users SET agent_read_comments_at = COALESCE(agent_read_comments_at, $2) WHERE id = $1`, id, ms(at))
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// groupsArg is a nil slice as an empty array, which the column's NOT NULL needs.
func groupsArg(g []string) []string {
	if g == nil {
		return []string{}
	}
	return g
}

func (r *users) KnownGroups(ctx context.Context) ([]string, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT DISTINCT g FROM users, unnest(groups) AS g ORDER BY g`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
