package deploy

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/dropshelf/dropshelf/internal/access"
	"github.com/dropshelf/dropshelf/internal/auth"
	"github.com/dropshelf/dropshelf/internal/blob"
	"github.com/dropshelf/dropshelf/internal/obs"
	"github.com/dropshelf/dropshelf/internal/retention"
	"github.com/dropshelf/dropshelf/internal/slug"
	"github.com/dropshelf/dropshelf/internal/store"
)

var (
	ErrBusy      = errors.New("deploy: too many deploys in flight on this replica")
	ErrTooLarge  = errors.New("deploy: zip exceeds the size limit")
	ErrSlugTaken = errors.New("deploy: slug is taken")
	ErrPending   = errors.New("deploy: a deploy is already in progress")
	ErrSiteLimit = errors.New("deploy: site limit reached")
	ErrForbidden = errors.New("deploy: not the owner")
	// ErrSiteDeleted rejects a deploy for a site whose row has been deleted. It wraps store.ErrNotFound
	// because that is what the slug resolves to now: the row is invisible to GetBySlug and the name is
	// free again, so the not-found answer the API already gives an unknown slug, a 404, is the right one
	// here too.
	ErrSiteDeleted = fmt.Errorf("deploy: site has been deleted: %w", store.ErrNotFound)
	// ErrLeaseLost ends a run whose lease this replica could no longer renew. The deploy belongs to
	// whoever claims the lapsed lease next, so this run stops rather than finishing work it no longer
	// owns.
	ErrLeaseLost = errors.New("deploy: lease expired while the deploy was running")
	// ErrShuttingDown is the cause recorded on a deploy the process cancelled while draining. It
	// stands in for the bare context error so the row tells an operator, and the client polling it,
	// what actually happened.
	ErrShuttingDown = errors.New("deploy: server shutting down")
	// ErrDraining refuses a deploy on a replica that has begun draining. It is a sentinel of its own
	// rather than ErrBusy because the two are different facts and both end up in a log line and a
	// problem document: the slots are not full, the replica is leaving. Both answer 503 with a
	// Retry-After, because in both cases retrying is the right move and behind more than one replica
	// the retry lands somewhere that can serve it.
	ErrDraining = errors.New("deploy: this replica is shutting down")
	// ErrInvalidVisibility refuses a visibility that is not one of the three values.
	ErrInvalidVisibility = errors.New("deploy: visibility must be public, private or restricted")
	// ErrVersionGone refuses publishing a version whose objects the reaper has purged.
	ErrVersionGone = errors.New("deploy: that version's files have been purged and it cannot be published")
	// ErrAlreadyLive refuses publishing the version that is already live.
	ErrAlreadyLive = errors.New("deploy: that version is already live")
	// ErrNotAVersion refuses publishing a deploy that is neither ready nor superseded. In practice
	// that is a failed one: a pending deploy answers ErrPending first, whatever it was asked for, and
	// a live one answers ErrAlreadyLive unless the site points somewhere else, which is a row nothing
	// is meant to leave behind.
	ErrNotAVersion = errors.New("deploy: only a ready or superseded version can be published")
	// ErrMoved is a publish whose conditional write did not fire: another writer moved the site or
	// the version between the read and the write. The client's move is to look again and retry.
	ErrMoved = errors.New("deploy: the site changed while publishing, look again and retry")
)

// defaultRunTimeout bounds one background deploy.
const defaultRunTimeout = 15 * time.Minute

// defaultLeaseTTL matches the config default. A zero TTL would make the heartbeat's ticker interval
// zero, which panics, so Init never leaves it unset.
const defaultLeaseTTL = 2 * time.Minute

// rowTimeout bounds the row writes of the failure path and cleanupTimeout the object deletion that
// follows. Both run on a context detached from the run's own deadline: a deploy that failed because
// RunTimeout passed still has to have its row marked and its objects removed, and a cancelled context
// would skip both. They are separate budgets because the usual reason a deploy fails is the blob
// store misbehaving, and a List that hangs must not spend the row's time as well as its own.
//
// rowTimeout is granted per write and not once for the whole path, which is the same reasoning one
// step smaller. The deploy row and the site row are written for different reasons, and a store slow
// enough to time out the first write is precisely the store the second has to survive: on a shared
// budget the slug write would be handed a context that is already done, so database/sql would return
// the deadline before the statement was sent and the name would stay taken. That is the one shape
// nothing else frees the name on, which is what makes a budget each worth its two lines.
const (
	rowTimeout     = 5 * time.Second
	cleanupTimeout = 30 * time.Second
)

// renewDivisor sets the heartbeat's interval as a fraction of the lease TTL, and with it how many
// consecutive failed renewals span a whole lease.
const renewDivisor = 4

// slugAttempts is how many generated names Create tries before giving up. Each collision means the
// generator hit one of the few thousand live slugs, so five failures in a row is a signal, not noise.
const slugAttempts = 5

// Service orchestrates spec section 9.1. Fields are set once, then Init is called.
type Service struct {
	Store           store.Store
	Blob            blob.Store
	Uploader        *Uploader
	Limits          Limits
	MaxZipBytes     int64
	MaxConcurrent   int
	LeaseTTL        time.Duration
	RunTimeout      time.Duration
	Retention       retention.Rules
	Slugs           *slug.Checker
	MaxSitesPerUser int
	SpoolDir        string
	Now             func() time.Time
	Log             *slog.Logger
	Metrics         *obs.Metrics
	OnChange        func(slug string)

	// sem and wg are the run lifecycle. Both are only ever entered through admit, under mu, which is
	// what lets Shutdown close admission and then wait without racing a registration.
	sem chan struct{}
	wg  sync.WaitGroup

	mu        sync.Mutex
	cancels   map[string]context.CancelFunc // running deploys by id, so Shutdown can end them
	draining  bool                          // set by Shutdown before it waits; no further run is admitted
	cancelled bool                          // set by Shutdown once its budget is spent; a run that registers afterwards is cancelled at once
}

