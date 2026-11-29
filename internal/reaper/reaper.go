// Package reaper expires, purges and cleans up with leased claims (spec section 9.4).
//
// Every step here deletes something, so every one of them is written twice over: a claim that leases
// the rows it returns, which keeps two replicas off the same work, and a write conditional on a fresh
// read, which keeps a claimed row that changed underneath us from being written back from a stale
// copy. A step that dies halfway leaves its lease behind and the next sweep after the lease lapses
// picks the work up again, so the failure mode is a retry rather than a leak or a loss.
package reaper

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/deploy"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/store"
)

const (
	// defaultBatch bounds one step of one tick. The claim queries bind this straight into LIMIT, and
	// a LIMIT of zero returns no rows, so a tick with a zero batch would never progress; the value
	// can therefore never be computed or configured down to zero, and a negative one is a Postgres
	// error rather than "unlimited".
	defaultBatch = 100
	// defaultLeaseTTL is the 5 minutes of spec section 9.4. It is how long a failed step waits
	// before anyone retries it, so it is deliberately longer than a step takes.
	defaultLeaseTTL = 5 * time.Minute
	defaultInterval = time.Minute
)

// abandonedError is the cause recorded for a deploy whose replica stopped renewing its lease.
const abandonedError = "deploy abandoned: the replica running it stopped renewing its lease"

type Reaper struct {
	Store       store.Store
	Blob        blob.Store
	Interval    time.Duration
	GracePeriod time.Duration
	// PurgeGrace is how long a soft-deleted drop waits before its objects and rows are purged. It
	// covers the other replicas' slug cache TTL, so a drop that has just expired is a 404 everywhere
	// before its objects are gone, rather than a 503 on the replicas still holding its row. Zero means
	// no grace, and like GracePeriod it is the wiring's job to set it.
	PurgeGrace time.Duration
	// KeepHistory is how many finished, non-live versions each drop keeps besides the live one
	// (design 2026-09-14 section 6.5). Zero keeps none: every superseded or ready deploy goes once
	// the grace period has passed, a draft the author has not published included.
	KeepHistory int
	// KeepDrafts is how many drafts, finished versions that were never live, each drop keeps,
	// counted apart from KeepHistory so drafts never push a published version out (design 2026-11-11
	// section 6.11). A draft built on by the same member's newer version is not counted: it goes.
	KeepDrafts int
	// UploadTimeout is server.timeouts.upload, the longest a file upload's body may take. A pending
	// file is swept only once it is older than that plus a margin, and never before an hour.
	UploadTimeout time.Duration
	LeaseTTL      time.Duration
	Batch         int
	Now           func() time.Time
	Log           *slog.Logger
	Metrics       *obs.Metrics
	// OnServingChange, when set, is told after a version of a drop is purged, so the queries it
	// served are re-checked under the version that serves them now (grants addendum 5).
	OnServingChange func(dropID string)
	OnChange        func(slug string)

	lastRun atomic.Int64 // UnixNano of the last tick's clock; zero before the first
}

// staleAssetAge is how old a pending file must be before it is swept: an hour, or the upload timeout
// and five minutes when that is longer, so a body still arriving keeps its reservation.
func (r *Reaper) staleAssetAge() time.Duration {
	return max(time.Hour, r.UploadTimeout+5*time.Minute)
}

func (r *Reaper) batch() int {
	if r.Batch <= 0 {
		return defaultBatch
	}
	return r.Batch
}

func (r *Reaper) leaseTTL() time.Duration {
	if r.LeaseTTL <= 0 {
		return defaultLeaseTTL
	}
	return r.LeaseTTL
}

func (r *Reaper) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}

func (r *Reaper) log() *slog.Logger {
	if r.Log == nil {
		return slog.Default()
	}
	return r.Log
}

