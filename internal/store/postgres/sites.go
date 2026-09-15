package postgres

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
	var cur, reason sql.NullString
	var days sql.NullInt64
	var expires, deleted, lease sql.NullTime
	if err := r.Scan(&s.ID, &s.Slug, &s.OwnerID, &cur, &days, &expires, &s.CreatedAt, &s.UpdatedAt, &deleted, &reason, &lease, &s.Visibility); err != nil {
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
	s.DeletedReason = reason.String
	s.CreatedAt, s.UpdatedAt = s.CreatedAt.UTC(), s.UpdatedAt.UTC()
	s.ExpiresAt, s.DeletedAt, s.LeaseUntil = timePtr(expires), timePtr(deleted), timePtr(lease)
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
	_, err := r.q.ExecContext(ctx, `INSERT INTO sites (`+siteCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		s.ID, s.Slug, s.OwnerID, nullStrPtr(s.CurrentDeployID), nullInt(s.RetentionDays), msPtr(s.ExpiresAt),
		ms(s.CreatedAt), ms(s.UpdatedAt), msPtr(s.DeletedAt), nullStr(s.DeletedReason), msPtr(s.LeaseUntil), visibilityOrPublic(s.Visibility))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *sites) Get(ctx context.Context, id string) (*store.Site, error) {
	return scanSite(r.q.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites WHERE id = $1`, id))
}

func (r *sites) GetBySlug(ctx context.Context, slug string) (*store.Site, error) {
	return scanSite(r.q.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites WHERE slug = $1 AND deleted_at IS NULL`, slug))
}

// GetBySlugIncludingDeleted answers the site host's lookup: the live row when there is one, else the
// newest deleted one. The first sort key is a boolean, false for a live row, so ascending puts that
// row ahead of every deleted one, and sites_slug_live allows at most one of them, so nothing after
// the first key can change the answer when a live row exists. Among deleted rows the second key
// orders by deleted_at descending; their deleted_at is never null, so the driver's choice of where
// nulls sort never comes into it.
func (r *sites) GetBySlugIncludingDeleted(ctx context.Context, slug string) (*store.Site, error) {
	return scanSite(r.q.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites WHERE slug = $1
		ORDER BY (deleted_at IS NOT NULL), deleted_at DESC LIMIT 1`, slug))
}

func (r *sites) CountLiveByOwner(ctx context.Context, ownerID string) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE owner_id = $1 AND deleted_at IS NULL`, ownerID).Scan(&n)
	return n, err
}