// Init allocates the concurrency semaphore and fills defaults.
func (s *Service) Init() {
	if s.MaxConcurrent <= 0 {
		s.MaxConcurrent = 1
	}
	s.sem = make(chan struct{}, s.MaxConcurrent)
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.RunTimeout == 0 {
		s.RunTimeout = defaultRunTimeout
	}
	if s.LeaseTTL <= 0 {
		s.LeaseTTL = defaultLeaseTTL
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
}

type Request struct {
	Principal     auth.Principal
	Slug          string
	Retention     string
	Visibility    string // empty means public
	Draft         bool   // publish=false on the wire: finish as ready, do not go live
	Body          io.Reader
	ContentLength int64
	Source        string
}

type Result struct {
	Site   *store.Site
	Deploy *store.Deploy
}

// Wait blocks until every admitted deploy is over: the background runs, and any request that has
// been admitted but has not launched its run yet.
func (s *Service) Wait() { s.wg.Wait() }

// track registers a run's cancel. A run admitted before the drain began can still reach this after
// Shutdown has swept the map, because admit registers the run and the goroutine that registers its
// cancel starts a moment later, so it is cancelled here rather than left to upload into a process
// that is leaving.
func (s *Service) track(id string, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelled {
		cancel()
		return
	}
	if s.cancels == nil {
		s.cancels = map[string]context.CancelFunc{}
	}
	s.cancels[id] = cancel
}

func (s *Service) untrack(id string) {
	s.mu.Lock()
	delete(s.cancels, id)
	s.mu.Unlock()
}

// Shutdown closes admission, waits for the background runs until ctx is done, then cancels the ones
// still running. A cancelled run's Upload returns a context error, which run records through fail:
// the row says the server was shutting down, the objects are removed and a first deploy frees its
// slug, so nothing is left for the janitor to guess about. It returns once every run has finished
// either way.
//
// What it waits on is admission, which a Create or Redeploy takes before it reads a body, so a
// request still spooling one holds it too. Cancelling that is not this method's to do: the request
// belongs to a handler, and only the listener that owns the handler can end it. The caller drains its
// listeners alongside this and joins the handlers before it joins this, which is what bounds the
// wait; ctx bounds only the runs.
func (s *Service) Shutdown(ctx context.Context) {
	// Admission closes first, under the mutex that also guards the WaitGroup's Add. sync.WaitGroup
	// forbids an Add that takes the counter off zero while a Wait is in progress, and this Wait runs
	// while the listeners are still draining, so an upload request can still reach Create. Refusing
	// it here is what makes that misuse unreachable by construction rather than unlikely by timing:
	// once draining is set no Add can follow, so the Wait below has nothing left to race.
	s.mu.Lock()
	s.draining = true
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		// Every admitted run has finished and no further one can be admitted, so there is nothing
		// left to cancel.
		return
	case <-ctx.Done():
	}
	s.mu.Lock()
	s.cancelled = true
	for _, cancel := range s.cancels {
		cancel()
	}
	s.mu.Unlock()
	<-done
}

// admit reserves one of this replica's concurrent deploy slots and registers the run with the
// WaitGroup, both under the lifecycle mutex, so that a caller which reaches launch is already
// accounted for in what Shutdown waits on. A replica that has begun draining admits nothing: see
// Shutdown for why the refusal, rather than another wait, is what keeps the WaitGroup honest.
func (s *Service) admit() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draining {
		return ErrDraining
	}
	select {
	case s.sem <- struct{}{}:
	default:
		return ErrBusy
	}
	s.wg.Add(1)
	return nil
}

// release returns what admit reserved, either because the request never reached launch or because
// the run it started is over. The WaitGroup drops last, so a deploy that still holds a slot is
// always still counted in what Shutdown waits on.
func (s *Service) release() {
	<-s.sem
	s.wg.Done()
}

// spool copies the body to a temp file under MaxZipBytes, checks its central directory against the
// record ceiling MaxFiles implies, and only then opens it as a zip. The order is the point:
// zip.NewReader materialises a *zip.File for every directory record before any of Inspect's limits
// can apply, so without the pre-check the byte cap on the body would be the only thing standing
// between a crafted upload and hundreds of megabytes of heap. MaxFiles itself is still Inspect's to
// enforce, on the entries that survive its filtering.
func (s *Service) spool(req Request) (*os.File, *zip.Reader, error) {
	if req.ContentLength > s.MaxZipBytes {
		return nil, nil, ErrTooLarge
	}
	f, err := os.CreateTemp(s.SpoolDir, "zip-*")
	if err != nil {
		return nil, nil, err
	}
	n, err := io.Copy(f, io.LimitReader(req.Body, s.MaxZipBytes+1))
	if err != nil {
		discard(f)
		return nil, nil, fmt.Errorf("deploy: read body: %w", err)
	}
	if n > s.MaxZipBytes {
		discard(f)
		return nil, nil, ErrTooLarge
	}
	if err := checkDirectoryCount(f, n, s.Limits.MaxFiles); err != nil {
		discard(f)
		return nil, nil, err
	}
	zr, err := zip.NewReader(f, n)
	if err != nil {
		discard(f)
		return nil, nil, invalid("body is not a valid zip archive")
	}
	return f, zr, nil
}

// discard closes and removes a spool file whose deploy never started.
func discard(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}

