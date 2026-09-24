// Package store defines the metadata repository interface (spec section 8).
package store

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrNotFound is returned when a row does not exist or is soft-deleted where that matters.
	ErrNotFound = errors.New("store: not found")
	// ErrConflict is returned on unique-constraint violations: live slug taken, pending deploy exists, duplicate email.
	ErrConflict = errors.New("store: conflict")
	// ErrInvalidCursor is returned when ListOptions.Cursor is not a cursor this store issued.
	// It is caller error, not a server fault: the API layer maps it to 400, so a client sending
	// a garbage cursor= never produces a 500.
	ErrInvalidCursor = errors.New("store: invalid cursor")
	// ErrWholeRowOutsideTx is returned by a whole-row write called outside a transaction. It is a
	// programming error rather than a state a request can reach, and it is a distinct error so that
	// it cannot be mistaken for ErrNotFound and answered as a missing row: the caller has to move to
	// a field-scoped write or into a transaction that re-read the row.
	//
	// SiteRepo.Update is the only method that returns it, and SiteRepo says why.
	ErrWholeRowOutsideTx = errors.New("store: whole-row write outside a transaction")
	// ErrOutsideTx is returned by an operation that means nothing outside a transaction:
	// SiteRepo.LockOwner, whose exclusion lasts exactly as long as the transaction that took it, and
	// Store.Savepoint, which is a rollback boundary inside one. Like ErrWholeRowOutsideTx it is a
	// programming error rather than a state a request can reach, and it is a separate error because
	// the misuse is a different one: this is a caller that asked for exclusion or for a boundary and
	// would otherwise have silently received neither.
	ErrOutsideTx = errors.New("store: operation requires a transaction")
)

type User struct {
	ID      string
	Email   string
	Name    string
	Picture string
	// Bio, AvatarHash and AvatarType are the member's own profile, written through SetProfile and
	// SetAvatar and never by a login. AvatarHash is the hex SHA-256 of the object at
	// users/<id>/avatar and doubles as its cache key; nil means no upload, and Picture stands in.
	Bio         string
	AvatarHash  *string
	AvatarType  string
	IsAdmin     bool
	DisabledAt  *time.Time
	CreatedAt   time.Time
	LastLoginAt time.Time
}

type Identity struct {
	Subject     string // issuer|sub, or "none|local"
	UserID      string
	CreatedAt   time.Time
	LastLoginAt time.Time
}

const (
	ReasonDeleted           = "deleted"
	ReasonExpired           = "expired"
	ReasonFailedFirstDeploy = "failed_first_deploy"
)

// Visibility values (design 2026-09-14 section 5.1). Public is readable by every member, restricted
// by the owner, admins and the grantees in site_grants, private by the owner and admins alone.
const (
	VisibilityPublic     = "public"
	VisibilityPrivate    = "private"
	VisibilityRestricted = "restricted"
)

// ValidVisibility reports whether v is one of the three values a site row may hold.
func ValidVisibility(v string) bool {
	return v == VisibilityPublic || v == VisibilityPrivate || v == VisibilityRestricted
}

type Site struct {
	ID              string
	Slug            string
	OwnerID         string
	Visibility      string
	CurrentDeployID *string
	RetentionDays   *int // nil means pinned
	ExpiresAt       *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DeletedAt       *time.Time
	DeletedReason   string
	LeaseUntil      *time.Time
}

type DeployStatus string

const (
	DeployPending    DeployStatus = "pending"
	DeployLive       DeployStatus = "live"
	DeployReady      DeployStatus = "ready" // finished and never live: a draft, publishable like a superseded one
	DeploySuperseded DeployStatus = "superseded"
	DeployFailed     DeployStatus = "failed"
)

type Deploy struct {
	ID           string
	SiteID       string
	Status       DeployStatus
	FileCount    int
	TotalBytes   int64
	Source       string // web, api; v1 adds mcp
	CreatedBy    string
	Error        string
	CreatedAt    time.Time
	FinishedAt   *time.Time
	SupersededAt *time.Time
	PurgedAt     *time.Time
	LeaseUntil   *time.Time
	// Version is this deploy's number within its site, counting from 1. Assigned by the driver when
	// the row is inserted, never reused, and never renumbered: a failed deploy keeps its number, so
	// the sequence has gaps where deploys failed. It is what a preview address names.
	Version int
}