func (r *sites) CountLive(ctx context.Context) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE deleted_at IS NULL`).Scan(&n)
	return n, err
}

// LockOwner takes the transaction-scoped advisory lock that makes CountLiveByOwner authoritative
// for this owner. hashtext maps the owner id onto the single bigint an advisory lock is keyed by; a
// collision serialises two owners who have nothing to do with each other, which costs one of them a
// wait and can never admit a site the limit should have refused.
func (r *sites) LockOwner(ctx context.Context, ownerID string) error {
	if !r.inTx {
		return store.ErrOutsideTx
	}
	_, err := r.q.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, ownerID)
	return err
}

// Update writes the mutable columns of a live row and never the lifecycle ones, so a stale Site can
// neither resurrect a deleted row nor clear a lease a purge worker holds.
//
// Every column it writes comes from s under no version guard, so it is refused outside a transaction:
// a row read before the write is a row something else may have moved, and current_deploy_id is the
// column the serving path's whole argument rests on. store.SiteRepo has the case that made this a
// guard rather than a comment, and the case that made the guard insufficient: a re-read inside a
// READ COMMITTED transaction takes no row lock either, so the flip publishes through the two
// field-scoped writes below instead and this has no production caller left.
func (r *sites) Update(ctx context.Context, s *store.Site) error {
	if !r.inTx {
		return store.ErrWholeRowOutsideTx
	}
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET slug = $1, owner_id = $2, current_deploy_id = $3, retention_days = $4, expires_at = $5,
		updated_at = $6, visibility = $7 WHERE id = $8 AND deleted_at IS NULL`,
		s.Slug, s.OwnerID, nullStrPtr(s.CurrentDeployID), nullInt(s.RetentionDays), msPtr(s.ExpiresAt), ms(s.UpdatedAt),
		visibilityOrPublic(s.Visibility), s.ID)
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
//
// IS NOT DISTINCT FROM is the null-safe comparison, so a nil expectPrev matches a row that points
// nowhere yet and nothing else; a plain = would evaluate to null there and match no row at all.
// Under READ COMMITTED an UPDATE that has to wait for another transaction's lock re-evaluates its
// condition against the row that transaction committed, which is what makes this the exclusion two
// publications on a site with no live deploy meet.
//
// A statement that fires also takes the row's write lock for the rest of the transaction it runs
// in, which is what lets the flip read the retention the row actually holds afterwards.
// store.SiteRepo says why a publication needs that.
//
// A write that does not fire is two different facts, and the read below tells them apart: a row
// that is gone or soft-deleted is ErrNotFound, and a row that is there with a different pointer is
// false. It is only made on that path, so the firing path is one statement as before.
func (r *sites) SetCurrentDeploy(ctx context.Context, id, deployID string, expectPrev *string, at time.Time) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET current_deploy_id = $1, updated_at = $2
		WHERE id = $3 AND deleted_at IS NULL AND current_deploy_id IS NOT DISTINCT FROM $4`,
		deployID, ms(at), id, nullStrPtr(expectPrev))
	if err != nil {
		return false, err
	}
	fired, err := affected(res)
	if err != nil || fired {
		return fired, err
	}
	var found string
	err = r.q.QueryRowContext(ctx, `SELECT id FROM sites WHERE id = $1 AND deleted_at IS NULL`, id).Scan(&found)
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
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET retention_days = $1, expires_at = $2, updated_at = $3
		WHERE id = $4 AND deleted_at IS NULL`, nullInt(days), msPtr(expiresAt), ms(at), id)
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
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET slug = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL`, slug, ms(at), id)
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
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET visibility = $1, updated_at = $2 WHERE id = $3 AND deleted_at IS NULL`, visibility, ms(at), id)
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
	ph := make([]string, len(slugs))
	for i, s := range slugs {
		args[i] = s
		ph[i] = fmt.Sprintf("$%d", i+1)
	}
	rows, err := r.q.QueryContext(ctx, `SELECT slug FROM sites WHERE deleted_at IS NULL AND slug IN (`+strings.Join(ph, ", ")+`)`, args...)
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

func (r *sites) SoftDelete(ctx context.Context, id, reason string, at time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET deleted_at = $1, deleted_reason = $2, updated_at = $1 WHERE id = $3 AND deleted_at IS NULL`,
		ms(at), reason, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// SoftDeleteUnpublished is SoftDelete with the never-published condition in the same statement, so
// a flip that commits while a failure path is deciding cannot have its site deleted underneath it.
// A draft counts as something to lose as much as a live deploy does, so a site holding a ready
// deploy is refused here too, and by the same statement for the same reason.
func (r *sites) SoftDeleteUnpublished(ctx context.Context, id, reason string, at time.Time) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE sites SET deleted_at = $1, deleted_reason = $2, updated_at = $1
		WHERE id = $3 AND deleted_at IS NULL AND current_deploy_id IS NULL
		AND NOT EXISTS (SELECT 1 FROM deploys d WHERE d.site_id = sites.id AND d.status = 'ready')`, ms(at), reason, id)
	if err != nil {
		return false, err
	}
	return affected(res)
}

func (r *sites) ClaimExpired(ctx context.Context, now time.Time, limit int) ([]store.Site, error) {
	rows, err := r.q.QueryContext(ctx, `UPDATE sites SET deleted_at = $1, deleted_reason = $2, updated_at = $1
		WHERE id IN (SELECT id FROM sites WHERE expires_at IS NOT NULL AND expires_at < $1 AND deleted_at IS NULL
			ORDER BY expires_at LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING `+siteCols, ms(now), store.ReasonExpired, limit)
	if err != nil {
		return nil, err
	}
	return scanSites(rows)
}

func (r *sites) ClaimForPurge(ctx context.Context, deletedBefore, now, leaseUntil time.Time, limit int) ([]store.Site, error) {
	rows, err := r.q.QueryContext(ctx, `UPDATE sites SET lease_until = $1
		WHERE id IN (SELECT id FROM sites WHERE deleted_at IS NOT NULL AND deleted_at <= $2
			AND (lease_until IS NULL OR lease_until < $3) ORDER BY deleted_at LIMIT $4 FOR UPDATE SKIP LOCKED)
		RETURNING `+siteCols, ms(leaseUntil), ms(deletedBefore), ms(now), limit)
	if err != nil {
		return nil, err
	}
	return scanSites(rows)
}

