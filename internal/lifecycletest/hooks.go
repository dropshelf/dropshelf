package lifecycletest

import (
	"context"
	"time"

	"github.com/dropshelf/dropshelf/internal/store"
)

// Hooks fire a callback at a named store call. Each field is one call site the lifecycle code has a
// read-write gap at, or a claim that only moves a lease and leaves the row for someone else to
// change, and the callback is where a test commits the other operation.
//
// A Before hook runs before the call reaches the store, so the read sees what the callback
// committed. An After hook runs once the call has returned, so the read carries what was there
// before it. Which one a finding needs is the whole difference between demonstrating it and
// demonstrating nothing, so the two are separate fields rather than one flag.
//
// Every field is optional and every hook is called synchronously, on the goroutine making the call.
// Wrap them in Once when the call site is one production reaches more than once.
//
// A read-write gap has two ends, and a fix closes it by changing one of them: a locked re-read
// replaces the read, and a conditional write replaces the write. So a test that has to keep firing
// across a fix plants one Once at both ends, the After hook on the read and the Before hook on the
// write, and whichever end the fix leaves alone still fires it inside the gap. A fix that replaces
// both ends fires neither, and then the test's own witness assertion fails loudly and says to move
// the hook, which is a red test with an instruction in it rather than a false pass or a hang.
type Hooks struct {
	// InTx decides where the hooks fire, and the two places are exclusive because a test wants one
	// or the other and never both.
	//
	// False, the default, fires them on the store handed to Wrap and leaves transactions alone: what
	// a callback drives is then the real store, which is what a test wants when the operation it is
	// interleaving with has to be able to commit. This is the shape internal/api and internal/reaper
	// use.
	//
	// True fires them on the transaction-scoped store instead, and only there. That is where a read
	// under READ COMMITTED takes no row lock, so it is the only place the Postgres findings live; a
	// hook outside the transaction would fire before it opened and demonstrate a different thing.
	InTx bool

	// BeforeDeployGet fires before a deploy row is read by id. It is the failure path's re-read in
	// internal/deploy, which decides from that row whether the deploy is still this replica's to
	// clean up.
	BeforeDeployGet func()
	// AfterDeployGet fires once a deploy row has been read by id, carrying the row the read returned
	// and nil when it failed. It is the janitor's re-read and the flip's, both of which then write
	// from the copy the read returned.
	//
	// It carries the row because more than one call site reaches it in a single tick, and a hook that
	// has to fire at one of them says which by looking at what was read rather than by counting
	// calls.
	AfterDeployGet func(d *store.Deploy)
	// BeforeDeployUpdate fires before a deploy row is written, carrying the row about to be written.
	// Both writes reach it, the whole-row one and the conditional one, which are the same write with
	// and without its guard: every production status change is the conditional one now, and the
	// whole-row write is what a test uses to arrange a row. It is the far end of the same gap
	// AfterDeployGet is the near end of, for the janitor's write and the flip's, so a fix that takes
	// a row lock on the read still leaves this firing inside the gap.
	BeforeDeployUpdate func(d *store.Deploy)
	// AfterDeployClaimLapsedPending fires once the janitor's claim has returned. The claim only moves
	// lease_until, so the run that owns the deploy can still commit its flip after it.
	AfterDeployClaimLapsedPending func()
	// AfterDeployListByDrop fires once a drop's deploys have been listed, which is the purge's check
	// for a deploy in flight.
	AfterDeployListByDrop func()

	// BeforeDropCreate fires before a drop row is inserted, carrying the row about to be written. It
	// is where a test can take the slug out from under a generated one, which is a collision and not
	// a race: the insert that follows fails for the reason a real collision fails.
	BeforeDropCreate func(s *store.Drop)
	// AfterDropGet fires once a drop row has been read by id, carrying the row the read returned and
	// nil when it failed. It is the flip's re-read, and the gap between it and the pointer write the
	// flip makes afterwards is where a concurrent retention change lands.
	AfterDropGet func(s *store.Drop)
	// BeforeDropSetCurrentDeploy fires before the flip's field-scoped pointer write, carrying the two
	// ids it is about to write. It is the far end of the gap AfterDropGet is the near end of, so a
	// fix that replaces the flip's re-read still leaves this firing inside the gap, and it fires
	// before the statement rather than after, so the row lock that statement takes is not yet held:
	// whatever a callback drives here can still commit.
	BeforeDropSetCurrentDeploy func(id, deployID string)
	// AfterDropGetBySlug fires once a drop row has been read by slug. It is the read a control-plane
	// handler obtains the row it then writes from, and it is outside any transaction.
	AfterDropGetBySlug func()
	// AfterDropCountLiveByOwner fires once an owner's live drops have been counted. The count is what
	// the drop limit is decided from, and a plain COUNT excludes nothing under READ COMMITTED.
	AfterDropCountLiveByOwner func()
	// AfterDropSumUsedBytesByOwner fires once an owner's used bytes have been summed, which is the
	// figure the storage quota is decided from. A flip that commits after it is an upload moving from
	// reserved to live inside the check.
	AfterDropSumUsedBytesByOwner func()
	// AfterDropSumLiveBytesByOwner fires once an owner's live bytes have been summed. The quota check
	// does not read them on their own; a check that did, and then read the reservations, would have
	// a flip committing here counted in neither.
	AfterDropSumLiveBytesByOwner func()
	// AfterDropClaimForPurge fires once the purge's claim has returned.
	AfterDropClaimForPurge func()

	// AfterUserList fires once every user has been listed, which is the last-enabled-admin rule's
	// count in internal/admin. The gap between it and the disable that follows is where another
	// admin's disable would commit if nothing serialised the two.
	AfterUserList func()

	// AfterQuotaGet fires once a member's stored limits have been read: the near end of a partial
	// change that writes back the fields it leaves out from this read, so another change committing
	// after it would be undone.
	AfterQuotaGet func()
}