// prepare is the part of Create and Redeploy that turns a request body into an inspected archive.
func (s *Service) prepare(req Request) (*os.File, *zip.Reader, *Inspection, error) {
	f, zr, err := s.spool(req)
	if err != nil {
		return nil, nil, nil, err
	}
	insp, err := Inspect(zr, s.Limits)
	if err != nil {
		discard(f)
		return nil, nil, nil, err
	}
	return f, zr, insp, nil
}

// Create validates, spools, inspects and records a new site plus its pending deploy, then runs the
// upload in the background. Errors before the return leave no rows behind.
func (s *Service) Create(ctx context.Context, req Request) (*Result, error) {
	if err := s.admit(); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			s.release()
		}
	}()
	policy, err := s.Retention.Parse(req.Retention)
	if err != nil {
		return nil, err
	}
	visibility := req.Visibility
	if visibility == "" {
		visibility = store.VisibilityPublic
	}
	if !store.ValidVisibility(visibility) {
		return nil, ErrInvalidVisibility
	}
	name := req.Slug
	if name != "" {
		if err := s.Slugs.Check(name); err != nil {
			return nil, err
		}
		if _, err := s.Store.Sites().GetBySlug(ctx, name); err == nil {
			return nil, ErrSlugTaken
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	if err := s.checkSiteLimit(ctx, s.Store, req.Principal, false); err != nil {
		return nil, err
	}
	f, zr, insp, err := s.prepare(req)
	if err != nil {
		return nil, err
	}

	now := s.Now()
	site := &store.Site{ID: ulid.Make().String(), OwnerID: req.Principal.UserID, Visibility: visibility, RetentionDays: policy.Days,
		ExpiresAt: policy.ExpiresAt(now), CreatedAt: now, UpdatedAt: now}
	lease := now.Add(s.LeaseTTL)
	dep := &store.Deploy{ID: ulid.Make().String(), SiteID: site.ID, Status: store.DeployPending, Source: req.Source,
		CreatedBy: req.Principal.UserID, CreatedAt: now, LeaseUntil: &lease}

	err = s.Store.Tx(ctx, func(tx store.Store) error {
		// The pre-flight check above is a courtesy that rejects without reading the body. This one is
		// the rule, and what makes it one is the owner lock it takes rather than the transaction it
		// runs in: a plain COUNT under READ COMMITTED cannot see another request's uncommitted
		// insert, so counting and inserting in one transaction let two concurrent requests both see
		// room for the last site and both commit. store.SiteRepo.LockOwner says the rest.
		if err := s.checkSiteLimit(ctx, tx, req.Principal, true); err != nil {
			return err
		}
		created := false
		for attempt := 0; attempt < slugAttempts; attempt++ {
			site.Slug = name
			if site.Slug == "" {
				site.Slug = slug.Generate(rand.Reader)
			}
			// The insert runs inside a savepoint, because on Postgres a failed statement aborts the
			// transaction around it: without a boundary to roll back to, every attempt after the
			// first fails with "current transaction is aborted" rather than taking the free name it
			// just generated, and the whole retry is dead code on that driver. That is a plain
			// functional bug rather than a race, and it was invisible because the only driver any
			// suite exercised was the one where a failed statement leaves the transaction usable.
			err := tx.Savepoint(ctx, func(sp store.Store) error { return sp.Sites().Create(ctx, site) })
			if err == nil {
				created = true
				break
			}
			if !errors.Is(err, store.ErrConflict) {
				return err
			}
			if name != "" {
				return ErrSlugTaken
			}
		}
		if !created {
			return fmt.Errorf("deploy: no free generated slug after %d attempts", slugAttempts)
		}
		if err := tx.Deploys().Create(ctx, dep); err != nil {
			if errors.Is(err, store.ErrConflict) {
				return ErrPending
			}
			return err
		}
		return nil
	})
	if err != nil {
		discard(f)
		return nil, err
	}
	ok = true
	s.launch(*site, *dep, f, zr, insp, true, req.Draft)
	return &Result{Site: site, Deploy: dep}, nil
}

// Redeploy records a pending deploy for an existing site and runs it in the background.
func (s *Service) Redeploy(ctx context.Context, site *store.Site, req Request) (*Result, error) {
	if !access.CanManage(req.Principal, site) {
		return nil, ErrForbidden
	}
	if err := s.admit(); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			s.release()
		}
	}()
	// The caller's copy of the site says nothing about a delete that landed after it read the row, and
	// callers do hold old copies: the site host resolves through a five second slug cache. So the row
	// is re-read rather than trusted, before the body is, and a site that is gone is refused here.
	if err := s.requireLive(ctx, site.ID); err != nil {
		return nil, err
	}
	f, zr, insp, err := s.prepare(req)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	lease := now.Add(s.LeaseTTL)
	dep := &store.Deploy{ID: ulid.Make().String(), SiteID: site.ID, Status: store.DeployPending, Source: req.Source,
		CreatedBy: req.Principal.UserID, CreatedAt: now, LeaseUntil: &lease}
	if err := s.Store.Deploys().Create(ctx, dep); err != nil {
		discard(f)
		if errors.Is(err, store.ErrConflict) {
			return nil, ErrPending
		}
		return nil, err
	}
	ok = true
	s.launch(*site, *dep, f, zr, insp, false, req.Draft)
	return &Result{Site: site, Deploy: dep}, nil
}

