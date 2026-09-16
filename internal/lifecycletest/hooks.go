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
	// AfterDeployListBySite fires once a site's deploys have been listed, which is the purge's check
	// for a deploy in flight.
	AfterDeployListBySite func()

	// BeforeSiteCreate fires before a site row is inserted, carrying the row about to be written. It
	// is where a test can take the slug out from under a generated one, which is a collision and not
	// a race: the insert that follows fails for the reason a real collision fails.
	BeforeSiteCreate func(s *store.Site)
	// AfterSiteGet fires once a site row has been read by id, carrying the row the read returned and
	// nil when it failed. It is the flip's re-read, and the gap between it and the pointer write the
	// flip makes afterwards is where a concurrent retention change lands.
	AfterSiteGet func(s *store.Site)
	// BeforeSiteUpdate fires before a site row is written whole, carrying the row about to be
	// written. No production code makes that write any more: the flip, which was its one caller,
	// publishes through the field-scoped writes instead. It is still here because the store still
	// has the method and a test may still drive it, and because a caller that reached for it again is
	// worth being able to observe.
	BeforeSiteUpdate func(s *store.Site)
	// BeforeSiteSetCurrentDeploy fires before the flip's field-scoped pointer write, carrying the two
	// ids it is about to write. It is the far end of the gap AfterSiteGet is the near end of, so a
	// fix that replaces the flip's re-read still leaves this firing inside the gap, and it fires
	// before the statement rather than after, so the row lock that statement takes is not yet held:
	// whatever a callback drives here can still commit.
	BeforeSiteSetCurrentDeploy func(id, deployID string)
	// AfterSiteGetBySlug fires once a site row has been read by slug. It is the read a control-plane
	// handler obtains the row it then writes from, and it is outside any transaction.
	AfterSiteGetBySlug func()
	// AfterSiteCountLiveByOwner fires once an owner's live sites have been counted. The count is what
	// the site limit is decided from, and a plain COUNT excludes nothing under READ COMMITTED.
	AfterSiteCountLiveByOwner func()
	// AfterSiteClaimForPurge fires once the purge's claim has returned.
	AfterSiteClaimForPurge func()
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
// It is for one thing, and it is the half of a read-write gap that SQLite will not let a test drive.
// A conditional write is the far end of such a gap, and what has to reach it is a read that returned
// a status the row no longer holds. On Postgres that happens by itself, because a READ COMMITTED
// re-read takes no row lock, and a test there should drive it with two real transactions and a Gap
// rather than reach for this. On SQLite it cannot happen at all: transactions are BEGIN IMMEDIATE,
// so nothing commits inside another transaction's. Posing the read is what lets the hermetic suite
// still hold the write to its condition, which matters because the write is the same statement on
// both drivers and a fix that removed its guard would otherwise be caught only where a backend is
// configured.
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

// hookStore is a store whose repositories fire h's hooks when fire is set. Wrap builds the outer
// one; Tx builds the inner one, and which of the two fires is Hooks.InTx.
type hookStore struct {
	store.Store
	h    Hooks
	fire bool
}

func (s *hookStore) Sites() store.SiteRepo {
	if !s.fire {
		return s.Store.Sites()
	}
	return &hookSites{SiteRepo: s.Store.Sites(), h: s.h}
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

type hookSites struct {
	store.SiteRepo
	h Hooks
}

func (r *hookSites) Create(ctx context.Context, s *store.Site) error {
	if r.h.BeforeSiteCreate != nil {
		r.h.BeforeSiteCreate(s)
	}
	return r.SiteRepo.Create(ctx, s)
}

func (r *hookSites) Get(ctx context.Context, id string) (*store.Site, error) {
	out, err := r.SiteRepo.Get(ctx, id)
	if r.h.AfterSiteGet != nil {
		r.h.AfterSiteGet(out)
	}
	return out, err
}

func (r *hookSites) GetBySlug(ctx context.Context, slug string) (*store.Site, error) {
	out, err := r.SiteRepo.GetBySlug(ctx, slug)
	if r.h.AfterSiteGetBySlug != nil {
		r.h.AfterSiteGetBySlug()
	}
	return out, err
}

func (r *hookSites) Update(ctx context.Context, s *store.Site) error {
	if r.h.BeforeSiteUpdate != nil {
		r.h.BeforeSiteUpdate(s)
	}
	return r.SiteRepo.Update(ctx, s)
}

func (r *hookSites) SetCurrentDeploy(ctx context.Context, id, deployID string, expectPrev *string, at time.Time) (bool, error) {
	if r.h.BeforeSiteSetCurrentDeploy != nil {
		r.h.BeforeSiteSetCurrentDeploy(id, deployID)
	}
	return r.SiteRepo.SetCurrentDeploy(ctx, id, deployID, expectPrev, at)
}

func (r *hookSites) CountLiveByOwner(ctx context.Context, ownerID string) (int, error) {
	n, err := r.SiteRepo.CountLiveByOwner(ctx, ownerID)
	if r.h.AfterSiteCountLiveByOwner != nil {
		r.h.AfterSiteCountLiveByOwner()
	}
	return n, err
}

func (r *hookSites) ClaimForPurge(ctx context.Context, deletedBefore, now, leaseUntil time.Time, limit int) ([]store.Site, error) {
	out, err := r.SiteRepo.ClaimForPurge(ctx, deletedBefore, now, leaseUntil, limit)
	if r.h.AfterSiteClaimForPurge != nil {
		r.h.AfterSiteClaimForPurge()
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

func (r *hookDeploys) ListBySite(ctx context.Context, siteID string) ([]store.Deploy, error) {
	out, err := r.DeployRepo.ListBySite(ctx, siteID)
	if r.h.AfterDeployListBySite != nil {
		r.h.AfterDeployListBySite()
	}
	return out, err
}