// Wrap returns st with h's hooks planted in it. Everything not hooked, Tx included, delegates
// straight through, so the operation under test runs on production code and the write it makes is
// the real one.
func Wrap(st store.Store, h Hooks) store.Store {
	return &hookStore{Store: st, h: h, fire: !h.InTx}
}

// StaleDeploy returns st with one deploy read posed: every Get of stale.ID answers with a copy of
// stale, whatever the row actually says, inside transactions and out. Everything else, the writes
// included, is st.
//
// It is for one thing: posing the near end of a read-write gap. A conditional write is the far end
// of such a gap, and what has to reach it is a read that returned a status the row no longer holds.
// On Postgres that happens by itself, because a READ COMMITTED re-read takes no row lock, and a
// test should drive it with two real transactions and a Gap where it can. Posing the read is what
// lets a test hold the write to its condition without staging the interleaving, which matters
// because a fix that removed the write's guard would otherwise be caught only by the staged test.
//
// What it does not establish is that the interleaving is reachable. That claim belongs to a test
// against the driver where it is.
func StaleDeploy(st store.Store, stale *store.Deploy) store.Store {
	return &staleStore{Store: st, stale: stale}
}

type staleStore struct {
	store.Store
	stale *store.Deploy
}

func (s *staleStore) Deploys() store.DeployRepo {
	return &staleDeploys{DeployRepo: s.Store.Deploys(), stale: s.stale}
}

func (s *staleStore) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	return s.Store.Tx(ctx, func(tx store.Store) error {
		return fn(&staleStore{Store: tx, stale: s.stale})
	})
}

func (s *staleStore) Savepoint(ctx context.Context, fn func(tx store.Store) error) error {
	return s.Store.Savepoint(ctx, func(tx store.Store) error {
		return fn(&staleStore{Store: tx, stale: s.stale})
	})
}

type staleDeploys struct {
	store.DeployRepo
	stale *store.Deploy
}

func (r *staleDeploys) Get(ctx context.Context, id string) (*store.Deploy, error) {
	if id == r.stale.ID {
		out := *r.stale
		return &out, nil
	}
	return r.DeployRepo.Get(ctx, id)
}

func (r *staleDeploys) GetMany(ctx context.Context, ids []string) (map[string]*store.Deploy, error) {
	out, err := r.DeployRepo.GetMany(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if id == r.stale.ID {
			d := *r.stale
			out[id] = &d
		}
	}
	return out, nil
}

func (r *staleDeploys) StatusOf(ctx context.Context, id string) (store.DeployStatus, error) {
	if id == r.stale.ID {
		return r.stale.Status, nil
	}
	return r.DeployRepo.StatusOf(ctx, id)
}