// ListOptions paginate and filter list calls. Cursor is opaque; an empty cursor starts at the newest row.
type ListOptions struct {
	Limit  int
	Cursor string
	Query  string // case-insensitive substring match on slug
	// VisibleTo, when set, restricts the rows to those that user may see: public, their own, or
	// restricted with a resolved grant for them (design 2026-09-14 section 5.1). Admin callers leave
	// it empty. It is applied in SQL so a page is a page of visible rows and not a page with holes.
	VisibleTo string
}

// Page is one page of results. NextCursor is empty on the last page.
type Page[T any] struct {
	Items      []T
	NextCursor string
}

// UserRepo stores one row per person. An email address identifies a user, and it does so
// case-insensitively: every write puts the address through CanonicalEmail and every lookup does the
// same to its argument, so two addresses differing only in case or in surrounding space cannot both
// exist and GetByEmail finds a row through any variant. A row therefore holds the canonical form
// rather than the form the caller passed, and a read returns that: the caller does not choose the
// stored form, and it cannot create a second account for an address that is already taken.
//
// The canonicalisation is in Go, not in SQL, because the two drivers' lower() disagree for a
// non-ASCII local part; CanonicalEmail says why. The unique index on lower(email) in each driver is
// now the belt to that braces: it no longer carries the guarantee on its own, and it still stops a
// duplicate that something outside these methods inserts.
//
// There is deliberately no whole-row write. Four writers touch a user row concurrently: a login owns
// the provider's profile columns, an admin owns disabled_at, and the member owns bio through
// SetProfile and the two avatar columns through SetAvatar. Each reads the row before it writes, and
// under Postgres READ COMMITTED that read takes no row lock, so a whole-row write would carry
// another writer's stale value back to the database and silently revert its commit. The four methods
// below hold four disjoint column sets, which is what makes the interleaving harmless: a sign-in
// cannot erase a bio or an avatar, and an edit cannot revert a rename from the provider.
type UserRepo interface {
	// Create stores CanonicalEmail(u.Email) rather than u.Email, and leaves u alone. ErrConflict when
	// the canonical address is taken or the id exists.
	Create(ctx context.Context, u *User) error
	Get(ctx context.Context, id string) (*User, error)
	// GetByEmail canonicalises its argument, so it matches through any case or spacing variant.
	// ErrNotFound when no row holds the address.
	GetByEmail(ctx context.Context, email string) (*User, error)
	// UpdateProfile writes email, name, picture, is_admin and last_login_at by id, and nothing else.
	// It stores CanonicalEmail(u.Email), as Create does, and leaves u alone.
	// It leaves disabled_at to SetDisabled, so a login holding a user read before a concurrent
	// disable cannot re-enable the account. ErrConflict when email is taken, ErrNotFound when the
	// row is missing.
	UpdateProfile(ctx context.Context, u *User) error
	// SetDisabled writes disabled_at by id, and nothing else; a nil at re-enables the account. It
	// leaves the profile columns to UpdateProfile, so an admin holding a user read before a
	// concurrent login cannot overwrite that login's recomputed admin flag or its new email.
	// ErrNotFound when the row is missing.
	SetDisabled(ctx context.Context, id string, at *time.Time) error
	// SetProfile writes bio by id, and nothing else. The caller trims and caps it.
	// ErrNotFound when the row is missing.
	SetProfile(ctx context.Context, id, bio string) error
	// SetAvatar writes avatar_hash and avatar_type by id, and nothing else. A nil hash clears both,
	// which is what removing the picture is: the content type passed alongside a nil hash is ignored
	// rather than stored, so a careless caller cannot leave a type describing an object that is not
	// there. ErrNotFound when the row is missing.
	SetAvatar(ctx context.Context, id string, hash *string, contentType string) error
}

type IdentityRepo interface {
	Get(ctx context.Context, subject string) (*Identity, error)
	Create(ctx context.Context, id *Identity) error
	Touch(ctx context.Context, subject string, at time.Time) error
}

