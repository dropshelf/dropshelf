package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type social struct{ q querier }

func (r *social) Like(ctx context.Context, dropID, userID string, at time.Time) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO drop_likes (drop_id, user_id, created_at) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, dropID, userID, ms(at))
	return err
}

func (r *social) Unlike(ctx context.Context, dropID, userID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM drop_likes WHERE drop_id = $1 AND user_id = $2`, dropID, userID)
	return err
}

func (r *social) Bookmark(ctx context.Context, dropID, userID string, at time.Time) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO drop_bookmarks (drop_id, user_id, created_at) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, dropID, userID, ms(at))
	return err
}

func (r *social) Unbookmark(ctx context.Context, dropID, userID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM drop_bookmarks WHERE drop_id = $1 AND user_id = $2`, dropID, userID)
	return err
}

// mentions is read as JSON: database/sql has no scanner for a Postgres array.
const commentCols = "id, drop_id, user_id, body, created_at, parent_id, version, via, resolved_at, resolved_by, resolved_version, anchor, pin_number, change_request, to_json(mentions)"

func scanComment(row scanner) (*store.Comment, error) {
	var c store.Comment
	var parent, via, by sql.NullString
	var version, resolvedVersion, pin sql.NullInt64
	var resolvedAt sql.NullTime
	var anchor, mentions []byte
	if err := row.Scan(&c.ID, &c.DropID, &c.UserID, &c.Body, &c.CreatedAt, &parent, &version, &via, &resolvedAt, &by, &resolvedVersion, &anchor, &pin, &c.ChangeRequest, &mentions); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	if err := json.Unmarshal(mentions, &c.Mentions); err != nil {
		return nil, err
	}
	c.CreatedAt = c.CreatedAt.UTC()
	if parent.Valid {
		v := parent.String
		c.ParentID = &v
	}
	c.Version = intPtr(version)
	c.Via = via.String
	c.ResolvedAt = timePtr(resolvedAt)
	if by.Valid {
		v := by.String
		c.ResolvedBy = &v
	}
	c.ResolvedVersion = intPtr(resolvedVersion)
	if anchor != nil {
		c.Anchor = json.RawMessage(anchor)
	}
	c.PinNumber = intPtr(pin)
	return &c, nil
}

// mentionsOf is c's mentions for the column, never nil, which the driver would send as NULL.
func mentionsOf(c *store.Comment) []string {
	if c.Mentions == nil {
		return []string{}
	}
	return c.Mentions
}

