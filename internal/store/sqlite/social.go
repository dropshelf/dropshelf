package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type social struct{ q querier }

func (r *social) Like(ctx context.Context, siteID, userID string, at time.Time) error {
	_, err := r.q.ExecContext(ctx, `INSERT OR IGNORE INTO site_likes (site_id, user_id, created_at) VALUES (?, ?, ?)`, siteID, userID, enc(at))
	return err
}

func (r *social) Unlike(ctx context.Context, siteID, userID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM site_likes WHERE site_id = ? AND user_id = ?`, siteID, userID)
	return err
}

func (r *social) Bookmark(ctx context.Context, siteID, userID string, at time.Time) error {
	_, err := r.q.ExecContext(ctx, `INSERT OR IGNORE INTO site_bookmarks (site_id, user_id, created_at) VALUES (?, ?, ?)`, siteID, userID, enc(at))
	return err
}

func (r *social) Unbookmark(ctx context.Context, siteID, userID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM site_bookmarks WHERE site_id = ? AND user_id = ?`, siteID, userID)
	return err
}

const commentCols = "id, site_id, user_id, body, created_at"

func scanComment(row scanner) (*store.Comment, error) {
	var c store.Comment
	var created string
	if err := row.Scan(&c.ID, &c.SiteID, &c.UserID, &c.Body, &created); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	var err error
	if c.CreatedAt, err = dec(created); err != nil {
		return nil, err
	}
	return &c, nil
}