// requireLive reads the site row and rejects a deploy for one that is gone. A soft-deleted row and a
// row the reaper has already removed are the same answer: the slug no longer names a site, and objects
// written under its prefix from here on would be left with nothing to claim them by. The reaper covers
// the other side of the same race, refusing to purge a site whose deploy is still in flight.
func (s *Service) requireLive(ctx context.Context, siteID string) error {
	cur, err := s.Store.Sites().Get(ctx, siteID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrSiteDeleted
	}
	if err != nil {
		return err
	}
	if cur.DeletedAt != nil {
		return ErrSiteDeleted
	}
	return nil
}

// checkSiteLimit refuses a request that would take an owner past MaxSitesPerUser.
//
// serialise says whether to lock the owner first, and it is the difference between the rule and a
// courtesy. Inside the transaction that also inserts the site it is set, so this owner's
// count-and-create is exclusive against another request's for the rest of that transaction. The
// pre-flight call outside the transaction passes false, both because a lock there would be released
// before the insert it is meant to cover and because the store refuses to take one outside a
// transaction at all.
func (s *Service) checkSiteLimit(ctx context.Context, st store.Store, p auth.Principal, serialise bool) error {
	if s.MaxSitesPerUser <= 0 || p.Admin {
		return nil // nothing is counted, so there is nothing to serialise either
	}
	if serialise {
		if err := st.Sites().LockOwner(ctx, p.UserID); err != nil {
			return err
		}
	}
	n, err := st.Sites().CountLiveByOwner(ctx, p.UserID)
	if err != nil {
		return err
	}
	if n >= s.MaxSitesPerUser {
		return ErrSiteLimit
	}
	return nil
}

// launch starts the background run. It is handed copies of the two rows rather than the pointers the
// caller gets back in the Result, so nothing the run writes can race a handler still rendering them.
// The run is already registered with the WaitGroup, by admit; there is no Add here, because an Add
// this late could not be told apart from one racing Shutdown's Wait.
func (s *Service) launch(site store.Site, dep store.Deploy, f *os.File, zr *zip.Reader, insp *Inspection, isNew, draft bool) {
	if s.Metrics != nil {
		s.Metrics.DeployStarted()
	}
	go func() {
		defer s.release()
		// The upload has finished reading the spooled zip by the time these run, and nothing is
		// waiting on this goroutine's outcome, so a failed removal or close has nowhere to be
		// reported. The spool directory is emptied at startup, which bounds the leak.
		defer func() { _ = os.Remove(f.Name()) }()
		defer func() { _ = f.Close() }()
		s.run(site, dep, zr, insp, isNew, draft)
	}()
}

func (s *Service) run(site store.Site, dep store.Deploy, zr *zip.Reader, insp *Inspection, isNew, draft bool) {
	start := s.Now()
	ctx, cancel := context.WithTimeout(context.Background(), s.RunTimeout)
	defer cancel()
	s.track(dep.ID, cancel)
	defer s.untrack(dep.ID)
	log := s.Log.With("site", site.Slug, "deploy", dep.ID)

	stopHeartbeat := s.heartbeat(ctx, cancel, dep.ID)
	m, err := s.Uploader.Upload(ctx, zr, insp, site.ID, dep.ID, s.Limits)
	// The lease vouches for work in progress, so it stops before the flip decides the outcome and
	// long before this function can return: no renewal outlives the goroutine doing the uploading.
	if lostLease := stopHeartbeat(); lostLease {
		// Whatever the upload reported, the reason this run is over is the lease. Reaching the flip
		// with a lapsed lease is what would let a stale write turn a live deploy back into a failed
		// one, so the outcome is decided here instead.
		err = ErrLeaseLost
	} else if err == nil {
		err = s.flip(ctx, site.ID, dep.ID, m, draft)
	}
	if err != nil && errors.Is(err, context.Canceled) {
		// Only Shutdown cancels a run's context, so a bare "context canceled" in the row would name
		// the mechanism rather than the reason. The run's own budget arrives as DeadlineExceeded and
		// is left as it is.
		err = ErrShuttingDown
	}
	status := store.DeployLive
	if draft {
		status = store.DeployReady
	}
	if err != nil {
		status = store.DeployFailed
		s.fail(context.WithoutCancel(ctx), site.ID, dep.ID, isNew, err)
		log.Warn("deploy failed", "error", err)
	} else {
		log.Info("deploy finished", "files", m.FileCount, "bytes", m.TotalBytes, "draft", draft)
	}
	if s.OnChange != nil {
		s.OnChange(site.Slug)
	}
	if s.Metrics != nil {
		s.Metrics.DeployFinished(string(status), dep.Source, s.Now().Sub(start))
	}
}

// heartbeat renews the lease every LeaseTTL/renewDivisor until the returned func is called. That func
// waits for the goroutine to be gone before it returns, so a renewal can never land after the work is
// over, and reports whether the lease was lost.
//
// A lease that cannot be renewed is a lease this replica no longer holds. Once consecutive failures
// have spanned the whole TTL the janitor is free to claim the deploy, so abandon is called and the
// run stops rather than uploading on into a race for the site pointer. Any success resets the count:
// what matters is an unbroken run of failures, not their total.
func (s *Service) heartbeat(ctx context.Context, abandon context.CancelFunc, deployID string) func() bool {
	hctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	interval := s.LeaseTTL / renewDivisor
	attempts := int(s.LeaseTTL / interval)
	lost := false
	go func() {
		defer close(done)
		t := time.NewTicker(interval)
		defer t.Stop()
		failures := 0
		for {
			select {
			case <-hctx.Done():
				return
			case <-t.C:
				err := s.Store.Deploys().RenewLease(hctx, deployID, s.Now().Add(s.LeaseTTL))
				if err == nil {
					failures = 0
					continue
				}
				if hctx.Err() != nil {
					return // the run is already over; a cancelled renewal says nothing about the lease
				}
				failures++
				s.Log.Warn("lease renewal failed", "deploy", deployID, "consecutive", failures, "error", err)
				if failures >= attempts {
					s.Log.Error("lease can no longer be renewed, abandoning the deploy", "deploy", deployID)
					lost = true
					abandon()
					return
				}
			}
		}
	}()
	// lost is written before done is closed and read after it, so the channel orders the two.
	return func() bool { cancel(); <-done; return lost }
}

