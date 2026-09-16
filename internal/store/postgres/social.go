package postgres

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
	_, err := r.q.ExecContext(ctx, `INSERT INTO site_likes (site_id, user_id, created_at) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, siteID, userID, ms(at))
	return err
}

func (r *social) Unlike(ctx context.Context, siteID, userID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM site_likes WHERE site_id = $1 AND user_id = $2`, siteID, userID)
	return err
}

func (r *social) Bookmark(ctx context.Context, siteID, userID string, at time.Time) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO site_bookmarks (site_id, user_id, created_at) VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING`, siteID, userID, ms(at))
	return err
}

func (r *social) Unbookmark(ctx context.Context, siteID, userID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM site_bookmarks WHERE site_id = $1 AND user_id = $2`, siteID, userID)
	return err
}

const commentCols = "id, site_id, user_id, body, created_at"

func scanComment(row scanner) (*store.Comment, error) {
	var c store.Comment
	if err := row.Scan(&c.ID, &c.SiteID, &c.UserID, &c.Body, &c.CreatedAt); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return &c, nil
}

func (r *social) AddComment(ctx context.Context, c *store.Comment) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO site_comments (`+commentCols+`) VALUES ($1, $2, $3, $4, $5)`,
		c.ID, c.SiteID, c.UserID, c.Body, ms(c.CreatedAt))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *social) GetComment(ctx context.Context, id string) (*store.Comment, error) {
	return scanComment(r.q.QueryRowContext(ctx, `SELECT `+commentCols+` FROM site_comments WHERE id = $1`, id))
}

func (r *social) DeleteComment(ctx context.Context, id string) error {
	res, err := r.q.ExecContext(ctx, `DELETE FROM site_comments WHERE id = $1`, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// ListComments pages keyset on (created_at ASC, id ASC), the reverse direction of the site listing.
// The cursor is the site listing's own encoder and decoder: the wire shape is timestamp|id either
// way, so one decoder checks both and a cursor from one listing is rejected by the other's WHERE
// clause rather than by a second set of rules.
func (r *social) ListComments(ctx context.Context, siteID string, opts store.ListOptions) (store.Page[store.Comment], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, hasCursor, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.Comment]{}, err
	}
	args := []any{siteID}
	conds := []string{"site_id = $1"}
	if hasCursor {
		args = append(args, cu, cid)
		conds = append(conds, fmt.Sprintf("(created_at > $%d OR (created_at = $%d AND id > $%d))", len(args)-1, len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	rows, err := r.q.QueryContext(ctx, `SELECT `+commentCols+` FROM site_comments WHERE `+strings.Join(conds, " AND ")+
		fmt.Sprintf(` ORDER BY created_at ASC, id ASC LIMIT $%d`, len(args)), args...)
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
		page.NextCursor = encodeCursor(last.CreatedAt, last.ID)
	}
	return page, nil
}

// withMark lets scanSite read a row that carries one extra trailing column, the bookmark's
// created_at, without a second copy of the site scanner: scanSite hands its whole destination list
// to this Scan, which appends the mark to it. A copy would be the thing that silently breaks the
// day a column joins siteCols, and there is nothing driver-specific about the mark to justify one.
type withMark struct {
	rows *sql.Rows
	mark *time.Time
}

func (w withMark) Scan(dest ...any) error { return w.rows.Scan(append(dest, w.mark)...) }

// ListBookmarked joins the bookmark to the site row and pages on the bookmark's own time, newest
// first, reusing the site listing's cursor shape: the timestamp half is the bookmark's created_at
// and the id half is the site id. VisibleTo is applied by the same clause the site listing uses.
func (r *social) ListBookmarked(ctx context.Context, userID string, opts store.ListOptions) (store.Page[store.Site], error) {
	limit := clampLimit(opts.Limit)
	cu, cid, hasCursor, err := decodeCursor(opts.Cursor)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	args := []any{userID}
	conds := []string{"b.user_id = $1", "sites.deleted_at IS NULL"}
	if opts.VisibleTo != "" {
		args = append(args, opts.VisibleTo)
		conds = append(conds, fmt.Sprintf(`(sites.visibility = 'public' OR sites.owner_id = $%d OR (sites.visibility = 'restricted'
			AND EXISTS (SELECT 1 FROM site_grants g WHERE g.site_id = sites.id AND g.user_id = $%d)))`, len(args), len(args)))
	}
	if hasCursor {
		args = append(args, cu, cid)
		conds = append(conds, fmt.Sprintf("(b.created_at < $%d OR (b.created_at = $%d AND sites.id < $%d))", len(args)-1, len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	cols := "sites." + strings.ReplaceAll(siteCols, ", ", ", sites.")
	rows, err := r.q.QueryContext(ctx, `SELECT `+cols+`, b.created_at FROM site_bookmarks b JOIN sites ON sites.id = b.site_id
		WHERE `+strings.Join(conds, " AND ")+fmt.Sprintf(` ORDER BY b.created_at DESC, sites.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		return store.Page[store.Site]{}, err
	}
	defer func() { _ = rows.Close() }()
	var items []store.Site
	var marks []time.Time
	for rows.Next() {
		var mark time.Time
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
// social block on every site it lists and a query each would be a round trip each. The viewer is
// $1 and $2, so the ids start at $3.
func (r *social) Summaries(ctx context.Context, siteIDs []string, viewerID string) (map[string]store.SocialSummary, error) {
	out := make(map[string]store.SocialSummary, len(siteIDs))
	if len(siteIDs) == 0 {
		return out, nil
	}
	args := []any{viewerID, viewerID}
	ph := make([]string, len(siteIDs))
	for i, id := range siteIDs {
		args = append(args, id)
		ph[i] = fmt.Sprintf("$%d", len(args))
		out[id] = store.SocialSummary{}
	}
	rows, err := r.q.QueryContext(ctx, `SELECT s.id,
			(SELECT COUNT(*) FROM site_likes l WHERE l.site_id = s.id),
			(SELECT COUNT(*) FROM site_comments c WHERE c.site_id = s.id),
			EXISTS (SELECT 1 FROM site_likes l WHERE l.site_id = s.id AND l.user_id = $1),
			EXISTS (SELECT 1 FROM site_bookmarks b WHERE b.site_id = s.id AND b.user_id = $2)
		FROM sites s WHERE s.id IN (`+strings.Join(ph, ", ")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var sum store.SocialSummary
		if err := rows.Scan(&id, &sum.Likes, &sum.Comments, &sum.LikedByMe, &sum.BookmarkedByMe); err != nil {
			return nil, err
		}
		out[id] = sum
	}
	return out, rows.Err()
}

func (r *social) DeleteBySite(ctx context.Context, siteID string) error {
	for _, table := range []string{"site_likes", "site_bookmarks", "site_comments"} {
		if _, err := r.q.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE site_id = $1`, table), siteID); err != nil {
			return err
		}
	}
	return nil
}
