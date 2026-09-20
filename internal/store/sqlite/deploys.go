package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

type deploys struct{ q querier }

const deployCols = "id, site_id, status, file_count, total_bytes, source, created_by, error, created_at, finished_at, superseded_at, purged_at, lease_until, version"

func scanDeploy(r scanner) (*store.Deploy, error) {
	var d store.Deploy
	var status string
	var errText, finished, superseded, purged, lease sql.NullString
	var created string
	if err := r.Scan(&d.ID, &d.SiteID, &status, &d.FileCount, &d.TotalBytes, &d.Source, &d.CreatedBy, &errText,
		&created, &finished, &superseded, &purged, &lease, &d.Version); err != nil {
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
	// The version is assigned in the insert, rather than by the caller. A separate SELECT MAX would
	// be a second statement under a second snapshot, and Redeploy calls this outside any
	// transaction. On this driver the statement runs under the write lock, so the number is correct
	// and no two inserts can read the same MAX; on Postgres they can, and the loser is refused by
	// deploys_site_version.
	//
	// A conflict here is a lost race, so it is retried once with a fresh snapshot, which is what the
	// Postgres driver needs and what keeps the two behaving identically. The retry cannot fire on
	// this driver, and that is the point: the two Creates answer the same way without either one
	// resting on its engine's locking.
	err := retryOnVersionConflict(func() error { return r.insert(ctx, d) })
	// Both unique indexes on this table can fire here and they mean opposite things, so the
	// translation lives in one tested function rather than inline.
	return createDeployErr(err, d.SiteID)
}

// insert is one attempt at Create's insert. It is a method of its own so the retry above re-runs
// the whole statement, subquery included, rather than reusing a number read under the snapshot that
// has just been beaten.
func (r *deploys) insert(ctx context.Context, d *store.Deploy) error {
	return r.q.QueryRowContext(ctx, `INSERT INTO deploys (`+deployCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
		        (SELECT COALESCE(MAX(version), 0) + 1 FROM deploys WHERE site_id = ?))
		RETURNING version`,
		d.ID, d.SiteID, string(d.Status), d.FileCount, d.TotalBytes, d.Source, d.CreatedBy, nullStr(d.Error),
		enc(d.CreatedAt), encPtr(d.FinishedAt), encPtr(d.SupersededAt), encPtr(d.PurgedAt), encPtr(d.LeaseUntil),
		d.SiteID).Scan(&d.Version)
}

// retryOnVersionConflict runs attempt, and runs it a second time if the first lost the version
// race. The usual loser waits on the winner's index entry and so only sees the conflict after the
// winner has committed, which means the retry's MAX already includes it.
//
// One retry is a bound, not a proof that the second attempt cannot lose too. On an engine where
// two inserts can overlap, a third writer can take the next number during the retry's own window
// between its subquery and its index check, which is the original race again. So a second conflict
// does not establish a broken invariant; it only makes that overwhelmingly the likely explanation.
// It is returned rather than retried further because an error an operator reads is the better
// answer to a state nobody predicted: createDeployErr puts it in front of them instead of spinning
// against a number that may never come free.
//
// The Postgres twin of this function runs each attempt inside a savepoint and this one does not.
// The asymmetry is the engines' rather than an oversight: a constraint violation here aborts the
// statement and leaves the transaction open and usable, so a second attempt on the same
// transaction reports the conflict itself, while on Postgres a failed statement aborts the
// transaction and an unguarded retry would report 25P02 instead of the constraint that fired.
// TestAFailedInsertLeavesTheTransactionUsable pins this driver's half of that.
func retryOnVersionConflict(attempt func() error) error {
	err := attempt()
	if isVersionConflict(err) {
		err = attempt()
	}
	return err
}

// createDeployErr translates an insert failure. The deploys table has two unique indexes and they
// mean opposite things: deploys_one_pending is a state the author can act on, "wait for the deploy
// that is running", and deploys_site_version is a broken invariant that has to reach a log instead
// of being dressed up as that state.
func createDeployErr(err error, siteID string) error {
	if isVersionConflict(err) {
		return fmt.Errorf("sqlite: deploy version conflict for site %s: %w", siteID, err)
	}
	if isUnique(err) {
		return store.ErrConflict
	}
	return err
}

func (r *deploys) Get(ctx context.Context, id string) (*store.Deploy, error) {
	return scanDeploy(r.q.QueryRowContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE id = ?`, id))
}

func (r *deploys) DeployByVersion(ctx context.Context, siteID string, version int) (*store.Deploy, error) {
	row := r.q.QueryRowContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE site_id = ? AND version = ?`, siteID, version)
	return scanDeploy(row)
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

// ListBySite orders by version rather than by created_at: created_at is taken before the insert, so
// two redeploys that stall between timestamp and commit can land in the opposite order to their
// timestamps. The version is strictly monotonic and is what the reader is looking at.
func (r *deploys) ListBySite(ctx context.Context, siteID string) ([]store.Deploy, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+deployCols+` FROM deploys WHERE site_id = ? ORDER BY version DESC`, siteID)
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