// SiteRepo stores one row per site. Two writers touch a live row concurrently, and what keeps their
// interleaving harmless is that they hold disjoint columns:
//
//   - The swap in internal/deploy owns current_deploy_id, and writes it through SetCurrentDeploy.
//     Two paths reach that swap, the flip at the end of an upload and the publish of a kept version,
//     and the id each writes is the version it has just made live. So the column goes from null to a
//     deploy id once and from then on to another version's id, an older one included: publishing a
//     kept version points the site back at a version that was live before. What it never does is go
//     back to null, and a site has at most one pending deploy at a time, which is what serialises
//     one flip against the next.
//   - The retention change in internal/api owns retention_days and expires_at, and writes them
//     through SetRetention. The deploy pointer is not on that path at all.
//
// internal/serve rests on the first of those. It reads a site's newest deploy and then the site's
// row, so a row that says nothing is serving is known to have said so when the deploy was read, and
// the two observations describe one moment. What holds that up is this interface rather than the
// deploy path's own care, which is why every writer of a live row below is field-scoped and why the
// whole-row Update refuses to run outside a transaction.
//
// The lifecycle columns (deleted_at, deleted_reason, lease_until) belong to SoftDelete,
// SoftDeleteUnpublished, ClaimExpired and ClaimForPurge; nothing else writes them.
type SiteRepo interface {
	Create(ctx context.Context, s *Site) error // ErrConflict when the slug has a live row
	Get(ctx context.Context, id string) (*Site, error)
	GetBySlug(ctx context.Context, slug string) (*Site, error) // live rows only
	// GetBySlugIncludingDeleted returns the live row for a slug when there is one, and otherwise the
	// most recently soft-deleted row that holds it. ErrNotFound when no row of either kind does.
	//
	// It exists for the site host, which has to be able to tell a visitor that a site was deleted
	// rather than that it never existed (spec 5.2). GetBySlug cannot serve that page, because its
	// live-rows-only contract makes a deleted row indistinguishable from an unknown name, and that
	// contract is what the control plane depends on: an invisible deleted row is what frees the slug
	// for a new site, which the delete dialog promises. So this is a second lookup rather than a
	// change to that one, and the two are read by different callers.
	//
	// The live row wins, so a slug someone has since reused shows the new site and never the deletion
	// it replaced; a slug can hold only one live row, which each driver's partial unique index
	// enforces, so that rule always names a single answer. Among deleted rows the newest deletion
	// wins, because that is the one a visitor followed a link to.
	//
	// The deleted row is not permanent: the reaper purges it once the grace period has passed, and
	// from then on this lookup answers ErrNotFound and the site host serves the generic "no site at
	// this address" page. That is correct rather than a regression, and worth knowing when reading
	// the site host's tests: the named page is what a recent deletion gets, not a forever one.
	GetBySlugIncludingDeleted(ctx context.Context, slug string) (*Site, error)
	ListByOwner(ctx context.Context, ownerID string, opts ListOptions) (Page[Site], error)
	ListAll(ctx context.Context, opts ListOptions) (Page[Site], error)
	CountLiveByOwner(ctx context.Context, ownerID string) (int, error)
	CountLive(ctx context.Context) (int, error) // sites with deleted_at null
	// LockOwner serialises one owner's count-and-create against another request's for the rest of the
	// transaction it is called in, and it is what makes CountLiveByOwner authoritative. A plain
	// COUNT under Postgres READ COMMITTED excludes nothing: one transaction's count cannot see
	// another's uncommitted insert and cannot be made to, so two concurrent requests both see room
	// for the last site and both commit. Counting and inserting in one transaction is not on its own
	// the rule the deploy service's comment used to claim it was.
	//
	// Outside a transaction it is ErrOutsideTx rather than a lock nobody holds. On SQLite it takes
	// nothing, because every transaction there begins BEGIN IMMEDIATE and a second writer is already
	// waiting at that point; the method exists so a caller does not have to know which driver it is
	// talking to.
	LockOwner(ctx context.Context, ownerID string) error
	// Update writes the mutable columns of a live row by id, all of them from s: slug, owner_id,
	// current_deploy_id, retention_days, expires_at, visibility and updated_at. It leaves the lifecycle columns
	// (deleted_at, deleted_reason, lease_until) to the methods below and returns ErrNotFound when the
	// row is missing or already soft-deleted, so a stale Site cannot resurrect it or clear its lease.
	//
	// There is no version guard: every column above is carried from s, so a caller holding a row read
	// earlier reverts whatever committed in between. That is not hypothetical. The retention change
	// did exactly this, and a deploy flipping inside its request had its pointer written back to
	// null, which left a published site answering "nothing is serving" on every replica; the redeploy
	// variant put a site back on a deploy the reaper then purged. Re-reading the row inside the
	// transaction that writes it is not enough on Postgres either, where that read takes no row lock:
	// the flip did re-read, and a retention change committing in the gap was still written back.
	//
	// So a call outside a transaction is ErrWholeRowOutsideTx rather than a lost update nobody sees,
	// and no production caller is left: the flip publishes through SetCurrentDeploy and SetRetention,
	// which name their own columns. What this is still here for is the store's own conformance suite
	// and the tests that arrange a row directly. A new caller wants a field-scoped write instead;
	// adding one is the cheaper answer than reaching for this.
	Update(ctx context.Context, s *Site) error
	// SetCurrentDeploy points a live row at the deploy that has just gone live and writes
	// updated_at, by id, and nothing else. It takes the two ids rather than a Site so that no column
	// a caller read earlier can ride along: a retention change, a slug or an owner that committed in
	// between is not on this path. ErrNotFound when the row is missing or already soft-deleted,
	// which is what fails a flip whose site was deleted while its deploy was running rather than
	// resurrecting the site.
	//
	// It is the only method that writes current_deploy_id, which is what lets internal/serve pair a
	// deploy read with a row read and treat the two as one moment.
	//
	// expectPrev is the pointer the caller read, and the statement compares the stored column against
	// it null-safely, IS NOT DISTINCT FROM on Postgres and IS on SQLite, so a nil expects a row that
	// points nowhere yet. The write fires only while the stored pointer is still that, and false is
	// not an error: it is the fact that another writer moved the site between the caller's read and
	// this, which every caller has an answer for.
	//
	// That condition is the site's half of "exactly one deploy per site may be live", and it is the
	// half nothing else can supply. The deploy rows carry the other half, because live is a status at
	// most one of them holds and every write of it is conditional; a site that has never published
	// has no live row to exclude on, so two publications racing there meet nothing until this
	// statement. Under READ COMMITTED the loser's UPDATE re-evaluates its condition against the
	// winner's committed row and matches nothing.
	//
	// Inside a transaction it does one more thing, and the flip depends on it: a statement that fires
	// takes the row's write lock, so a SetRetention that has not committed yet waits for that
	// transaction and one that has is visible to a read made after this call. That is what lets a
	// publication recompute the expiry window from the retention the row actually holds rather than
	// from a copy read before the change.
	SetCurrentDeploy(ctx context.Context, id, deployID string, expectPrev *string, at time.Time) (bool, error)
	// SetRetention writes retention_days, expires_at and updated_at of a live row by id, and nothing
	// else. A nil days is pinned retention, and a nil expiresAt goes with it. ErrNotFound when the row
	// is missing or already soft-deleted.
	//
	// It takes the two fields rather than a Site so that there is no column a caller could carry into
	// it by accident: a stale copy of the row cannot revert the deploy pointer, the slug, the owner or
	// the lifecycle columns, because none of them is on this path. It needs no transaction for the
	// same reason, which is what lets the retention change read, decide and write without holding one.
	SetRetention(ctx context.Context, id string, days *int, expiresAt *time.Time, at time.Time) error
	// SetSlug writes slug and updated_at of a live row by id, and nothing else. ErrConflict when
	// another live row holds the name, which the partial unique index decides; ErrNotFound when the
	// row is missing or already soft-deleted. Objects are keyed by site id, so a rename touches
	// nothing in the bucket, and a pending deploy's flip writes the pointer by id, so it is not
	// refused during one.
	SetSlug(ctx context.Context, id, slug string, at time.Time) error
	// SetVisibility writes visibility and updated_at of a live row by id, and nothing else. The
	// caller validates the value with ValidVisibility. ErrNotFound when the row is missing or
	// already soft-deleted.
	SetVisibility(ctx context.Context, id, visibility string, at time.Time) error
	// ExistingSlugs reports which of the given names have a live row, in one query. A name absent
	// from the map is free. It exists for the suggester, which checks a dozen candidates at once.
	ExistingSlugs(ctx context.Context, slugs []string) (map[string]bool, error)
	// SoftDelete sets deleted_at and the reason. ErrNotFound when the row is missing or already deleted.
	SoftDelete(ctx context.Context, id, reason string, at time.Time) error
	// SoftDeleteUnpublished sets deleted_at and the reason on a live row that has never published,
	// which is to say one whose current_deploy_id is null, and reports whether it fired.
	//
	// The condition is in the statement rather than in the caller because both callers are failure
	// paths that read the row first, and that read establishes nothing: it takes no row lock on
	// Postgres, and one of the two makes it outside a transaction altogether. A flip committing in
	// the gap would otherwise have a first deploy's cleanup soft-delete a site somebody has just
	// published, and the reaper's whole-site purge then empties it, which is a lost site rather than
	// a lost field.
	//
	// A site holding a ready deploy is not unpublished in the sense this frees: the condition also
	// requires that no deploy of the site is ready, evaluated in the same statement, so a later
	// upload that lapses cannot take a draft with it (design 6.2).
	//
	// False means there was nothing for a failure path to free: the site had published, or it was
	// already deleted, or the row is gone. Both callers pass ReasonFailedFirstDeploy.
	SoftDeleteUnpublished(ctx context.Context, id, reason string, at time.Time) (bool, error)
	// ClaimExpired atomically marks up to limit expired live sites as deleted with ReasonExpired and returns them.
	ClaimExpired(ctx context.Context, now time.Time, limit int) ([]Site, error)
	// ClaimForPurge atomically leases up to limit soft-deleted sites whose deleted_at is at or before
	// deletedBefore and whose lease is absent or lapsed. The cutoff is the grace period between expiry
	// and purge: other replicas hold a deleted site in their slug cache for its TTL, and purging inside
	// that window makes them answer 503 for a site that should be a 404.
	ClaimForPurge(ctx context.Context, deletedBefore, now, leaseUntil time.Time, limit int) ([]Site, error)
	HardDelete(ctx context.Context, id string) error
}