// Run ticks until ctx is done. Errors are logged and counted, never fatal.
func (r *Reaper) Run(ctx context.Context) {
	interval := r.Interval
	if interval <= 0 {
		interval = defaultInterval
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := r.RunOnce(ctx); err != nil {
			r.log().Warn("reaper tick had errors", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce executes expire, purge, janitor, superseded cleanup, and the OAuth sign-in and upload ticket
// sweeps. Each step's errors are collected
// and the next step runs anyway: the steps are independent, and a blob store that fails one purge
// must not stop the row work the others do.
func (r *Reaper) RunOnce(ctx context.Context) error {
	now := r.now()
	var errs []error
	for _, step := range []struct {
		name string
		fn   func(context.Context, time.Time) error
	}{{"expire", r.expire}, {"purge", r.purge}, {"plans", r.expiredPlans}, {"janitor", r.janitor}, {"superseded", r.superseded}, {"oauth", r.oauthGrants}, {"uploads", r.uploadTickets}, {"links", r.browserLinks}, {"assets", r.stalePendingAssets}, {"notifications", r.readNotifications}} {
		if err := step.fn(ctx, now); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", step.name, err))
			if r.Metrics != nil {
				r.Metrics.ReaperError()
			}
		}
	}
	// Outside the metrics guard: the Settings screen reads it on an instance without metrics too.
	r.lastRun.Store(now.UnixNano())
	if r.Metrics != nil {
		r.Metrics.ReaperRan(now)
		if byType, err := r.Store.Drops().CountLiveByType(ctx); err == nil {
			r.Metrics.SetDropsLive(byType)
		}
	}
	return errors.Join(errs...)
}

// LastRun is when the last tick ran, by the clock it ran on, or the zero time before the first.
// The admin Settings screen reads it; the metric of the same fact is for Prometheus. It is this
// replica's tick, not the instance's: another replica's reaper keeps its own.
func (r *Reaper) LastRun() time.Time {
	if n := r.lastRun.Load(); n != 0 {
		return time.Unix(0, n).UTC()
	}
	return time.Time{}
}

func (r *Reaper) processed(step string, n int) {
	if r.Metrics != nil && n > 0 {
		r.Metrics.ReaperProcessed(step, n)
	}
}

func (r *Reaper) changed(slug string) {
	if r.OnChange != nil {
		r.OnChange(slug)
	}
}

// expire is step 1. The claim is the whole write, so no lease is needed: the same statement that
// selects an expired drop marks it deleted, and a second replica's claim cannot see it again.
func (r *Reaper) expire(ctx context.Context, now time.Time) error {
	drops, err := r.Store.Drops().ClaimExpired(ctx, now, r.batch())
	if err != nil {
		return err
	}
	for _, s := range drops {
		obs.LogEvent(r.log(), obs.Event{Name: "drop.expire", ActorKind: obs.ActorSystem, Source: obs.SourceReaper,
			TargetKind: "drop", Target: s.Slug, Details: map[string]any{"dropId": s.ID, "type": s.Type, "expiresAt": s.ExpiresAt}})
		r.changed(s.Slug)
	}
	r.processed("expire", len(drops))
	return nil
}

// oauthGrants is the last step: OAuth sign-ins past their idle or absolute expiry, with the access
// tokens they hold (design 2026-10-03 section 5.9). Nothing else would ever delete a sign-in whose
// client stopped refreshing, because only a refresh notices one has expired.
func (r *Reaper) oauthGrants(ctx context.Context, now time.Time) error {
	n, err := r.Store.OAuthGrants().DeleteExpired(ctx, now, r.batch())
	if err != nil {
		return err
	}
	r.processed("oauth", n)
	return nil
}

// readNotificationsKept is how long a read notification stays before the reaper removes it; an
// unread one stays until it is read (design 2026-10-24 section 4.3).
const readNotificationsKept = 30 * 24 * time.Hour

// readNotifications removes notifications read more than readNotificationsKept ago.
func (r *Reaper) readNotifications(ctx context.Context, now time.Time) error {
	n, err := r.Store.Notifications().DeleteReadBefore(ctx, now.Add(-readNotificationsKept), r.batch())
	if err != nil {
		return err
	}
	r.processed("notifications", n)
	return nil
}

// uploadTickets drops expired tickets, spent or not. A spent ticket is nothing but a hash, and its use
// is already in the event log as the draft it uploaded; it is kept until it expires only so that an
// upload still in flight can hand it back.
func (r *Reaper) uploadTickets(ctx context.Context, now time.Time) error {
	n, err := r.Store.UploadTickets().DeleteExpired(ctx, now, r.batch())
	if err != nil {
		return err
	}
	r.processed("uploads", n)
	return nil
}

// browserLinks drops expired browser links, opened or not. An opened link is nothing but a hash: the
// session it started lives in its cookie, and its use is in the event log as drop.link.open.
func (r *Reaper) browserLinks(ctx context.Context, now time.Time) error {
	n, err := r.Store.BrowserLinks().DeleteExpired(ctx, now, r.batch())
	if err != nil {
		return err
	}
	r.processed("links", n)
	return nil
}

// stalePendingAssets sweeps reservations whose upload never finished: a replica that died between the
// reservation and the ready flag leaves a pending row holding bytes (design 2026-10-04 section 16.1).
// The row and its bytes go first, with ReleasePending, and the object only once that worked: an upload
// that finishes just as it is swept either marked its row ready first, so the release finds nothing
// and the file is kept, or finds its row gone and abandons. A failed object delete leaves an object no
// row points at, which the drop's purge removes.
func (r *Reaper) stalePendingAssets(ctx context.Context, now time.Time) error {
	stale, err := r.Store.Assets().ListStalePending(ctx, now.Add(-r.staleAssetAge()), r.batch())
	if err != nil {
		return err
	}
	var errs []error
	done := 0
	for _, f := range stale {
		err := r.Store.Assets().ReleasePending(ctx, f.DropID, f.ID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("file %s/%s row: %w", f.DropID, f.ID, err))
			continue
		}
		done++
		if err := r.Blob.Delete(ctx, []string{deploy.AssetKey(f.DropID, f.ID)}); err != nil {
			errs = append(errs, fmt.Errorf("file %s/%s object: %w", f.DropID, f.ID, err))
		}
	}
	r.processed("assets_pending", done)
	return errors.Join(errs...)
}

// purge is step 2. Objects first, then the deploy rows, then the drop row. A failure anywhere leaves
// the rows and the lease, so the next sweep after the lease lapses retries from the top; deleting a
// prefix is safe on nothing and safe twice, so a retry costs a listing and nothing else.
func (r *Reaper) purge(ctx context.Context, now time.Time) error {
	drops, err := r.Store.Drops().ClaimForPurge(ctx, now.Add(-r.PurgeGrace), now, now.Add(r.leaseTTL()), r.batch())
	if err != nil {
		return err
	}
	var errs []error
	done := 0
	for _, s := range drops {
		inFlight, err := hasDeployInFlight(ctx, r.Store, s.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("drop %s deploys: %w", s.Slug, err))
			continue
		}
		if inFlight {
			// Deleting the prefix now would take objects an upload is still writing and fail that
			// deploy in a confusing way. The lease keeps the drop out of the way until it lapses,
			// by which time the deploy has landed or the janitor has failed it.
			r.log().Info("purge deferred, the drop still has a deploy in flight", "slug", s.Slug, "drop", s.ID)
			continue
		}
		if err := deploy.DeleteDropObjects(ctx, r.Blob, s.ID); err != nil {
			errs = append(errs, fmt.Errorf("drop %s objects: %w", s.Slug, err))
			continue
		}
		deleted, err := r.deleteRows(ctx, s.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("drop %s rows: %w", s.Slug, err))
			continue
		}
		if !deleted {
			r.log().Warn("a deploy started while this drop was being purged, its rows stay for the next pass",
				"slug", s.Slug, "drop", s.ID)
			continue
		}
		done++
		obs.LogEvent(r.log(), obs.Event{Name: "drop.purge", ActorKind: obs.ActorSystem, Source: obs.SourceReaper,
			TargetKind: "drop", Target: s.Slug, Details: map[string]any{"dropId": s.ID, "type": s.Type, "reason": s.DeletedReason}})
	}
	r.processed("purge", done)
	return errors.Join(errs...)
}