func (r *sites) HardDelete(ctx context.Context, id string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM sites WHERE id = $1`, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// Listing: keyset pagination on (updated_at DESC, id DESC). The cursor carries the timestamp in the
// SQLite driver's fixed-width layout, so a cursor from either driver has one shape and the
// millisecond truncation on write keeps the comparison exact.

const cursorLayout = "2006-01-02T15:04:05.000Z"

func clampLimit(n int) int {
	switch {
	case n <= 0:
		return 50
	case n > 200:
		return 200
	}
	return n
}

func encodeCursor(updatedAt time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(updatedAt.UTC().Format(cursorLayout) + "|" + id))
}

// idLen is the length of a ULID in Crockford base32, the form every id column holds.
const idLen = 26

// decodeCursor reverses encodeCursor. Every failure wraps store.ErrInvalidCursor so the API layer
// can answer 400 instead of 500, and the halves are checked rather than trusted: a nonsense cursor
// should be rejected, not silently paginate from an impossible position.
func decodeCursor(c string) (updatedAt time.Time, id string, ok bool, err error) {
	if c == "" {
		return time.Time{}, "", false, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, "", false, fmt.Errorf("%w: not base64url", store.ErrInvalidCursor)
	}
	ts, id, found := strings.Cut(string(b), "|")
	if !found {
		return time.Time{}, "", false, fmt.Errorf("%w: expected updatedAt|id", store.ErrInvalidCursor)
	}
	updatedAt, err = time.Parse(cursorLayout, ts)
	if err != nil {
		return time.Time{}, "", false, fmt.Errorf("%w: bad timestamp", store.ErrInvalidCursor)
	}
	if len(id) != idLen {
		return time.Time{}, "", false, fmt.Errorf("%w: bad id", store.ErrInvalidCursor)
	}
	return updatedAt, id, true, nil
}

// likeEscaper neutralises the LIKE metacharacters in a user-supplied query, so Query: "_" matches a
// literal underscore instead of every one-character slug. Paired with ESCAPE '\'.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (r *sites) list(ctx context.Context, where string, args []any, opts store.ListOptions) (store.Page[store.Site], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, hasCursor, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	conds := []string{"deleted_at IS NULL"}
	if where != "" {
		conds = append(conds, fmt.Sprintf(where, len(args)))
	}
	if opts.Query != "" {
		args = append(args, "%"+likeEscaper.Replace(strings.ToLower(opts.Query))+"%")
		conds = append(conds, fmt.Sprintf(`slug LIKE $%d ESCAPE '\'`, len(args)))
	}
	if opts.VisibleTo != "" {
		args = append(args, opts.VisibleTo)
		conds = append(conds, fmt.Sprintf(`(visibility = 'public' OR owner_id = $%d OR (visibility = 'restricted'
			AND EXISTS (SELECT 1 FROM site_grants g WHERE g.site_id = sites.id AND g.user_id = $%d)))`, len(args), len(args)))
	}
	if hasCursor {
		args = append(args, cu, cid)
		conds = append(conds, fmt.Sprintf("(updated_at < $%d OR (updated_at = $%d AND id < $%d))", len(args)-1, len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	rows, err := r.q.QueryContext(ctx, `SELECT `+siteCols+` FROM sites WHERE `+strings.Join(conds, " AND ")+
		fmt.Sprintf(` ORDER BY updated_at DESC, id DESC LIMIT $%d`, len(args)), args...)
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
		page.NextCursor = encodeCursor(last.UpdatedAt, last.ID)
	}
	return page, nil
}

// ListByOwner passes its condition with a %d for the placeholder number, which list fills in from the
// argument position, so the same helper serves a query with and without a leading argument.
func (r *sites) ListByOwner(ctx context.Context, ownerID string, opts store.ListOptions) (store.Page[store.Site], error) {
	return r.list(ctx, "owner_id = $%d", []any{ownerID}, opts)
}

func (r *sites) ListAll(ctx context.Context, opts store.ListOptions) (store.Page[store.Site], error) {
	return r.list(ctx, "", nil, opts)
}