// hookStore is a store whose repositories fire h's hooks when fire is set. Wrap builds the outer
// one; Tx builds the inner one, and which of the two fires is Hooks.InTx.
type hookStore struct {
	store.Store
	h    Hooks
	fire bool
}

func (s *hookStore) Drops() store.DropRepo {
	if !s.fire {
		return s.Store.Drops()
	}
	return &hookDrops{DropRepo: s.Store.Drops(), h: s.h}
}

func (s *hookStore) Users() store.UserRepo {
	if !s.fire {
		return s.Store.Users()
	}
	return &hookUsers{UserRepo: s.Store.Users(), h: s.h}
}

func (s *hookStore) Quotas() store.QuotaRepo {
	if !s.fire {
		return s.Store.Quotas()
	}
	return &hookQuotas{QuotaRepo: s.Store.Quotas(), h: s.h}
}

func (s *hookStore) Deploys() store.DeployRepo {
	if !s.fire {
		return s.Store.Deploys()
	}
	return &hookDeploys{DeployRepo: s.Store.Deploys(), h: s.h}
}

func (s *hookStore) Tx(ctx context.Context, fn func(tx store.Store) error) error {
	return s.Store.Tx(ctx, func(tx store.Store) error {
		if !s.h.InTx {
			return fn(tx)
		}
		return fn(&hookStore{Store: tx, h: s.h, fire: true})
	})
}

// Savepoint carries the hooks into the nested scope the way Tx carries them into the transaction.
// Without this the store handed to a savepoint's callback would be the real one, so a hook on a
// call made inside a savepoint would silently not fire, which is the shape a test for the
// generated-slug retry needs most.
func (s *hookStore) Savepoint(ctx context.Context, fn func(tx store.Store) error) error {
	return s.Store.Savepoint(ctx, func(tx store.Store) error {
		if !s.h.InTx {
			return fn(tx)
		}
		return fn(&hookStore{Store: tx, h: s.h, fire: true})
	})
}

type hookDrops struct {
	store.DropRepo
	h Hooks
}

func (r *hookDrops) Create(ctx context.Context, s *store.Drop) error {
	if r.h.BeforeDropCreate != nil {
		r.h.BeforeDropCreate(s)
	}
	return r.DropRepo.Create(ctx, s)
}

func (r *hookDrops) Get(ctx context.Context, id string) (*store.Drop, error) {
	out, err := r.DropRepo.Get(ctx, id)
	if r.h.AfterDropGet != nil {
		r.h.AfterDropGet(out)
	}
	return out, err
}

func (r *hookDrops) GetBySlug(ctx context.Context, slug string) (*store.Drop, error) {
	out, err := r.DropRepo.GetBySlug(ctx, slug)
	if r.h.AfterDropGetBySlug != nil {
		r.h.AfterDropGetBySlug()
	}
	return out, err
}

func (r *hookDrops) SetCurrentDeploy(ctx context.Context, id, deployID string, expectPrev *string, at time.Time) (bool, error) {
	if r.h.BeforeDropSetCurrentDeploy != nil {
		r.h.BeforeDropSetCurrentDeploy(id, deployID)
	}
	return r.DropRepo.SetCurrentDeploy(ctx, id, deployID, expectPrev, at)
}

func (r *hookDrops) CountLiveByOwner(ctx context.Context, ownerID string) (int, error) {
	n, err := r.DropRepo.CountLiveByOwner(ctx, ownerID)
	if r.h.AfterDropCountLiveByOwner != nil {
		r.h.AfterDropCountLiveByOwner()
	}
	return n, err
}

func (r *hookDrops) SumUsedBytesByOwner(ctx context.Context, ownerID, excludeDropID string) (int64, error) {
	n, err := r.DropRepo.SumUsedBytesByOwner(ctx, ownerID, excludeDropID)
	if r.h.AfterDropSumUsedBytesByOwner != nil {
		r.h.AfterDropSumUsedBytesByOwner()
	}
	return n, err
}

func (r *hookDrops) SumLiveBytesByOwner(ctx context.Context, ownerID, excludeDropID string) (int64, error) {
	n, err := r.DropRepo.SumLiveBytesByOwner(ctx, ownerID, excludeDropID)
	if r.h.AfterDropSumLiveBytesByOwner != nil {
		r.h.AfterDropSumLiveBytesByOwner()
	}
	return n, err
}