// DeployRepo stores one row per deploy. A deploy's status is the lifecycle's whole state machine and
// three writers move it: the run that owns the deploy, through the flip and through its failure
// path, and the janitor when a lease lapses. Each of them reads the row before it writes, so each of
// them needs the write to be conditional on what it read, which is what Transition is for and why
// nothing here moves a status without it.
type DeployRepo interface {
	// Create inserts the deploy and assigns d.Version, the next number within the site, writing it
	// back into d. ErrConflict when the site already has a pending deploy.
	Create(ctx context.Context, d *Deploy) error
	Get(ctx context.Context, id string) (*Deploy, error)
	// DeployByVersion reads one deploy by its site and version. ErrNotFound when that site has no
	// such version, which is also the answer for a version of some other site: the lookup is scoped
	// rather than filtered afterwards.
	DeployByVersion(ctx context.Context, siteID string, version int) (*Deploy, error)
	// Update writes the mutable columns of d by id, whatever the row holds now, and returns
	// ErrNotFound when there is no such row.
	//
	// It is not the way a status moves: Transition is, and it says why. No production caller is
	// left, and what this is still here for is the store's own conformance suite and the tests that
	// arrange a row directly.
	Update(ctx context.Context, d *Deploy) error
	// Transition writes the same columns Update does, by id, but only while the stored row still
	// holds the status from, and reports whether the write fired. The condition is evaluated by the
	// statement that writes rather than by the caller, so a row that moved after the caller read it
	// is not written back from a copy that has gone stale.
	//
	// Which is not a hypothetical. Under Postgres READ COMMITTED a re-read inside a transaction
	// takes no row lock, so the janitor could read a pending deploy, have the run that owns it commit
	// its flip, and then write failed over live; the purge pass in the same tick claims a failed
	// deploy with purged_at null and empties the prefix the live site is serving from. The mirror
	// image is just as real: a flip whose re-read saw pending could write live over a deploy the
	// janitor had already failed and purged, which points a site at objects that are gone. Both
	// directions have to be conditional, and closing one of them would leave the other open.
	//
	// False is not an error, it is the fact that the row moved, and every caller has an answer for
	// it. It also covers a row that is gone, because a deploy nobody can find is not one this caller
	// may act on either. A caller whose write carries no status change passes the status its own read
	// returned, and what the condition buys there is the same thing: a row something else has moved
	// is not written back from this copy.
	Transition(ctx context.Context, d *Deploy, from DeployStatus) (bool, error)
	// TransitionUnleased is Transition with one more condition in the same statement: the stored row
	// must hold no lease that is still live at now. It reports false when it does, exactly as
	// Transition reports false for a row whose status moved.
	//
	// A lease is held through its own instant and lapses strictly after it, which is the comparison
	// ClaimUnpurged and ClaimLapsedPending make when they decide a lease is free to take. The two
	// predicates are the same fact read from opposite sides, so they agree to the millisecond: at
	// exactly lease_until nothing may claim the row and nothing may write through it either.
	//
	// A lease on a finished row is the reaper holding it for purging, and it is the only thing that
	// says so: ClaimUnpurged leases the rows it claims and leaves their status alone, so a publish
	// that read a version as ready or superseded a moment earlier would find that status unchanged
	// and write live over a deploy whose objects are already being deleted. The status condition
	// cannot see that and the caller's own read cannot either, because the claim can commit after it.
	//
	// It is a method of its own rather than a condition on Transition because a pending deploy holds
	// a lease of its own, the one that says the upload is still its replica's, and its flip has to be
	// able to write through it. So the two conditions belong to different callers: pending goes
	// through Transition, and a publish of a kept version goes through this.
	TransitionUnleased(ctx context.Context, d *Deploy, from DeployStatus, now time.Time) (bool, error)
	RenewLease(ctx context.Context, id string, until time.Time) error
	// RenewLeaseHeld extends a lease the caller still holds and reports whether it fired. The
	// condition is in the statement: the stored row must carry a lease that is live at now, which is
	// the exact complement of what the two claims below take. A row they could claim is a row this
	// refuses, to the millisecond.
	//
	// That condition is the whole difference from RenewLease, and it is what a pass working through
	// a batch of claimed rows has to renew with. A lease that has lapsed is a row anything may take:
	// a publish of a kept version writes live through it, and another replica's claim takes it. So
	// extending it unconditionally would hand the row back to a pass that no longer owns it, and
	// that pass goes on to empty the version's object prefix. A false here says the row is not this
	// caller's any more, and the answer is to leave it where it is.
	//
	// RenewLease stays unconditional, for the deploy path's heartbeat: a pending deploy's lease is
	// renewed by the run that owns the row rather than by a pass that claimed it.
	RenewLeaseHeld(ctx context.Context, id string, now, until time.Time) (bool, error)
	ListBySite(ctx context.Context, siteID string) ([]Deploy, error) // newest first
	// ClaimLapsedPending leases pending deploys whose lease_until is before now.
	ClaimLapsedPending(ctx context.Context, now, leaseUntil time.Time, limit int) ([]Deploy, error)
	// ClaimUnpurged leases deploys whose status is one of statuses, whose purged_at is null, whose
	// end (superseded_at, else finished_at, else created_at) is at or before cutoff, and whose lease
	// is absent or lapsed. keep is how many of each site's candidates, ranked by created_at
	// descending across all of statuses, are never claimable: the reaper passes the kept-versions
	// count for ready and superseded deploys, and zero for failed ones (design 2026-09-14 section
	// 6.5). Ranking by creation keeps a draft newer than the live deploy safe until keep newer
	// versions exist.
	ClaimUnpurged(ctx context.Context, statuses []DeployStatus, cutoff, now, leaseUntil time.Time, keep, limit int) ([]Deploy, error)
	DeleteBySite(ctx context.Context, siteID string) error
}

