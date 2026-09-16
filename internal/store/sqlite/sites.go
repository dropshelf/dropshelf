package sqlite

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// sites reads and writes the sites table. inTx says whether q is a transaction, which is what
// Update requires; see store.SiteRepo.
type sites struct {
	q    querier
	inTx bool
}

const siteCols = "id, slug, owner_id, current_deploy_id, retention_days, expires_at, created_at, updated_at, deleted_at, deleted_reason, lease_until, visibility"

func scanSite(r scanner) (*store.Site, error) {
	var s store.Site
	var cur, deletedReason sql.NullString
	var days sql.NullInt64
	var expires, deleted, lease sql.NullString
	var created, updated string
	if err := r.Scan(&s.ID, &s.Slug, &s.OwnerID, &cur, &days, &expires, &created, &updated, &deleted, &deletedReason, &lease, &s.Visibility); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	if cur.Valid {
		v := cur.String
		s.CurrentDeployID = &v
	}
	if days.Valid {
		v := int(days.Int64)
		s.RetentionDays = &v
	}
	s.DeletedReason = deletedReason.String
	var err error
	if s.ExpiresAt, err = decNull(expires); err != nil {
		return nil, err
	}
	if s.CreatedAt, err = dec(created); err != nil {
		return nil, err
	}
	if s.UpdatedAt, err = dec(updated); err != nil {
		return nil, err
	}
	if s.DeletedAt, err = decNull(deleted); err != nil {
		return nil, err
	}
	if s.LeaseUntil, err = decNull(lease); err != nil {
		return nil, err
	}
	return &s, nil
}

func scanSites(rows *sql.Rows) ([]store.Site, error) {
	// rows.Err below is what reports a failure in the iteration; Close only releases the connection
	// and repeats that same error, so it has nothing of its own to say.
	defer func() { _ = rows.Close() }()
	var out []store.Site
	for rows.Next() {
		s, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

func (r *sites) Create(ctx context.Context, s *store.Site) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO sites (`+siteCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Slug, s.OwnerID, nullStrPtr(s.CurrentDeployID), nullInt(s.RetentionDays), encPtr(s.ExpiresAt),
		enc(s.CreatedAt), enc(s.UpdatedAt), encPtr(s.DeletedAt), nullStr(s.DeletedReason), encPtr(s.LeaseUntil), visibilityOrPublic(s.Visibility))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *sites) Get(ctx context.Context, id string) (*store.Site, error) {
	return scanSite(r.q.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites WHERE id = ?`, id))
}

func (r *sites) GetBySlug(ctx context.Context, slug string) (*store.Site, error) {
	return scanSite(r.q.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites WHERE slug = ? AND deleted_at IS NULL`, slug))
}

// GetBySlugIncludingDeleted answers the site host's lookup: the live row when there is one, else the
// newest deleted one. The first sort key is a boolean, 0 for a live row, so ascending puts that row
// ahead of every deleted one, and sites_slug_live allows at most one of them, so nothing after the
// first key can change the answer when a live row exists. Among deleted rows the second key orders
// by deleted_at descending, which is chronological here because time.go's layout is fixed-width UTC
// text, so the string comparison is a time comparison.
func (r *sites) GetBySlugIncludingDeleted(ctx context.Context, slug string) (*store.Site, error) {
	return scanSite(r.q.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites WHERE slug = ?
		ORDER BY (deleted_at IS NOT NULL), deleted_at DESC LIMIT 1`, slug))
}