// hasDeployInFlight reports whether the drop still holds a pending deploy.
func hasDeployInFlight(ctx context.Context, st store.Store, dropID string) (bool, error) {
	deps, err := st.Deploys().ListByDrop(ctx, dropID)
	if err != nil {
		return false, err
	}
	for _, d := range deps {
		if d.Status == store.DeployPending {
			return true, nil
		}
	}
	return false, nil
}

// deleteRows removes the deploy rows before the drop row, because deploys.drop_id is a foreign key
// and the other order fails while any deploy row remains. A missing drop row means another replica
// that took the same lapsed lease finished first, which is the outcome this wanted anyway.
//
// The check for a deploy in flight is repeated here, inside the transaction, because the one before
// the objects were deleted is a moment old: a request that read the drop while it was still live can
// insert a pending deploy in between. Deleting the rows under that upload would leave every object it
// writes from here on with no row to claim it, which no later pass could ever find. Keeping the rows
// instead costs one more sweep: the deploy fails against a drop it can see is deleted, and the next
// pass after the lease lapses purges the prefix again.
func (r *Reaper) deleteRows(ctx context.Context, dropID string) (bool, error) {
	deleted := false
	err := r.Store.Tx(ctx, func(tx store.Store) error {
		inFlight, err := hasDeployInFlight(ctx, tx, dropID)
		if err != nil || inFlight {
			return err
		}
		if err := tx.Grants().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		if err := tx.Notifications().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		if err := tx.Social().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		// The drop's documents and usage row (site database design, section 12): explicit, ahead of the
		// drop row, so a purge that fails here is retried like any other; the foreign keys' cascade is
		// the safety net behind it.
		if err := tx.Docs().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		// The drop's files, their usage row and its stored limits (design 2026-10-04 section 19), the
		// same way. Their objects went with the drop prefix above.
		if err := tx.Assets().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		if err := tx.DropLimits().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		// The drop's query approvals and run counters (connectors design 2026-10-26 section 13); its
		// versions' queries go with the deploy rows below.
		if err := tx.Connectors().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		if err := tx.Deploys().DeleteByDrop(ctx, dropID); err != nil {
			return err
		}
		if err := tx.Drops().HardDelete(ctx, dropID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		deleted = true
		return nil
	})
	return deleted, err
}

// janitor is step 3: lapsed pending deploys become failed, and failed deploys lose their objects.
// expiredPlans closes the plans nobody committed by their deadline (design 2026-11-11 section 6.3): each becomes failed, and a drop the plan created goes with it, freeing the name. It runs
// before the janitor, whose purge pass removes the plan's objects in the same tick.
func (r *Reaper) expiredPlans(ctx context.Context, now time.Time) error {
	plans, err := r.Store.Deploys().ClaimExpiredPlans(ctx, now, now.Add(r.leaseTTL()), r.batch())
	if err != nil {
		return err
	}
	var errs []error
	done := 0
	for i := range plans {
		d := &plans[i]
		err := deploy.ClosePlan(ctx, r.Store, d, true, "The plan expired before it was committed.", now)
		if errors.Is(err, deploy.ErrNotPlanned) {
			continue // committed or abandoned since the claim
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("plan %s: %w", d.ID, err))
			continue
		}
		done++
		if s, err := r.Store.Drops().Get(ctx, d.DropID); err == nil {
			r.changed(s.Slug)
		}
	}
	r.processed("plans_expired", done)
	return errors.Join(errs...)
}