func intPtr(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func (r *social) AddComment(ctx context.Context, c *store.Comment) error {
	if c.ParentID != nil && (c.Anchor != nil || c.ChangeRequest) {
		return store.ErrIsReply
	}
	if c.ParentID == nil {
		// A pinned comment takes the drop's next pin number in the same statement: the counter's row
		// lock orders concurrent pins, and a number once taken is never handed out again. This relies
		// on READ COMMITTED, where the second of two racing pins re-reads the counter after the first
		// commits; under REPEATABLE READ it would fail with a serialization error instead. The anchor
		// comes back as Postgres stores it, so the caller's copy reads the same as a later list.
		var anchor any
		if c.Anchor != nil {
			anchor = string(c.Anchor)
		}
		var pin sql.NullInt64
		var stored []byte
		err := r.q.QueryRowContext(ctx, `WITH n AS (
				UPDATE drops SET next_pin_number = next_pin_number + 1 WHERE id = $2 AND $8::jsonb IS NOT NULL
				RETURNING next_pin_number - 1 AS pin
			)
			INSERT INTO drop_comments (id, drop_id, user_id, body, created_at, parent_id, version, via, anchor, pin_number, change_request, mentions)
			VALUES ($1, $2, $3, $4, $5, NULL, $6, $7, $8::jsonb, (SELECT pin FROM n), $9, $10)
			RETURNING pin_number, anchor`,
			c.ID, c.DropID, c.UserID, c.Body, ms(c.CreatedAt), nullInt(c.Version), nullStr(c.Via), anchor, c.ChangeRequest, mentionsOf(c)).Scan(&pin, &stored)
		if isUnique(err) {
			return store.ErrConflict
		}
		if err != nil {
			return err
		}
		c.PinNumber = intPtr(pin)
		if stored != nil {
			c.Anchor = json.RawMessage(stored)
		}
		return nil
	}
	// A reply is inserted in the one statement that checks its parent, so a parent deleted between
	// a caller's read and this write is the same refusal as one that never was: no row, ErrNoParent.
	res, err := r.q.ExecContext(ctx, `INSERT INTO drop_comments (id, drop_id, user_id, body, created_at, parent_id, version, via, mentions)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9 WHERE EXISTS (SELECT 1 FROM drop_comments p WHERE p.id = $6 AND p.drop_id = $2 AND p.parent_id IS NULL)`,
		c.ID, c.DropID, c.UserID, c.Body, ms(c.CreatedAt), *c.ParentID, nullInt(c.Version), nullStr(c.Via), mentionsOf(c))
	if isUnique(err) {
		return store.ErrConflict
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrNoParent
	}
	return nil
}

func (r *social) GetComment(ctx context.Context, id string) (*store.Comment, error) {
	return scanComment(r.q.QueryRowContext(ctx, `SELECT `+commentCols+` FROM drop_comments WHERE id = $1`, id))
}

func (r *social) DeleteComment(ctx context.Context, id string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM drop_comments WHERE id = $1`, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// ListComments pages keyset on (created_at ASC, id ASC), the reverse direction of the drop listing,
// or with ByActivity on (activity DESC, id DESC), where a thread's activity is its own time or its
// newest reply's, whichever is later.
// The cursor is the drop listing's own encoder and decoder: the wire shape is timestamp|id either
// way, so one decoder checks both and a cursor from one listing is rejected by the other's WHERE
// clause rather than by a second set of rules.
func (r *social) ListComments(ctx context.Context, dropID string, opts store.ListOptions) (store.Page[store.CommentThread], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, hasCursor, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.CommentThread]{}, err
	}
	args := []any{dropID}
	conds := []string{"drop_id = $1", "parent_id IS NULL"}
	if opts.OpenChangeRequests {
		conds = append(conds, "change_request", "resolved_at IS NULL")
	}
	// A thread's activity: its own time, or its newest reply's when that is later.
	const activity = "GREATEST(c.created_at, COALESCE((SELECT max(r.created_at) FROM drop_comments r WHERE r.parent_id = c.id), c.created_at))"
	key, order := "created_at", "created_at ASC, id ASC"
	cmp := ">"
	if opts.ByActivity {
		key, order, cmp = activity, activity+" DESC, id DESC", "<"
	}
	if hasCursor {
		args = append(args, cu, cid)
		conds = append(conds, fmt.Sprintf("(%[1]s %[2]s $%[3]d OR (%[1]s = $%[3]d AND id %[2]s $%[4]d))", key, cmp, len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	rows, err := r.q.QueryContext(ctx, `SELECT `+commentCols+` FROM drop_comments c WHERE `+strings.Join(conds, " AND ")+
		fmt.Sprintf(` ORDER BY %s LIMIT $%d`, order, len(args)), args...)
	if err != nil {
		return store.Page[store.CommentThread]{}, err
	}
	var items []store.CommentThread
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			_ = rows.Close()
			return store.Page[store.CommentThread]{}, err
		}
		items = append(items, store.CommentThread{Comment: *c, Replies: []store.Comment{}})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return store.Page[store.CommentThread]{}, err
	}
	_ = rows.Close()
	page := store.Page[store.CommentThread]{Items: items}
	more := len(items) > limit
	if more {
		page.Items = items[:limit]
		if !opts.ByActivity {
			last := page.Items[limit-1]
			page.NextCursor = encodeCursor(last.CreatedAt, last.ID)
		}
	}
	// The page's replies in one query, oldest first, handed to their comments.
	if len(page.Items) > 0 {
		parents := make([]string, 0, len(page.Items))
		at := make(map[string]int, len(page.Items))
		for i, t := range page.Items {
			parents = append(parents, t.ID)
			at[t.ID] = i
		}
		rrows, err := r.q.QueryContext(ctx, `SELECT `+commentCols+` FROM drop_comments WHERE parent_id = ANY($1) ORDER BY created_at ASC, id ASC`, parents)
		if err != nil {
			return store.Page[store.CommentThread]{}, err
		}
		defer func() { _ = rrows.Close() }()
		for rrows.Next() {
			c, err := scanComment(rrows)
			if err != nil {
				return store.Page[store.CommentThread]{}, err
			}
			if i, ok := at[*c.ParentID]; ok {
				page.Items[i].Replies = append(page.Items[i].Replies, *c)
			}
		}
		if err := rrows.Err(); err != nil {
			return store.Page[store.CommentThread]{}, err
		}
	}
	// By activity, the cursor is the last thread's activity, known once its replies are in.
	if more && opts.ByActivity {
		last := page.Items[len(page.Items)-1]
		at := last.CreatedAt
		for _, rp := range last.Replies {
			if rp.CreatedAt.After(at) {
				at = rp.CreatedAt
			}
		}
		page.NextCursor = encodeCursor(at, last.ID)
	}
	return page, nil
}

// ListReplies is the reply query ListComments runs for a page, for one parent.
func (r *social) ListReplies(ctx context.Context, parentID string) ([]store.Comment, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+commentCols+` FROM drop_comments WHERE parent_id = $1 ORDER BY created_at ASC, id ASC`, parentID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []store.Comment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// Resolve and Reopen are each one conditional UPDATE on a top-level comment. When it touches no row
// the row is read to tell a missing comment, a reply and a comment already in that state apart, so
// the common path is one statement and a repeat is idempotent.
func (r *social) Resolve(ctx context.Context, id, by string, version *int, at time.Time) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE drop_comments SET resolved_at = $2, resolved_by = $3, resolved_version = $4
		WHERE id = $1 AND parent_id IS NULL AND change_request AND resolved_at IS NULL`, id, ms(at), by, nullInt(version))
	if err != nil {
		return false, err
	}
	return r.changedOr(ctx, res, id)
}