func (r *sites) CountLiveByOwner(ctx context.Context, ownerID string) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE owner_id = ? AND deleted_at IS NULL`, ownerID).Scan(&n)
	return n, err
}

func (r *sites) CountLive(ctx context.Context) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}

// LockOwner takes nothing. Every transaction on this driver begins BEGIN IMMEDIATE, so a second
// writer is already waiting at BEGIN and the count that follows cannot run beside another request's
// insert. The contract is still checked, so a caller that would get no exclusion on Postgres is
// caught by this driver's suite too rather than only by the one that needs a live backend.
func (r *sites) LockOwner(_ context.Context, _ string) error {
	if !r.inTx {
		return store.ErrOutsideTx
	}
	return nil
}

// Update writes the mutable columns of a live row. Lifecycle columns (deleted_at, deleted_reason,
// lease_until) belong to SoftDelete, SoftDeleteUnpublished, ClaimExpired and ClaimForPurge, so
// Update never touches them and never matches a soft-deleted row: a caller holding a Site loaded
// before a concurrent delete cannot resurrect it or clear a purge lease that a worker is already
// acting on.
//
// Every other column it writes comes from s under no version guard, so it is refused outside a
// transaction: a row read before the write is a row something else may have moved, and current_deploy_id
// is the column the serving path's whole argument rests on. store.SiteRepo has the case that made this
// a guard rather than a comment, and the case that made the guard insufficient on the other driver,
// which is why the flip publishes through the field-scoped writes below and this has no production
// caller left.
func (r *sites) Update(ctx context.Context, s *store.Site) error {
	if !r.inTx {
		return store.ErrWholeRowOutsideTx
	}
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET slug = ?, owner_id = ?, current_deploy_id = ?, retention_days = ?, expires_at = ?,
		updated_at = ?, visibility = ? WHERE id = ? AND deleted_at IS NULL`,
		s.Slug, s.OwnerID, nullStrPtr(s.CurrentDeployID), nullInt(s.RetentionDays), encPtr(s.ExpiresAt),
		enc(s.UpdatedAt), visibilityOrPublic(s.Visibility), s.ID)
	if isUnique(err) {
		return store.ErrConflict
	}
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// SetCurrentDeploy writes the flip's own column and updated_at, by id, on a live row whose pointer
// is still expectPrev. It names them in the statement rather than taking a Site, so no column a
// caller read earlier can ride along: the retention columns are not in this UPDATE at all.
// store.SiteRepo says what a publication reads afterwards, and what the pointer condition is for.
//
// IS is SQLite's null-safe comparison, so a nil expectPrev matches a row that points nowhere yet
// and nothing else. It is the same test Postgres spells IS NOT DISTINCT FROM.
//
// A write that does not fire is two different facts, and telling them apart is what the read below
// is for: a row that is gone or soft-deleted is ErrNotFound, which is what fails a flip whose site
// was deleted while its deploy was running, and a row that is there with a different pointer is
// false, which is the caller's race to answer. The read is only made on that path, so the firing
// path is one statement as before.
func (r *sites) SetCurrentDeploy(ctx context.Context, id, deployID string, expectPrev *string, at time.Time) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET current_deploy_id = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL AND current_deploy_id IS ?`,
		deployID, enc(at), id, nullStrPtr(expectPrev))
	if err != nil {
		return false, err
	}
	fired, err := affected(res)
	if err != nil || fired {
		return fired, err
	}
	var found string
	err = r.q.QueryRowContext(ctx, `SELECT id FROM sites WHERE id = ? AND deleted_at IS NULL`, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, store.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	return false, nil
}

// SetRetention writes the retention change's own two columns and updated_at, by id, on a live row.
// It names them in the statement rather than taking a Site, so no column a caller read earlier can
// ride along: the deploy pointer is not in this UPDATE at all.
func (r *sites) SetRetention(ctx context.Context, id string, days *int, expiresAt *time.Time, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET retention_days = ?, expires_at = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, nullInt(days), encPtr(expiresAt), enc(at), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// visibilityOrPublic is the column default applied in Go too, so a Site built without the field,
// which every caller from before the column is, stores what the migration gave existing rows.
func visibilityOrPublic(v string) string {
	if v == "" {
		return store.VisibilityPublic
	}
	return v
}

// SetSlug writes the rename's own column and updated_at, by id, on a live row. The partial unique
// index on live slugs is what decides a conflict, so a deleted row's name is free here as it is for
// Create.
func (r *sites) SetSlug(ctx context.Context, id, slug string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET slug = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, slug, enc(at), id)
	if isUnique(err) {
		return store.ErrConflict
	}
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// SetVisibility writes visibility and updated_at, by id, on a live row, and nothing else.
func (r *sites) SetVisibility(ctx context.Context, id, visibility string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET visibility = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, visibility, enc(at), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// ExistingSlugs answers for the live rows among the given names in one query, so the suggester makes
// one round trip for a dozen candidates rather than a dozen.
func (r *sites) ExistingSlugs(ctx context.Context, slugs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(slugs) == 0 {
		return out, nil
	}
	args := make([]any, len(slugs))
	for i, s := range slugs {
		args[i] = s
	}
	in := strings.TrimSuffix(strings.Repeat("?, ", len(slugs)), ", ")
	rows, err := r.q.QueryContext(ctx, `SELECT slug FROM sites WHERE deleted_at IS NULL AND slug IN (`+in+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out[s] = true
	}
	return out, rows.Err()
}

// SoftDeleteUnpublished is SoftDelete with the never-published condition in the same statement, so
// a flip that commits while a failure path is deciding cannot have its site deleted underneath it.
// A draft counts as something to lose as much as a live deploy does, so a site holding a ready
// deploy is refused here too, and by the same statement for the same reason.
func (r *sites) SoftDeleteUnpublished(ctx context.Context, id, reason string, at time.Time) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET deleted_at = ?, deleted_reason = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL AND current_deploy_id IS NULL
		AND NOT EXISTS (SELECT 1 FROM deploys d WHERE d.site_id = sites.id AND d.status = 'ready')`, enc(at), reason, enc(at), id)
	if err != nil {
		return false, err
	}
	return affected(res)
}