// Token is a personal access token. The plaintext is never stored; TokenHash is its hex SHA-256.
type Token struct {
	ID         string
	UserID     string
	Name       string
	TokenHash  string
	Prefix     string // first 8 characters after "odp_", for display
	ExpiresAt  time.Time
	LastUsedAt *time.Time
	CreatedAt  time.Time
}

type TokenRepo interface {
	Create(ctx context.Context, t *Token) error // ErrConflict on a duplicate hash or id
	GetByHash(ctx context.Context, hash string) (*Token, error)
	ListByUser(ctx context.Context, userID string) ([]Token, error) // newest first
	// Delete removes the token only when it belongs to userID, and answers ErrNotFound otherwise, so a
	// user cannot learn whether another user's token id exists.
	Delete(ctx context.Context, id, userID string) error
	TouchUsed(ctx context.Context, id string, at time.Time) error
}

// RoleViewer is the one grant role this release knows. Editors, deferred (docs/design/deferred-tasks.md
// section 1), would add a value here rather than a second table.
const RoleViewer = "viewer"

// Grant is one person's access to a restricted site. Email is canonical and is the invitation key;
// UserID is nil until the address has a user row, and access is decided by UserID alone.
type Grant struct {
	SiteID  string
	Email   string
	UserID  *string
	Role    string
	AddedBy string
	AddedAt time.Time
}

