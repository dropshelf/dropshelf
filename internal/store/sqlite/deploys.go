package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type deploys struct{ q querier }

const deployCols = "id, site_id, status, file_count, total_bytes, source, created_by, error, created_at, finished_at, superseded_at, purged_at, lease_until"

func scanDeploy(r scanner) (*store.Deploy, error) {
	var d store.Deploy
	var status string
	var errText, finished, superseded, purged, lease sql.NullString
	var created string
	if err := r.Scan(&d.ID, &d.SiteID, &status, &d.FileCount, &d.TotalBytes, &d.Source, &d.CreatedBy, &errText,
		&created, &finished, &superseded, &purged, &lease); err != nil {
		return nil, notFoundIfNoRows(err)
	}
	d.Status = store.DeployStatus(status)
	d.Error = errText.String
	var err error
	if d.CreatedAt, err = dec(created); err != nil {
		return nil, err
	}
	if d.FinishedAt, err = decNull(finished); err != nil {
		return nil, err
	}
	if d.SupersededAt, err = decNull(superseded); err != nil {
		return nil, err
	}
	if d.PurgedAt, err = decNull(purged); err != nil {
		return nil, err
	}
	if d.LeaseUntil, err = decNull(lease); err != nil {
		return nil, err
	}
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
	_, err := r.q.ExecContext(ctx, `INSERT INTO deploys (`+deployCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.SiteID, string(d.Status), d.FileCount, d.TotalBytes, d.Source, d.CreatedBy, nullStr(d.Error),
		enc(d.CreatedAt), encPtr(d.FinishedAt), encPtr(d.SupersededAt), encPtr(d.PurgedAt), encPtr(d.LeaseUntil))
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *deploys) Get(ctx context.Context, id string) (*store.Deploy, error) {
	return scanDeploy(r.q.QueryRowContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE id = ?`, id))
}

// deploySet and deployArgs are the mutable columns and their values, shared by the whole-row write
// and the conditional one so the two can never come to write different columns.
const deploySet = `status = ?, file_count = ?, total_bytes = ?, source = ?, error = ?,
	finished_at = ?, superseded_at = ?, purged_at = ?, lease_until = ?`

func deployArgs(d *store.Deploy) []any {
	return []any{string(d.Status), d.FileCount, d.TotalBytes, d.Source, nullStr(d.Error),
		encPtr(d.FinishedAt), encPtr(d.SupersededAt), encPtr(d.PurgedAt), encPtr(d.LeaseUntil), d.ID}
}

func (r *deploys) Update(ctx context.Context, d *store.Deploy) error {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET `+deploySet+` WHERE id = ?`, deployArgs(d)...)
	if isUnique(err) {
		return store.ErrConflict
	}
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// Transition is Update with the status the caller read in the WHERE clause. This driver's
// transactions are BEGIN IMMEDIATE, so a row a transaction has read cannot move underneath it and
// the condition holds whenever the caller's own read said it would; it is here because the contract
// belongs to store.DeployRepo rather than to either driver, and because a caller that reads and
// writes outside a transaction is exposed on this driver too.
func (r *deploys) Transition(ctx context.Context, d *store.Deploy, from store.DeployStatus) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET `+deploySet+` WHERE id = ? AND status = ?`,
		append(deployArgs(d), string(from))...)
	if isUnique(err) {
		return false, store.ErrConflict
	}
	if err != nil {
		return false, err
	}
	return affected(res)
}

// TransitionUnleased is Transition with the reaper's claim excluded in the same statement: the
// stored row must hold no lease that is still live at now. store.DeployRepo says why the lease is
// the only thing that says a finished version is being purged, and why this is a method of its own
// rather than a condition on Transition.
func (r *deploys) TransitionUnleased(ctx context.Context, d *store.Deploy, from store.DeployStatus, now time.Time) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET `+deploySet+`
		WHERE id = ? AND status = ? AND (lease_until IS NULL OR lease_until < ?)`,
		append(deployArgs(d), string(from), enc(now))...)
	if isUnique(err) {
		return false, store.ErrConflict
	}
	if err != nil {
		return false, err
	}
	return affected(res)
}

func (r *deploys) RenewLease(ctx context.Context, id string, until time.Time) error {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET lease_until = ? WHERE id = ?`, enc(until), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// RenewLeaseHeld is RenewLease with the caller's claim in the WHERE clause: the stored lease has to
// be one that is still live at now. store.DeployRepo says why a pass that has outrun its lease must
// not be able to extend it.
func (r *deploys) RenewLeaseHeld(ctx context.Context, id string, now, until time.Time) (bool, error) {
	res, err := r.q.ExecContext(ctx, `UPDATE deploys SET lease_until = ?
		WHERE id = ? AND lease_until IS NOT NULL AND lease_until >= ?`, enc(until), id, enc(now))
	if err != nil {
		return false, err
	}
	return affected(res)
}

func (r *deploys) ListBySite(ctx context.Context, siteID string) ([]store.Deploy, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE site_id = ? ORDER BY created_at DESC, id DESC`, siteID)
	if err != nil {
		return nil, err
	}
	return scanDeploys(rows)
}

func (r *deploys) ClaimLapsedPending(ctx context.Context, now, leaseUntil time.Time, limit int) ([]store.Deploy, error) {
	rows, err := r.q.QueryContext(ctx, `UPDATE deploys SET lease_until = ?
		WHERE id IN (SELECT id FROM deploys WHERE status = 'pending' AND lease_until IS NOT NULL AND lease_until < ? ORDER BY lease_until LIMIT ?)
		RETURNING `+deployCols, enc(leaseUntil), enc(now), limit)
	if err != nil {
		return nil, err
	}
	return scanDeploys(rows)
}

// ClaimUnpurged ranks each site's candidates by creation, newest first, and claims only those beyond
// keep, past the cutoff and unleased. The lease condition is in the outer UPDATE as well as the
// subquery, so two replicas selecting the same row cannot both lease it.
func (r *deploys) ClaimUnpurged(ctx context.Context, statuses []store.DeployStatus, cutoff, now, leaseUntil time.Time, keep, limit int) ([]store.Deploy, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	in := strings.TrimSuffix(strings.Repeat("?, ", len(statuses)), ", ")
	args := []any{enc(leaseUntil)}
	for _, s := range statuses {
		args = append(args, string(s))
	}
	args = append(args, keep, enc(cutoff), enc(now), limit, enc(now))
	rows, err := r.q.QueryContext(ctx, `UPDATE deploys SET lease_until = ?
		WHERE id IN (
			SELECT id FROM (
				SELECT id, lease_until, COALESCE(superseded_at, finished_at, created_at) AS ended,
					ROW_NUMBER() OVER (PARTITION BY site_id ORDER BY created_at DESC, id DESC) AS rank
				FROM deploys WHERE status IN (`+in+`) AND purged_at IS NULL
			) WHERE rank > ? AND ended <= ? AND (lease_until IS NULL OR lease_until < ?)
			ORDER BY ended LIMIT ?
		) AND (lease_until IS NULL OR lease_until < ?)
		RETURNING `+deployCols, args...)
	if err != nil {
		return nil, err
	}
	return scanDeploys(rows)
}

func (r *deploys) DeleteBySite(ctx context.Context, siteID string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM deploys WHERE site_id = ?`, siteID)
	return err
}