func (r *social) Reopen(ctx context.Context, id string) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE drop_comments SET resolved_at = NULL, resolved_by = NULL, resolved_version = NULL
		WHERE id = $1 AND parent_id IS NULL AND resolved_at IS NOT NULL`, id)
	if err != nil {
		return false, err
	}
	return r.changedOr(ctx, res, id)
}

func (r *social) changedOr(ctx context.Context, res sql.Result, id string) (bool, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	c, err := r.GetComment(ctx, id)
	if err != nil {
		return false, err
	}
	if c.ParentID != nil {
		return false, store.ErrIsReply
	}
	if !c.ChangeRequest {
		return false, store.ErrNotChangeRequest
	}
	return false, nil
}

// withMark lets scanDrop read a row that carries one extra trailing column, the bookmark's
// created_at, without a second copy of the drop scanner: scanDrop hands its whole destination list
// to this Scan, which appends the mark to it. A copy would be the thing that silently breaks the
// day a column joins dropCols, and there is nothing driver-specific about the mark to justify one.
type withMark struct {
	rows *sql.Rows
	mark *time.Time
}

func (w withMark) Scan(dest ...any) error { return w.rows.Scan(append(dest, w.mark)...) }

// ListBookmarked joins the bookmark to the drop row and pages on the bookmark's own time, newest
// first, reusing the drop listing's cursor shape: the timestamp half is the bookmark's created_at
// and the id half is the drop id. VisibleTo is applied by the same clause the drop listing uses.
func (r *social) ListBookmarked(ctx context.Context, userID string, opts store.ListOptions) (store.Page[store.Drop], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, hasCursor, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.Drop]{}, err
	}
	args := []any{userID}
	conds := []string{"b.user_id = $1", "drops.deleted_at IS NULL"}
	if opts.VisibleTo != "" {
		args = append(args, opts.VisibleTo)
		conds = append(conds, fmt.Sprintf(`(drops.visibility = 'public' OR drops.owner_id = $%d
			OR (drops.visibility = 'restricted' AND EXISTS (SELECT 1 FROM drop_grants g WHERE g.drop_id = drops.id AND g.user_id = $%d)))`, len(args), len(args)))
	}
	if hasCursor {
		args = append(args, cu, cid)
		conds = append(conds, fmt.Sprintf("(b.created_at < $%d OR (b.created_at = $%d AND drops.id < $%d))", len(args)-1, len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	cols := "drops." + strings.ReplaceAll(dropCols, ", ", ", drops.")
	rows, err := r.q.QueryContext(ctx, `SELECT `+cols+`, b.created_at FROM drop_bookmarks b JOIN drops ON drops.id = b.drop_id
		WHERE `+strings.Join(conds, " AND ")+fmt.Sprintf(` ORDER BY b.created_at DESC, drops.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return store.Page[store.Drop]{}, err
	}
	defer func() { _ = rows.Close() }()
	var items []store.Drop
	var marks []time.Time
	for rows.Next() {
		var mark time.Time
		s, err := scanDrop(withMark{rows: rows, mark: &mark})
		if err != nil {
			return store.Page[store.Drop]{}, err
		}
		items = append(items, *s)
		marks = append(marks, mark)
	}
	if err := rows.Err(); err != nil {
		return store.Page[store.Drop]{}, err
	}
	page := store.Page[store.Drop]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.NextCursor = encodeCursor(marks[limit-1], items[limit-1].ID)
	}
	return page, nil
}