// flip is spec 9.1 step 9, with one branch for a draft (design 2026-09-14 section 6.2): the deploy
// row is finished as ready and the site row is not touched at all, no pointer, no retention reset.
// The publishing branch is swap, which Publish shares.
//
// The order every writer that touches both rows keeps is set here and it is why this takes no locked
// re-read of the site at the top: the deploy row comes before the site row. This does, the janitor's
// failAbandoned does, and the reaper's whole-site purge does. Reversing it would put a flip and a
// janitor pass in a deadlock Postgres would have to break.
func (s *Service) flip(ctx context.Context, siteID, deployID string, m *Manifest, draft bool) error {
	now := s.Now()
	return s.Store.Tx(ctx, func(tx store.Store) error {
		cur, err := tx.Sites().Get(ctx, siteID)
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return errors.New("site was deleted while the deploy was running")
		}
		// The row is re-read rather than trusted from memory: a lapsed lease lets the reaper mark this
		// deploy failed and start removing its objects, and flipping a site onto that deploy would
		// point it at a prefix being emptied.
		dep, err := tx.Deploys().Get(ctx, deployID)
		if err != nil {
			return err
		}
		if dep.Status != store.DeployPending {
			return fmt.Errorf("deploy is no longer pending, its lease lapsed and it was marked %s", dep.Status)
		}
		dep.FileCount = m.FileCount
		dep.TotalBytes = m.TotalBytes
		dep.FinishedAt = &now
		dep.LeaseUntil = nil
		if draft {
			dep.Status = store.DeployReady
			// The status the re-read above returned is checked by the statement that writes, for the
			// reason the publishing branch checks it: this read takes no row lock on Postgres, so the
			// janitor can fail and purge this deploy after it, and an unconditional write would hand a
			// ready version back to a site whose objects are being emptied.
			fired, err := tx.Deploys().Transition(ctx, dep, store.DeployPending)
			if err != nil {
				return err
			}
			if !fired {
				return errors.New("deploy is no longer pending, its lease lapsed and the janitor failed it while this upload was finishing")
			}
			return nil
		}
		err = s.swap(ctx, tx, cur, dep, store.DeployPending, false, now)
		if errors.Is(err, ErrMoved) {
			// Either this deploy is no longer pending, its lease having lapsed and the janitor having
			// failed it while this flip was committing, or the deploy this was superseding stopped
			// being live under it, which is a publish that got in first. Both end the flip the same
			// way, and both are a failure this run records rather than a second live deploy.
			return errors.New("the site moved while this flip was committing: this deploy is no longer pending, or another writer published first")
		}
		return err
	})
}