func (r *social) AddComment(ctx context.Context, c *store.Comment) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO site_comments (`+commentCols+`) VALUES (?, ?, ?, ?, ?)`, c.ID, c.SiteID, c.UserID, c.Body, enc(c.CreatedAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *social) GetComment(ctx context.Context, id string) (*store.Comment, error) {
	return scanComment(r.q.QueryRowContext(ctx, `SELECT `+commentCols+` FROM site_comments WHERE id = ?`, id))
}

func (r *social) DeleteComment(ctx context.Context, id string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM site_comments WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// Comment paging is keyset on (created_at ASC, id ASC), the reverse direction of the site listing.
// The cursor is the site listing's own encoder and decoder: the wire shape is timestamp|id either
// way, so one decoder checks both and a cursor from one listing is rejected by the other's WHERE
// clause rather than by a second set of rules.
func (r *social) ListComments(ctx context.Context, siteID string, opts store.ListOptions) (store.Page[store.Comment], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.Comment]{}, err
	}
	conds := []string{"site_id = ?"}
	args := []any{siteID}
	if cu != "" {
		conds = append(conds, "(created_at > ? OR (created_at = ? AND id > ?))")
		args = append(args, cu, cu, cid)
	}
	args = append(args, limit+1)
	rows, err := r.q.QueryContext(ctx, `SELECT `+commentCols+` FROM site_comments WHERE `+strings.Join(conds, " AND ")+
		` ORDER BY created_at ASC, id ASC LIMIT ?`, args...)
	if err != nil {
		return store.Page[store.Comment]{}, err
	}
	defer func() { _ = rows.Close() }()
	var items []store.Comment
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return store.Page[store.Comment]{}, err
		}
		items = append(items, *c)
	}
	if err := rows.Err(); err != nil {
		return store.Page[store.Comment]{}, err
	}
	page := store.Page[store.Comment]{Items: items}
	if len(items) > limit {
		last := items[limit-1]
		page.Items = items[:limit]
		page.NextCursor = encodeCursor(enc(last.CreatedAt), last.ID)
	}
	return page, nil
}

// withMark lets scanSite read a row that carries one extra trailing column, the bookmark's
// created_at, without a second copy of the site scanner: scanSite hands its whole destination list
// to this Scan, which appends the mark to it. A copy would be the thing that silently breaks the
// day a column joins siteCols, and there is nothing driver-specific about the mark to justify one.
type withMark struct {
	rows *sql.Rows
	mark *string
}

func (w withMark) Scan(dest ...any) error { return w.rows.Scan(append(dest, w.mark)...) }

// ListBookmarked joins the bookmark to the site row and pages on the bookmark's own time, newest
// first, reusing the site listing's cursor shape: the timestamp half is the bookmark's created_at
// and the id half is the site id. VisibleTo is applied by the same clause the site listing uses.
func (r *social) ListBookmarked(ctx context.Context, userID string, opts store.ListOptions) (store.Page[store.Site], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	conds := []string{"b.user_id = ?", "sites.deleted_at IS NULL"}
	args := []any{userID}
	if opts.VisibleTo != "" {
		conds = append(conds, `(sites.visibility = 'public' OR sites.owner_id = ? OR (sites.visibility = 'restricted'
			AND EXISTS (SELECT 1 FROM site_grants g WHERE g.site_id = sites.id AND g.user_id = ?)))`)
		args = append(args, opts.VisibleTo, opts.VisibleTo)
	}
	if cu != "" {
		conds = append(conds, "(b.created_at < ? OR (b.created_at = ? AND sites.id < ?))")
		args = append(args, cu, cu, cid)
	}
	args = append(args, limit+1)
	cols := "sites." + strings.ReplaceAll(siteCols, ", ", ", sites.")
	rows, err := r.q.QueryContext(ctx, `SELECT `+cols+`, b.created_at FROM site_bookmarks b JOIN sites ON sites.id = b.site_id
		WHERE `+strings.Join(conds, " AND ")+` ORDER BY b.created_at DESC, sites.id DESC LIMIT ?`, args...)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	defer func() { _ = rows.Close() }()
	var items []store.Site
	var marks []string
	for rows.Next() {
		var mark string
		s, err := scanSite(withMark{rows: rows, mark: &mark})
		if err != nil {
			return store.Page[store.Site]{}, err
		}
		items = append(items, *s)
		marks = append(marks, mark)
	}
	if err := rows.Err(); err != nil {
		return store.Page[store.Site]{}, err
	}
	page := store.Page[store.Site]{Items: items}
	if len(items) > limit {
		page.Items = items[:limit]
		page.NextCursor = encodeCursor(marks[limit-1], items[limit-1].ID)
	}
	return page, nil
}

// Summaries answers for a whole page of sites in one statement, because the dashboard renders a
// social block on every site it lists and a query each would be a round trip each.
func (r *social) Summaries(ctx context.Context, siteIDs []string, viewerID string) (map[string]store.SocialSummary, error) {
	out := make(map[string]store.SocialSummary, len(siteIDs))
	if len(siteIDs) == 0 {
		return out, nil
	}
	in := strings.TrimSuffix(strings.Repeat("?, ", len(siteIDs)), ", ")
	args := []any{viewerID, viewerID}
	for _, id := range siteIDs {
		args = append(args, id)
		out[id] = store.SocialSummary{}
	}
	rows, err := r.q.QueryContext(ctx, `SELECT s.id,
			(SELECT COUNT(*) FROM site_likes l WHERE l.site_id = s.id),
			(SELECT COUNT(*) FROM site_comments c WHERE c.site_id = s.id),
			EXISTS (SELECT 1 FROM site_likes l WHERE l.site_id = s.id AND l.user_id = ?),
			EXISTS (SELECT 1 FROM site_bookmarks b WHERE b.site_id = s.id AND b.user_id = ?)
		FROM sites s WHERE s.id IN (`+in+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var sum store.SocialSummary
		var liked, marked int
		if err := rows.Scan(&id, &sum.Likes, &sum.Comments, &liked, &marked); err != nil {
			return nil, err
		}
		sum.LikedByMe, sum.BookmarkedByMe = liked == 1, marked == 1
		out[id] = sum
	}
	return out, rows.Err()
}

func (r *social) DeleteBySite(ctx context.Context, siteID string) error {
	for _, table := range []string{"site_likes", "site_bookmarks", "site_comments"} {
		if _, err := r.q.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE site_id = ?`, table), siteID); err != nil {
			return err
		}
	}
	return nil
}