// Summaries answers for a whole page of drops in one statement, because the dashboard renders a
// social block on every drop it lists and a query each would be a round trip each. The viewer is
// $1 and $2, so the ids start at $3.
func (r *social) Summaries(ctx context.Context, dropIDs []string, viewerID string) (map[string]store.SocialSummary, error) {
	out := make(map[string]store.SocialSummary, len(dropIDs))
	if len(dropIDs) == 0 {
		return out, nil
	}
	args := []any{viewerID, viewerID}
	ph := make([]string, len(dropIDs))
	for i, id := range dropIDs {
		args = append(args, id)
		ph[i] = fmt.Sprintf("$%d", len(args))
		out[id] = store.SocialSummary{}
	}
	rows, err := r.q.QueryContext(ctx, `SELECT s.id,
			(SELECT COUNT(*) FROM drop_likes l WHERE l.drop_id = s.id),
			(SELECT COUNT(*) FROM drop_comments c WHERE c.drop_id = s.id),
			EXISTS (SELECT 1 FROM drop_likes l WHERE l.drop_id = s.id AND l.user_id = $1),
			EXISTS (SELECT 1 FROM drop_bookmarks b WHERE b.drop_id = s.id AND b.user_id = $2),
			(SELECT COUNT(*) FROM drop_comments c WHERE c.drop_id = s.id AND c.parent_id IS NULL AND c.change_request AND c.resolved_at IS NULL)
		FROM drops s WHERE s.id IN (`+strings.Join(ph, ", ")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var sum store.SocialSummary
		if err := rows.Scan(&id, &sum.Likes, &sum.Comments, &sum.LikedByMe, &sum.BookmarkedByMe, &sum.OpenChangeRequests); err != nil {
			return nil, err
		}
		out[id] = sum
	}
	return out, rows.Err()
}

func (r *social) DeleteByDrop(ctx context.Context, dropID string) error {
	for _, table := range []string{"drop_likes", "drop_bookmarks", "drop_comments"} {
		if _, err := r.q.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE drop_id = $1`, table), dropID); err != nil {
			return err
		}
	}
	return nil
}