// swap is the pointer swap a publishing flip and Publish share: the live deploy becomes superseded,
// target becomes live, the site points at target, and the retention window is recomputed from a
// read made after the pointer write. Every status write is conditional, from being the status the
// caller read; a write that does not fire is ErrMoved. store.SiteRepo.SetCurrentDeploy says why the
// retention read has to follow the pointer write.
//
// The long version of that last sentence, because it is the finding this shape came from. Every
// write here names its own columns, and none of them carries a value a caller read earlier. That is
// what internal/serve's pairing of a deploy read with a row read rests on. It used to be a whole-row
// write from a copy re-read inside this transaction, on the reasoning that the re-read was enough;
// it was not, because a re-read under Postgres READ COMMITTED takes no row lock, and a retention
// change committing in the gap was written back over. A user was told a pin had succeeded and the
// site expired on the schedule they had removed. So the pointer goes through SetCurrentDeploy, and
// the expiry window is recomputed from a read made after that write rather than before it: that
// statement takes the row's write lock, so a retention change either committed before it and is what
// the read below returns, or waits for this transaction and applies on top of it. Either way the
// last word is the user's.
//
// The pointer write also requires a live row, so a delete landing between the caller's check and
// this fails with store.ErrNotFound instead of resurrecting the site. It never writes null: the site
// goes from no pointer to a pointer once, and from then on only ever to another version's id.
//
// unleased says the target must carry no lease that is still live, which a publish of a kept version
// requires and a flip must not: a pending deploy holds the lease that says its upload is still its
// replica's, and its own flip writes through it. store.DeployRepo.TransitionUnleased says the rest.
func (s *Service) swap(ctx context.Context, tx store.Store, site *store.Site, target *store.Deploy, from store.DeployStatus, unleased bool, now time.Time) error {
	// Which deploy has to be superseded is read from the deploy rows rather than taken from the site
	// row the caller read, and that is the difference between one live deploy per site and two. The
	// caller's pointer is a copy: on Postgres the read that produced it took no row lock, so another
	// publish can move the site between that read and this, and superseding what the copy names would
	// leave the other publish's deploy live beside this one. Both publishes then report success and
	// the site has two live deploys, which internal/serve's pairing of a deploy read with a row read
	// has no answer for.
	//
	// The deploy rows are where that exclusion can be enforced, because live is a status at most one
	// of them holds and the write below is conditional on it. Two publishes inside each other's
	// window aim at the same live row: one write fires, the other does not and is ErrMoved, and the
	// caller looks again. It keeps the lock order every writer of both rows keeps, deploy row before
	// site row, which a locked re-read of the site here would have reversed.
	//
	// It excludes while a site has a live deploy, which is from its first publication onwards and for
	// good, since the pointer never goes back to null. Before that there is no live row to exclude
	// on, and the pointer write below is what excludes there instead.
	deps, err := tx.Deploys().ListBySite(ctx, site.ID)
	if err != nil {
		return err
	}
	// expectPrev is what the pointer write below is conditional on, and it comes from this list
	// rather than from the site row the caller read. The two can disagree, because the site read is
	// the older of the two and took no row lock: a publish committing between them leaves the
	// caller's copy naming a deploy that is superseded now, while this list names the one that is
	// live. Expecting the copy would refuse the write on exactly the interleaving the loop below has
	// just recovered from, and for a flip that is not a retry but a failed upload, because a flip
	// that returns an error has its deploy marked failed and its objects deleted. Somebody else
	// publishing a moment earlier must not fail a user's upload. So the expectation is the live row
	// this list found, which is the row the pointer names, and nil when it found none.
	var expectPrev *string
	for i := range deps {
		prev := &deps[i]
		if prev.Status != store.DeployLive || prev.ID == target.ID {
			continue
		}
		if expectPrev == nil {
			// One live row is the invariant, so the first is the only one. A second would mean the
			// invariant had already been broken, and superseding it is still the right move.
			expectPrev = &prev.ID
		}
		prev.Status = store.DeploySuperseded
		prev.SupersededAt = &now
		fired, err := tx.Deploys().Transition(ctx, prev, store.DeployLive)
		if err != nil {
			return err
		}
		if !fired {
			return ErrMoved
		}
	}
	target.Status = store.DeployLive
	// A version that is live again is not dated as superseded: a later supersession dates from
	// that event, which is what the reaper's cutoff reads.
	target.SupersededAt = nil
	// The lease condition is the reaper's claim excluded by the statement rather than by the read
	// Publish made before it: the claim leases a row and leaves its status alone, so the status
	// condition cannot see it and a claim committing after that read would otherwise take this write
	// with it and point a site at a prefix already being emptied.
	target.LeaseUntil = nil
	var fired bool
	if unleased {
		fired, err = tx.Deploys().TransitionUnleased(ctx, target, from, now)
	} else {
		fired, err = tx.Deploys().Transition(ctx, target, from)
	}
	if err != nil {
		return err
	}
	if !fired {
		return ErrMoved
	}
	// The pointer is the site's half of the one live deploy rule, and the half the deploy rows cannot
	// supply: a site that has never published has no live row for the loop above to exclude on, so
	// two swaps racing there, two publishes or a publish and the site's own first flip, meet nothing
	// until this statement. The expectation is nil for both of them, and a nil matches only a row
	// that still points nowhere, so exactly one fires. store.SiteRepo.SetCurrentDeploy says how it
	// is compared.
	fired, err = tx.Sites().SetCurrentDeploy(ctx, site.ID, target.ID, expectPrev, now)
	if err != nil {
		return err
	}
	if !fired {
		return ErrMoved
	}
	published, err := tx.Sites().Get(ctx, site.ID)
	if err != nil {
		return err
	}
	return tx.Sites().SetRetention(ctx, site.ID, published.RetentionDays,
		retention.FromDays(published.RetentionDays).ExpiresAt(now), now)
}

// Publish makes a kept version the live one (design 2026-09-14 section 6.3). A pending deploy
// refuses it, as it refuses a delete: the flip that is coming would supersede whatever this made
// live a moment later, and the conditional writes in swap are the backstop for the race this check
// cannot see. The site row is re-read inside the transaction rather than trusted from the caller.
func (s *Service) Publish(ctx context.Context, site *store.Site, deployID string) error {
	now := s.Now()
	err := s.Store.Tx(ctx, func(tx store.Store) error {
		cur, err := tx.Sites().Get(ctx, site.ID)
		if err != nil {
			return err
		}
		if cur.DeletedAt != nil {
			return ErrSiteDeleted
		}
		deps, err := tx.Deploys().ListBySite(ctx, site.ID)
		if err != nil {
			return err
		}
		var target *store.Deploy
		for i := range deps {
			if deps[i].Status == store.DeployPending {
				return ErrPending
			}
			if deps[i].ID == deployID {
				target = &deps[i]
			}
		}
		switch {
		case target == nil:
			return store.ErrNotFound
		case target.PurgedAt != nil:
			return ErrVersionGone
		// A lease on a version that is not pending is the reaper holding it for purging, and by the
		// time purged_at is written its objects are already gone. So the claim is what this refuses
		// on rather than the stamp that follows it, and the answer is the same one a purged version
		// gets: the files are going or gone, and nothing can publish them. The statement in swap
		// carries the same condition, because a claim can commit after this read. A lease is held
		// through its own instant and lapses strictly after it, which is the comparison both of the
		// store's claims make.
		case target.LeaseUntil != nil && !target.LeaseUntil.Before(now):
			return ErrVersionGone
		case cur.CurrentDeployID != nil && *cur.CurrentDeployID == target.ID:
			return ErrAlreadyLive
		case target.Status != store.DeployReady && target.Status != store.DeploySuperseded:
			return ErrNotAVersion
		}
		return s.swap(ctx, tx, cur, target, target.Status, true, now)
	})
	if err != nil {
		return err
	}
	if s.OnChange != nil {
		s.OnChange(site.Slug)
	}
	return nil
}