func (r *hookDrops) ClaimForPurge(ctx context.Context, deletedBefore, now, leaseUntil time.Time, limit int) ([]store.Drop, error) {
	out, err := r.DropRepo.ClaimForPurge(ctx, deletedBefore, now, leaseUntil, limit)
	if r.h.AfterDropClaimForPurge != nil {
		r.h.AfterDropClaimForPurge()
	}
	return out, err
}

type hookUsers struct {
	store.UserRepo
	h Hooks
}

func (r *hookUsers) List(ctx context.Context) ([]store.User, error) {
	out, err := r.UserRepo.List(ctx)
	if r.h.AfterUserList != nil {
		r.h.AfterUserList()
	}
	return out, err
}

type hookQuotas struct {
	store.QuotaRepo
	h Hooks
}

func (r *hookQuotas) Get(ctx context.Context, userID string) (*store.Quota, error) {
	out, err := r.QuotaRepo.Get(ctx, userID)
	if r.h.AfterQuotaGet != nil {
		r.h.AfterQuotaGet()
	}
	return out, err
}

type hookDeploys struct {
	store.DeployRepo
	h Hooks
}

func (r *hookDeploys) Get(ctx context.Context, id string) (*store.Deploy, error) {
	if r.h.BeforeDeployGet != nil {
		r.h.BeforeDeployGet()
	}
	out, err := r.DeployRepo.Get(ctx, id)
	if r.h.AfterDeployGet != nil {
		r.h.AfterDeployGet(out)
	}
	return out, err
}

func (r *hookDeploys) GetMany(ctx context.Context, ids []string) (map[string]*store.Deploy, error) {
	if r.h.BeforeDeployGet != nil {
		r.h.BeforeDeployGet()
	}
	out, err := r.DeployRepo.GetMany(ctx, ids)
	if r.h.AfterDeployGet != nil {
		for _, id := range ids {
			r.h.AfterDeployGet(out[id])
		}
	}
	return out, err
}

func (r *hookDeploys) StatusOf(ctx context.Context, id string) (store.DeployStatus, error) {
	// Tests that interleave work at a deploy read keep that gap when only its status is needed.
	// The full row is read only when a hook needs the same observation Get supplied.
	if r.h.BeforeDeployGet != nil || r.h.AfterDeployGet != nil {
		d, err := r.Get(ctx, id)
		if err != nil {
			return "", err
		}
		return d.Status, nil
	}
	return r.DeployRepo.StatusOf(ctx, id)
}

func (r *hookDeploys) Update(ctx context.Context, d *store.Deploy) error {
	if r.h.BeforeDeployUpdate != nil {
		r.h.BeforeDeployUpdate(d)
	}
	return r.DeployRepo.Update(ctx, d)
}

func (r *hookDeploys) Transition(ctx context.Context, d *store.Deploy, from store.DeployStatus) (bool, error) {
	if r.h.BeforeDeployUpdate != nil {
		r.h.BeforeDeployUpdate(d)
	}
	return r.DeployRepo.Transition(ctx, d, from)
}

func (r *hookDeploys) TransitionUnleased(ctx context.Context, d *store.Deploy, from store.DeployStatus, now time.Time) (bool, error) {
	if r.h.BeforeDeployUpdate != nil {
		r.h.BeforeDeployUpdate(d)
	}
	return r.DeployRepo.TransitionUnleased(ctx, d, from, now)
}

func (r *hookDeploys) ClaimLapsedPending(ctx context.Context, now, leaseUntil time.Time, limit int) ([]store.Deploy, error) {
	out, err := r.DeployRepo.ClaimLapsedPending(ctx, now, leaseUntil, limit)
	if r.h.AfterDeployClaimLapsedPending != nil {
		r.h.AfterDeployClaimLapsedPending()
	}
	return out, err
}

func (r *hookDeploys) ListByDrop(ctx context.Context, dropID string) ([]store.Deploy, error) {
	out, err := r.DeployRepo.ListByDrop(ctx, dropID)
	if r.h.AfterDeployListByDrop != nil {
		r.h.AfterDeployListByDrop()
	}
	return out, err
}
