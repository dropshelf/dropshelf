package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type deploys struct{ q querier }

const deployCols = "id, site_id, status, file_count, total_bytes, source, created_by, error, created_at, finished_at, superseded_at, purged_at, lease_until"

func scanDeploy(r scanner) (*store.Deploy, error) {
	var d store.Deploy
	var status string
	var errText sql.NullString
	var finished, superseded, purged, lease sql.NullTime
	if err := r.Scan(&d.ID, &d.SiteID, &status, &d.FileCount, &d.TotalBytes, &d.Source, &d.CreatedBy, &errText,
		&d.CreatedAt, &finished, &superseded, &purged, &lease); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	d.Status = store.DeployStatus(status)
	d.Error = errText.String
	d.CreatedAt = d.CreatedAt.UTC()
	d.FinishedAt, d.SupersededAt, d.PurgedAt, d.LeaseUntil = timePtr(finished), timePtr(superseded), timePtr(purged), timePtr(lease)
	return &d, nil
}

func scanDeploys(rows *sql.Rows) ([]store.Deploy, error) {
	// rows.Err below is what reports a failure in the iteration; Close only releases the connection
	// and repeats that same error, so it has nothing of its own to say.
	defer func() { _ = rows.Close() }()
	var out []store.Deploy
	for rows.Next() {
		d, err := scanDeploy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (r *deploys) Create(ctx context.Context, d *store.Deploy) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO deploys (`+deployCols+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		d.ID, d.SiteID, string(d.Status), d.FileCount, d.TotalBytes, d.Source, d.CreatedBy, nullStr(d.Error),
		ms(d.CreatedAt), msPtr(d.FinishedAt), msPtr(d.SupersededAt), msPtr(d.PurgedAt), msPtr(d.LeaseUntil))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *deploys) Get(ctx context.Context, id string) (*store.Deploy, error) {
	return scanDeploy(r.q.QueryRowContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE id = $1`, id))
}

// deploySet and deployArgs are the mutable columns and their values, shared by the whole-row write
// and the conditional one so the two can never come to write different columns.
const deploySet = `status = $1, file_count = $2, total_bytes = $3, source = $4, error = $5,
	finished_at = $6, superseded_at = $7, purged_at = $8, lease_until = $9`

func deployArgs(d *store.Deploy) []any {
	return []any{string(d.Status), d.FileCount, d.TotalBytes, d.Source, nullStr(d.Error),
		msPtr(d.FinishedAt), msPtr(d.SupersededAt), msPtr(d.PurgedAt), msPtr(d.LeaseUntil), d.ID}
}

func (r *deploys) Update(ctx context.Context, d *store.Deploy) error {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET `+deploySet+` WHERE id = $10`, deployArgs(d)...)
	if isUnique(err) {
		return store.ErrConflict
	}
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// Transition is Update with the status the caller read in the WHERE clause, which is the whole of
// the difference: this driver's transactions are READ COMMITTED, so a re-read inside one takes no
// row lock and the row can move between the read and the write. store.DeployRepo has the two
// interleavings that made this conditional rather than careful.
func (r *deploys) Transition(ctx context.Context, d *store.Deploy, from store.DeployStatus) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET `+deploySet+` WHERE id = $10 AND status = $11`,
		append(deployArgs(d), string(from))...)
	if isUnique(err) {
		return false, store.ErrConflict
	}
	if err != nil {
		return false, err
	}
	return affected(res)
}

func (r *deploys) RenewLease(ctx context.Context, id string, until time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET lease_until = $1 WHERE id = $2`, ms(until), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (r *deploys) ListBySite(ctx context.Context, siteID string) ([]store.Deploy, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE site_id = $1 ORDER BY created_at DESC, id DESC`, siteID)
	if err != nil {
		return nil, err
	}
	return scanDeploys(rows)
}

func (r *deploys) ClaimLapsedPending(ctx context.Context, now, leaseUntil time.Time, limit int) ([]store.Deploy, error) {
	rows, err := r.q.QueryContext(ctx, `UPDATE deploys SET lease_until = $1
		WHERE id IN (SELECT id FROM deploys WHERE status = 'pending' AND lease_until IS NOT NULL AND lease_until < $2
			ORDER BY lease_until LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING `+deployCols, ms(leaseUntil), ms(now), limit)
	if err != nil {
		return nil, err
	}
	return scanDeploys(rows)
}

// ClaimUnpurged ranks each site's candidates by creation, newest first, and claims only those beyond
// keep, past the cutoff and unleased.
//
// It is the one claim here without FOR UPDATE SKIP LOCKED, because Postgres refuses a row lock over
// a subquery carrying a window function and the rank is what the whole statement is for. The lease
// condition stands in the outer UPDATE instead of only in the subquery, and that is what makes two
// replicas safe: under READ COMMITTED an UPDATE that meets a row another transaction has just
// written waits for it, then re-evaluates its own WHERE clause against the committed version. The
// winner's lease is in that version and is in the future, so the loser's condition fails and it
// skips the row rather than leasing it a second time. The candidate set itself cannot have moved
// underneath the loser either: nothing but lease_until is written here, and lease_until is in no
// part of the ranking. The cost is that a loser can come back with fewer rows than limit, which is
// work deferred to the next pass and not work lost.
func (r *deploys) ClaimUnpurged(ctx context.Context, statuses []store.DeployStatus, cutoff, now, leaseUntil time.Time, keep, limit int) ([]store.Deploy, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	in := make([]string, len(statuses))
	args := []any{ms(leaseUntil)}
	for i, s := range statuses {
		in[i] = fmt.Sprintf("$%d", i+2)
		args = append(args, string(s))
	}
	n := len(statuses)
	args = append(args, keep, ms(cutoff), ms(now), limit, ms(now))
	rows, err := r.q.QueryContext(ctx, fmt.Sprintf(`UPDATE deploys SET lease_until = $1
		WHERE id IN (
			SELECT id FROM (
				SELECT id, lease_until, COALESCE(superseded_at, finished_at, created_at) AS ended,
					ROW_NUMBER() OVER (PARTITION BY site_id ORDER BY created_at DESC, id DESC) AS rank
				FROM deploys WHERE status IN (%s) AND purged_at IS NULL
			) c WHERE rank > $%d AND ended <= $%d AND (lease_until IS NULL OR lease_until < $%d)
			ORDER BY ended LIMIT $%d
		) AND (lease_until IS NULL OR lease_until < $%d)
		RETURNING `+deployCols, strings.Join(in, ", "), n+2, n+3, n+4, n+5, n+6), args...)
	if err != nil {
		return nil, err
	}
	return scanDeploys(rows)
}

func (r *deploys) DeleteBySite(ctx context.Context, siteID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM deploys WHERE site_id = $1`, siteID)
	return err
}