func (r *sites) SoftDelete(ctx context.Context, id, reason string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET deleted_at = ?, deleted_reason = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		enc(at), reason, enc(at), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (r *sites) ClaimExpired(ctx context.Context, now time.Time, limit int) ([]store.Site, error) {
	rows, err := r.q.QueryContext(ctx, `UPDATE sites SET deleted_at = ?, deleted_reason = ?, updated_at = ?
		WHERE id IN (SELECT id FROM sites WHERE expires_at IS NOT NULL AND expires_at < ? AND deleted_at IS NULL ORDER BY expires_at LIMIT ?)
		RETURNING `+siteCols, enc(now), store.ReasonExpired, enc(now), enc(now), limit)
	if err != nil {
		return nil, err
	}
	return scanSites(rows)
}

func (r *sites) ClaimForPurge(ctx context.Context, deletedBefore, now, leaseUntil time.Time, limit int) ([]store.Site, error) {
	rows, err := r.q.QueryContext(ctx, `UPDATE sites SET lease_until = ?
		WHERE id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL AND deleted_at <= ?
			AND (lease_until IS NULL OR lease_until < ?) ORDER BY deleted_at LIMIT ?)
		RETURNING `+siteCols, enc(leaseUntil), enc(deletedBefore), enc(now), limit)
	if err != nil {
		return nil, err
	}
	return scanSites(rows)
}

func (r *sites) HardDelete(ctx context.Context, id string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// Listing: keyset pagination on (updated_at DESC, id DESC).

func clampLimit(n int) int {
	switch {
	case n <= 0:
		return 50
	case n > 200:
		return 200
	}
	return n
}

func encodeCursor(updatedAt, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(updatedAt + "|" + id))
}

// idLen is the length of a ULID in Crockford base32, the form every id column holds.
const idLen = 26

// decodeCursor reverses encodeCursor. Every failure wraps store.ErrInvalidCursor so the API layer
// can answer 400 instead of 500, and the halves are checked rather than trusted: an attacker-supplied
// cursor reaches the WHERE clause as a bound parameter, but a nonsense one should be rejected, not
// silently paginate from an impossible position.
func decodeCursor(c string) (updatedAt, id string, err error) {
	if c == "" {
		return "", "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return "", "", fmt.Errorf("%w: not base64url", store.ErrInvalidCursor)
	}
	var ok bool
	updatedAt, id, ok = strings.Cut(string(b), "|")
	if !ok {
		return "", "", fmt.Errorf("%w: expected updatedAt|id", store.ErrInvalidCursor)
	}
	if _, err := dec(updatedAt); err != nil {
		return "", "", fmt.Errorf("%w: bad timestamp", store.ErrInvalidCursor)
	}
	if len(id) != idLen {
		return "", "", fmt.Errorf("%w: bad id", store.ErrInvalidCursor)
	}
	return updatedAt, id, nil
}

// likeEscaper neutralises the LIKE metacharacters in a user-supplied query, so Query: "_" matches a
// literal underscore instead of every one-character slug. Paired with ESCAPE '\', which SQLite and
// Postgres both accept.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (r *sites) list(ctx context.Context, where string, args []any, opts store.ListOptions) (store.Page[store.Site], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	conds := []string{"deleted_at IS NULL"}
	if where != "" {
		conds = append(conds, where)
	}
	if opts.Query != "" {
		conds = append(conds, `slug LIKE ? ESCAPE '\'`)
		args = append(args, "%"+likeEscaper.Replace(strings.ToLower(opts.Query))+"%")
	}
	if opts.VisibleTo != "" {
		conds = append(conds, `(visibility = 'public' OR owner_id = ? OR (visibility = 'restricted'
			AND EXISTS (SELECT 1 FROM site_grants g WHERE g.site_id = sites.id AND g.user_id = ?)))`)
		args = append(args, opts.VisibleTo, opts.VisibleTo)
	}
	if cu != "" {
		conds = append(conds, "(updated_at < ? OR (updated_at = ? AND id < ?))")
		args = append(args, cu, cu, cid)
	}
	args = append(args, limit+1)
	rows, err := r.q.QueryContext(ctx, `SELECT `+siteCols+` FROM sites WHERE `+strings.Join(conds, " AND ")+
		` ORDER BY updated_at DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	items, err := scanSites(rows)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	page := store.Page[store.Site]{Items: items}
	if len(items) > limit {
		last := items[limit-1]
		page.Items = items[:limit]
		page.NextCursor = encodeCursor(enc(last.UpdatedAt), last.ID)
	}
	return page, nil
}

func (r *sites) ListByOwner(ctx context.Context, ownerID string, opts store.ListOptions) (store.Page[store.Site], error) {
	return r.list(ctx, "owner_id = ?", []any{ownerID}, opts)
}

func (r *sites) ListAll(ctx context.Context, opts store.ListOptions) (store.Page[store.Site], error) {
	return r.list(ctx, "", nil, opts)
}