// fail is spec section 9.1 step 10. The row goes first, on its own budget: it carries the real cause,
// it is what the browser is polling, and the failure it records is most often the blob store
// misbehaving, so a cleanup sharing its deadline is exactly how the cause gets lost. Every write
// here has a budget of its own for that same reason, the slug write included; rowTimeout says why.
// The order orphans nothing: a failed row with purged_at null is what the janitor's purge pass
// claims, so an interrupted cleanup becomes its work rather than a leak.
func (s *Service) fail(parent context.Context, siteID, deployID string, isNew bool, cause error) {
	now := s.Now()
	ctx, cancel := context.WithTimeout(parent, rowTimeout)
	fresh, err := s.Store.Deploys().Get(ctx, deployID)
	if err != nil {
		cancel()
		// The row is the only thing that says this replica still owns the deploy, and the one shape
		// that puts a live deploy on this path is a commit whose acknowledgement was lost. Without the
		// row, deleting is a guess, and guessing wrong empties the prefix a site is serving. Nothing
		// is touched instead: the row keeps its lease, the janitor claims it once that lapses, and its
		// purge pass removes the objects this did not.
		s.Log.Error("could not load deploy to record its failure, leaving it to the janitor", "deploy", deployID, "error", err)
		return
	}
	// published and uncertain are the two reasons this run may not clean up, and they are separate
	// because they are different facts. published is something the row established: somebody's content
	// is behind this prefix. uncertain is the absence of any fact at all, and the cleanup below has to
	// stop for it just as hard, because the branch it guards is the destructive one and an unknown
	// outcome must never take a destructive branch. That is the rule this whole cluster of findings is
	// about, and it holds per arm rather than per function. The arm it governs is the object delete at
	// the bottom. The slug arm below is not one it governs, and the comment there names the two
	// statements that decide that one instead.
	published := false
	uncertain := false
	switch fresh.Status {
	case store.DeployLive:
		// The flip committed and then reported an error, so this deploy is what the site serves.
		// Neither its row nor the objects behind it are ours to remove.
		published = true
		s.Log.Warn("deploy reported a failure after it went live, leaving it alone", "deploy", deployID, "error", cause)
	case store.DeploySuperseded:
		// The same lost acknowledgement, one deploy later: this one's flip committed, and a redeploy
		// published on top of it before this handler read the row. Superseded is a publication and
		// not a failure, so the row is left alone for the same reason live is, and the site is left
		// alone for a stronger one: a first deploy that reaches here having been superseded means
		// somebody's later deploy is what the site serves, and the cleanup below would delete it.
		published = true
		s.Log.Warn("deploy reported a failure after it had been superseded by a later one, leaving it alone",
			"deploy", deployID, "error", cause)
	case store.DeployReady:
		// The same lost acknowledgement on a draft: the flip committed, finished the row as ready and
		// then reported an error. Ready is a success and not a failure, so the row is left alone for
		// the reason live is, and the objects for a stronger one: they are the whole of what a kept
		// version is, and a Publish of this id later is what serves them. Deleting them would leave a
		// ready row promising a version with no files behind it.
		//
		// published is set for the site as well, and that is deliberate rather than an accident of
		// sharing a flag: a site holding a draft is not one this run may free, which is the same rule
		// store.SiteRepo.SoftDeleteUnpublished states in its own condition.
		published = true
		s.Log.Warn("deploy reported a failure after it had finished as a draft, leaving it alone",
			"deploy", deployID, "error", cause)
	case store.DeployFailed:
		// The janitor claimed the lapsed lease and failed the deploy first. Its row already carries a
		// cause, and once its purge pass has run a purged_at as well. Writing over them would replace
		// the explanation with this run's and hand a purged deploy back to the purge pass.
		//
		// The objects are still this run's to remove, and the row is what says so rather than this
		// handler guessing: failed is a status nothing turns back, and a deploy cannot have been live
		// before it, because every write of failed is conditional on pending now. So a row that says
		// failed has never been what a site serves.
		s.Log.Warn("deploy was already marked failed, leaving the row as it stands", "deploy", deployID, "error", cause)
	default:
		fresh.Status = store.DeployFailed
		fresh.Error = cause.Error()
		fresh.FinishedAt = &now
		fresh.LeaseUntil = nil
		// The read above is outside any transaction, so the row can move between it and this write
		// on either driver. The status it returned is therefore checked by the statement that
		// writes, and a write that does not fire is the same lost acknowledgement one step later:
		// the row is read again and the decision below is made from what it says now.
		fired, err := s.Store.Deploys().Transition(ctx, fresh, store.DeployPending)
		switch {
		case err != nil:
			// An error is not a write that did not fire. A write that did not fire has an outcome, and
			// the re-read below is how it is read; an error has none, because the statement may have
			// committed and lost its response. And the trouble that broke it is the same trouble that
			// can have timed out this run's flip while the server committed it anyway, so the row this
			// handler read as pending may say live now and the site may already point at it. Deleting
			// the objects on that would empty the prefix a site is serving, which is the loss the rule
			// above exists for, so they are left alone and the janitor recovers them, which is what the
			// janitor is for and which is safe now that its own write is conditional on the status it
			// read.
			//
			// Three states reach this arm and the janitor does not recover them the same way, which is
			// why the objects are all it is left. Still pending, the write having truly not landed: its
			// lease lapses, ClaimLapsedPending claims it and failAbandoned fails it, and the purge pass
			// removes the objects. Live, this run's flip having committed with its response lost: there
			// is nothing to recover and nothing here may touch it. Failed with the response lost, which
			// is the state that makes an outcome unknown in the first place and the one this comment
			// used to omit: ClaimLapsedPending selects on status = 'pending', so it never claims this
			// row, failAbandoned and the one SoftDeleteUnpublished it holds are therefore never reached
			// for it, and the purge pass claims it instead as an unpurged failed deploy and removes the
			// objects without touching the site.
			//
			// So on that third state the slug is this handler's to free or nobody's: expires_at is null
			// under a pinned policy and ClaimExpired selects on it, which leaves the user deleting the
			// site by hand. That is why the write below is not gated on this arm, and the two statements
			// quoted there are why gating it was never what kept the site safe.
			uncertain = true
			s.Log.Error("could not record failed deploy, and an unknown outcome cleans up nothing: leaving the deploy to the janitor",
				"deploy", deployID, "error", err)
		case !fired:
			published = s.publishedSince(ctx, deployID, cause)
		}
	}
	cancel()
	if isNew && !published {
		// A site whose first deploy never landed has nothing to serve, so it frees its slug at once
		// rather than waiting for its retention window.
		//
		// It runs on a budget of its own, and for the same reason the object delete below does rather
		// than as a formality. The deploy row's context above has just been spent by the transition,
		// and the case that spends all of it is a store that stopped answering, which is exactly the
		// lost-response shape the uncertain arm is for. Sharing that context would hand this write a
		// context that is already done, so it would report the deadline without reaching the database
		// and free nothing on its most likely trigger, which is how a recovery comes to read as
		// working forever.
		//
		// Whether it published is the statement's own condition and not this handler's to decide,
		// even with the switch above: the two are separate writes, so a redeploy can publish between
		// them, and the status this run read says nothing about a deploy that is not this one. A
		// false answer is a site that has published, which is a site nobody here may delete.
		//
		// An uncertain outcome reaches this too, and the two statements are what make that safe, so
		// read them rather than the order they run in. The flip's pointer write is SET
		// current_deploy_id WHERE id = ? AND deleted_at IS NULL; this one is SET deleted_at WHERE
		// id = ? AND deleted_at IS NULL AND current_deploy_id IS NULL. Each requires exactly what the
		// other has just written away, so they are mutually exclusive whichever lands first. This one
		// first: the flip's pointer write matches no row, which is store.ErrNotFound, and its whole
		// transaction rolls back, the deploy's live transition with it, so there is no publication to
		// have deleted under. The flip first: current_deploy_id is set, this matches no row and
		// reports false. Overlapping is those same two outcomes and not a third, because on Postgres
		// the flip holds the site row's write lock from its pointer write through its commit, so this
		// statement waits and then evaluates its condition against the row the flip left; on SQLite a
		// write transaction is exclusive, so the two never overlap at all. There is no interleaving on
		// either driver that ends with a soft-deleted site pointing at a live deploy.
		slugCtx, slugCancel := context.WithTimeout(parent, rowTimeout)
		freed, err := s.Store.Sites().SoftDeleteUnpublished(slugCtx, siteID, store.ReasonFailedFirstDeploy, now)
		slugCancel()
		if err != nil {
			s.Log.Error("could not soft-delete site after failed first deploy", "site", siteID, "error", err)
		} else if !freed {
			s.Log.Warn("site was published or already gone by the time its first deploy failed, leaving it alone",
				"site", siteID, "deploy", deployID)
		}
	}
	if published || uncertain {
		return
	}
	// Three paths reach here, and each of them has established that this deploy is not a publication
	// rather than assumed it: the switch read failed from the row, the conditional write fired from
	// pending, or the re-read after a write that did not fire returned failed. None of them can be
	// overtaken afterwards either. Failed is terminal, and both writes that can take this row out of
	// pending are conditional on status = 'pending' in the statement, so at most one of them fires
	// whatever the order. For this run's own flip the order is fixed as well, and it is the reverse of
	// what this comment used to claim: run calls fail only once flip has returned, so any statement
	// the flip made executed first, and on an upload error or a lost lease it made none. Either way a
	// write that fired here is one that fired after the flip's did not.
	// A flip that meets failed at its own conditional write and refuses is the janitor-claimed case,
	// which reaper.failAbandoned documents: the janitor writes failed while another replica is still
	// uploading, and that run's flip is the one that finds it.
	octx, ocancel := context.WithTimeout(parent, cleanupTimeout)
	defer ocancel()
	if err := DeleteDeployObjects(octx, s.Blob, siteID, deployID); err != nil {
		s.Log.Warn("cleanup after failed deploy incomplete, janitor will retry", "deploy", deployID, "error", err)
	}
}