// GrantRepo stores who may see a restricted site. Grants are never cached anywhere, so a removal
// takes effect on the next request on every replica.
type GrantRepo interface {
	// Add stores CanonicalEmail(g.Email) and, when a user row holds that address, fills user_id at
	// once; g is left alone. An empty Role stores RoleViewer. ErrConflict when the site already has
	// a grant for the address.
	Add(ctx context.Context, g *Grant) error
	// Remove deletes the grant for the canonical form of email. ErrNotFound when there is none.
	Remove(ctx context.Context, siteID, email string) error
	ListBySite(ctx context.Context, siteID string) ([]Grant, error) // oldest first
	// Has reports whether userID holds a resolved grant on the site.
	Has(ctx context.Context, siteID, userID string) (bool, error)
	// ResolveForUser fills user_id on every unresolved grant for the canonical form of email. The
	// login path calls it, so a share made before the invitee's first login opens on that login.
	ResolveForUser(ctx context.Context, userID, email string) error
	DeleteBySite(ctx context.Context, siteID string) error
}

// Comment is one member's remark on a site. Body is text; nothing interprets it.
type Comment struct {
	ID        string
	SiteID    string
	UserID    string
	Body      string
	CreatedAt time.Time
}

// SocialSummary is what a site representation says about reactions: the counts everyone sees and
// the two facts about the viewer. It is computed for a page of sites in one query (D29).
type SocialSummary struct {
	Likes          int
	Comments       int
	LikedByMe      bool
	BookmarkedByMe bool
}