func (r *Reaper) janitor(ctx context.Context, now time.Time) error {
	var errs []error
	lapsed, err := r.Store.Deploys().ClaimLapsedPending(ctx, now, now.Add(r.leaseTTL()), r.batch())
	if err != nil {
		return err
	}
	done := 0
	for _, d := range lapsed {
		slug, failed, err := r.failAbandoned(ctx, now, d.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("deploy %s: %w", d.ID, err))
			continue
		}
		if !failed {
			continue
		}
		done++
		r.log().Warn("abandoned deploy failed by the janitor", "deploy", d.ID, "drop", d.DropID)
		if slug != "" {
			r.changed(slug)
		}
	}
	r.processed("janitor_failed", done)

	failed, err := r.Store.Deploys().ClaimUnpurged(ctx, []store.DeployStatus{store.DeployFailed}, now, now, now.Add(r.leaseTTL()), 0, r.batch())
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	errs = append(errs, r.purgeDeploys(ctx, now, failed, "janitor_purged")...)
	return errors.Join(errs...)
}

// failAbandoned marks one claimed deploy failed and, when its drop has never had a live deploy,
// soft-deletes the drop so its slug is free at once.
//
// Neither write is a decision made from the read above it. Both are conditional statements, and the
// reason is the same for each: this transaction's reads take no row lock on Postgres, whose
// transactions are READ COMMITTED, so the run that owns the deploy can commit its flip after either
// read and before the write it feeds. ClaimLapsedPending does not close that window, it only moves
// lease_until and leaves the row pending. Writing the claimed copy back would turn a deploy that
// had gone live into a failed one, and the purge pass in the same tick claims a failed deploy with
// purged_at null and empties the very prefix the drop's current_deploy_id points at. An earlier
// version of this comment rested on a guarantee the store no longer has, that every transaction
// took a write lock at BEGIN, which is exactly how this survived two reviews.
//
// The two writes are in that order for a second reason as well: every writer that touches both rows
// takes the deploy row before the drop row, here, in the flip and in the whole-drop purge below.
// Two of them in the other order would deadlock, and Postgres would have to break it.
//
// It reports the slug to invalidate, empty when no drop was deleted, and whether the deploy was
// failed by this call.
func (r *Reaper) failAbandoned(ctx context.Context, now time.Time, id string) (slug string, failed bool, err error) {
	err = r.Store.Tx(ctx, func(tx store.Store) error {
		d, err := tx.Deploys().Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil // a drop purge took the row between the claim and here
		}
		if err != nil {
			return err
		}
		if d.Status != store.DeployPending {
			// The run finished before this read. The lease this claim wrote means nothing to any
			// other status, so there is nothing to undo.
			return nil
		}
		d.Status = store.DeployFailed
		d.Error = abandonedError
		d.FinishedAt = &now
		d.LeaseUntil = nil
		fired, err := tx.Deploys().Transition(ctx, d, store.DeployPending)
		if err != nil {
			return err
		}
		if !fired {
			// The run finished after that read: its flip has taken the deploy out of pending and the
			// drop may already be serving it. Nothing is written and nothing is deleted, which
			// leaves this deploy to whoever owns it now.
			return nil
		}
		failed = true
		drop, err := tx.Drops().Get(ctx, d.DropID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// The read above is for the slug to invalidate. Whether the drop may be freed is the
		// statement's own condition, evaluated where it is written: a flip committing between this
		// read and this write would otherwise have the drop soft-deleted behind a deploy that had
		// just published it, and the whole-drop purge then empties it.
		deleted, err := tx.Drops().SoftDeleteUnpublished(ctx, drop.ID, d.ID, store.ReasonFailedFirstDeploy, now)
		if err != nil {
			return err
		}
		if deleted {
			slug = drop.Slug
		}
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return slug, failed, nil
}

// superseded is step 4, and since versions exist it is the versions step: the objects of superseded
// and ready deploys go once the grace period has passed and only beyond the newest KeepHistory of
// them per drop, ranked by creation. The step keeps its name so the metric label stays stable.
func (r *Reaper) superseded(ctx context.Context, now time.Time) error {
	cutoff := now.Add(-r.GracePeriod)
	deps, err := r.Store.Deploys().ClaimPrunable(ctx, store.PruneQuery{KeepHistory: r.KeepHistory, KeepDrafts: r.KeepDrafts,
		Cutoff: cutoff, Now: now, LeaseUntil: now.Add(r.leaseTTL()), Limit: r.batch()})
	if err != nil {
		return err
	}
	return errors.Join(r.purgeDeploys(ctx, now, deps, "superseded")...)
}

// purgeDeploys deletes the objects of claimed deploys and records purged_at. purging_at is stamped
// before the first delete and purged_at after the last, so an interrupted pass leaves a row that is
// already unpublishable (purging_at) and still unfinished (purged_at null): the next sweep claims it
// again and repeats a delete that is safe twice.
//
// The statuses it is called with are failed, superseded and ready, and none of the three is what a
// drop serves at the moment of the claim, which the live status guards. A ready or superseded deploy
// beyond keepHistory is one the author has moved past: the newest KeepHistory versions per drop are
// never claimed, so what reaches here is history nobody kept.
//
// What makes the prefix safe to empty is the claim and not the status. Failed is terminal and
// nothing turns it back, but superseded is not any more: a superseded version is a kept one, and
// internal/deploy's Publish makes any kept version live again. So the claim's lease is what says a
// version is this pass's, and Publish refuses a target that carries one, in its own read and in the
// statement that writes. markPurged's own refusal of a live row is the backstop behind that.
//
// Which is why the lease is renewed per deploy here rather than taken once for the batch. The claim
// leases up to a batch of rows for one TTL, and the pass then works through them against a blob
// store that may be slow: a batch whose deletes outrun the TTL leaves the rows at the end of it
// carrying a lease that has lapsed, and a lapsed lease is exactly what Publish is allowed to write
// live through. An editor publishing such a version then gets a 200 while this pass empties its
// prefix, markPurged refuses the row for being live, and the drop answers 503 on every path with a
// row that still says live and is not marked purged. The renewal is what closes that: it is
// conditional on the lease still being live, so a pass that has outrun it is told so and leaves the
// deploy for the next tick instead of deleting objects it no longer holds the claim to. The window
// that remains is a single deploy's own purge outrunning a whole TTL, which is one prefix listing
// and its deletes rather than a batch of them.
func (r *Reaper) purgeDeploys(ctx context.Context, now time.Time, deps []store.Deploy, step string) []error {
	var errs []error
	done := 0
	for _, d := range deps {
		// The clock is read here rather than taken from the tick, because the whole point is that
		// this pass may have been running for longer than its lease.
		at := r.now()
		held, err := r.Store.Deploys().RenewLeaseHeld(ctx, d.ID, at, at.Add(r.leaseTTL()))
		if err != nil {
			errs = append(errs, fmt.Errorf("deploy %s lease: %w", d.ID, err))
			continue
		}
		if !held {
			// Nothing is lost: the row keeps purged_at null, so the next tick claims it again. A row
			// another replica took after the lapse is being purged by that replica instead.
			r.log().Warn("the purge pass outran its lease on this deploy, leaving it for the next tick",
				"deploy", d.ID, "drop", d.DropID, "step", step)
			continue
		}
		// The stamp goes on before the first delete, so from here on nothing publishes this version
		// whatever happens to the lease: a pass that dies mid-delete leaves a row the next tick
		// claims again and finishes, and that no publish can make live in between.
		marking, err := r.Store.Deploys().MarkPurging(ctx, d.ID, at)
		if err != nil {
			errs = append(errs, fmt.Errorf("deploy %s purging: %w", d.ID, err))
			continue
		}
		if !marking {
			r.log().Warn("a deploy claimed for purging moved before its objects were touched, leaving it",
				"deploy", d.ID, "drop", d.DropID, "step", step)
			continue
		}
		if err := deploy.DeleteDeployObjects(ctx, r.Blob, d.DropID, d.ID); err != nil {
			errs = append(errs, fmt.Errorf("deploy %s objects: %w", d.ID, err))
			continue
		}
		marked, err := r.markPurged(ctx, now, d.ID)
		if err != nil {
			errs = append(errs, fmt.Errorf("deploy %s row: %w", d.ID, err))
			continue
		}
		if marked {
			done++
			if r.OnServingChange != nil {
				r.OnServingChange(d.DropID)
			}
		}
	}
	r.processed(step, done)
	return errs
}

// markPurged records that a deploy's objects are gone. The row is re-read inside the transaction
// rather than written back from the claimed copy, so a cause the deploy's own failure path recorded
// in between survives, and a row another replica already purged or already deleted is success.
//
// The write carries no status change, so the status it is conditional on is the one that read
// returned. What the condition buys is the same thing it buys the two transitions: a row something
// else has moved between the read and the write is not written back from this copy.
//
// A row that is live is refused outright rather than stamped, and it is refused before the write
// rather than left to the condition, because the condition would happily fire: the status this read
// returned is the status it would write from. purged_at on a live deploy is the one state nothing
// downstream has an answer for, since it says the objects behind the prefix a drop is serving are
// gone. It should be unreachable now that Publish refuses a leased target in the statement that
// writes, which is what makes this a backstop worth its four lines rather than a path anything is
// expected to take, and it says so in the log if it is ever reached.
func (r *Reaper) markPurged(ctx context.Context, now time.Time, id string) (bool, error) {
	marked := false
	err := r.Store.Tx(ctx, func(tx store.Store) error {
		d, err := tx.Deploys().Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil // a drop purge took the row while its objects were being deleted
		}
		if err != nil {
			return err
		}
		if d.PurgedAt != nil {
			return nil
		}
		if d.Status == store.DeployLive {
			r.log().Error("a deploy claimed for purging is live, leaving its row alone",
				"deploy", id, "drop", d.DropID)
			return nil
		}
		was := d.Status
		d.PurgedAt = &now
		d.LeaseUntil = nil
		fired, err := tx.Deploys().Transition(ctx, d, was)
		if err != nil {
			return err
		}
		// A purged version can never be published again, so its queries hold no source any more
		// (connectors design 2026-10-26 section 8.5).
		if fired {
			if err := tx.Connectors().DeleteDeployQueries(ctx, id); err != nil {
				return err
			}
		}
		marked = fired
		return nil
	})
	return marked, err
}