// publishedSince reads a deploy row whose status moved while its failure was being recorded, and
// reports whether what it moved to is a finished deploy rather than a failure this run may clean up
// after. Ready counts with live and superseded: a draft's objects are the whole of what a kept
// version is, and a Publish of it later is what serves them.
//
// A read that cannot be made answers yes, which is the same rule the caller's uncertain arm follows
// and the conservative direction for the same reason: the row is the only thing that says whose the
// objects are, so without it the answer is unknown, and an unknown outcome does not take the
// destructive branch. Guessing wrong empties the prefix a site is serving, while answering this way
// leaves the janitor a deploy it can claim once the lease lapses.
func (s *Service) publishedSince(ctx context.Context, deployID string, cause error) bool {
	again, err := s.Store.Deploys().Get(ctx, deployID)
	if err != nil {
		s.Log.Error("could not re-read a deploy whose status moved while its failure was recorded, leaving it to the janitor",
			"deploy", deployID, "error", err)
		return true
	}
	if again.Status == store.DeployLive || again.Status == store.DeploySuperseded || again.Status == store.DeployReady {
		s.Log.Warn("deploy finished while its failure was being recorded, leaving it alone",
			"deploy", deployID, "status", again.Status, "error", cause)
		return true
	}
	// Anything else is a status this run may act on: failed is the janitor having got there first,
	// which its own case above already leaves alone, and pending back again is not reachable.
	return false
}