// SocialRepo stores likes, bookmarks and comments. Every reaction write is idempotent, so a repeated
// PUT or DELETE cannot leave the tables in a state one request did not intend.
type SocialRepo interface {
	Like(ctx context.Context, siteID, userID string, at time.Time) error
	Unlike(ctx context.Context, siteID, userID string) error
	Bookmark(ctx context.Context, siteID, userID string, at time.Time) error
	Unbookmark(ctx context.Context, siteID, userID string) error
	AddComment(ctx context.Context, c *Comment) error // ErrConflict on a duplicate id
	GetComment(ctx context.Context, id string) (*Comment, error)
	DeleteComment(ctx context.Context, id string) error // ErrNotFound when gone
	// ListComments pages a site's comments oldest first, on (created_at, id). The cursor is opaque
	// and ErrInvalidCursor for anything this store did not issue.
	ListComments(ctx context.Context, siteID string, opts ListOptions) (Page[Comment], error)
	// ListBookmarked pages the live sites userID has bookmarked, newest bookmark first, with
	// ListOptions.VisibleTo applied like any other list, so a bookmark on a site later made private
	// drops out rather than naming it.
	ListBookmarked(ctx context.Context, userID string, opts ListOptions) (Page[Site], error)
	// Summaries answers for every site id given, in one round trip. A site with no reactions is in
	// the map with zeroes, so a caller can index without checking.
	Summaries(ctx context.Context, siteIDs []string, viewerID string) (map[string]SocialSummary, error)
	DeleteBySite(ctx context.Context, siteID string) error
}

// Store is the root. Tx runs fn against a transaction-scoped Store; returning an error rolls back.
type Store interface {
	Users() UserRepo
	Identities() IdentityRepo
	Sites() SiteRepo
	Deploys() DeployRepo
	Tokens() TokenRepo
	Grants() GrantRepo
	Social() SocialRepo
	Tx(ctx context.Context, fn func(tx Store) error) error
	// Savepoint runs fn against a nested scope of the transaction it is called in, so that a
	// statement fn makes which fails does not take the transaction around it with it. Returning an
	// error from fn rolls that scope back and returns the error unwrapped, and the transaction is
	// usable afterwards. Outside a transaction it is ErrOutsideTx rather than a boundary that is not
	// there.
	//
	// It exists for one shape: an insert whose unique violation is a retry rather than a fault,
	// which is what a generated slug's collision is. On Postgres a failed statement aborts the whole
	// transaction, so without a boundary the second attempt fails with "current transaction is
	// aborted" instead of taking the free name that is sitting there, and every attempt after it
	// fails the same way. SQLite does not need one, and gets one anyway, so that a retry loop
	// behaves the same on both drivers rather than one of them getting away with it.
	Savepoint(ctx context.Context, fn func(tx Store) error) error
	Migrate(ctx context.Context) error
	Ping(ctx context.Context) error
	Close() error
}
