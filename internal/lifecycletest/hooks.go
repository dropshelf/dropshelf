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
	// AfterDeployGet fires once a deploy row has been read by id. It is the janitor's re-read and the
	// flip's, both of which then write from the copy the read returned.
	AfterDeployGet func()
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
	// AfterSiteGet fires once a site row has been read by id. It is the flip's re-read, and the gap
	// between it and the flip's whole-row write is where a concurrent retention change lands.
	AfterSiteGet func()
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
		r.h.AfterSiteGet()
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
		r.h.AfterDeployGet()
	}
	return out, err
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
