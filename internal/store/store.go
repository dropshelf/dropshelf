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
)

type User struct {
	ID          string
	Email       string
	Name        string
	Picture     string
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

type Site struct {
	ID              string
	Slug            string
	OwnerID         string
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
	DeploySuperseded DeployStatus = "superseded"
	DeployFailed     DeployStatus = "failed"
)

type Deploy struct {
	ID           string
	SiteID       string
	Status       DeployStatus
	FileCount    int
	TotalBytes   int64
	Source       string // web, api; v1 adds cli, mcp
	CreatedBy    string
	Error        string
	CreatedAt    time.Time
	FinishedAt   *time.Time
	SupersededAt *time.Time
	PurgedAt     *time.Time
	LeaseUntil   *time.Time
}

// ListOptions paginate and filter list calls. Cursor is opaque; an empty cursor starts at the newest row.
type ListOptions struct {
	Limit  int
	Cursor string
	Query  string // case-insensitive substring match on slug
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
// There is deliberately no whole-row write. Two writers touch a user row concurrently: a login owns
// the profile columns, an admin owns disabled_at. Each reads the row before it writes, and under
// Postgres READ COMMITTED that read takes no row lock, so a whole-row write would carry the other
// writer's stale value back to the database and silently revert its commit. The two methods below
// hold disjoint columns, which is what makes the interleaving harmless.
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
}

type IdentityRepo interface {
	Get(ctx context.Context, subject string) (*Identity, error)
	Create(ctx context.Context, id *Identity) error
	Touch(ctx context.Context, subject string, at time.Time) error
}

// SiteRepo stores one row per site. Two writers touch a live row concurrently, and what keeps their
// interleaving harmless is that they hold disjoint columns:
//
//   - The flip in internal/deploy owns current_deploy_id. It re-reads the site and the deploy inside
//     the transaction that writes them, and the id it writes is the deploy it has just made live, so
//     the column goes from null to a deploy id once and then only forward. It is never written back
//     to null, and a site has at most one pending deploy at a time, which is what serialises one
//     flip against the next.
//   - The retention change in internal/api owns retention_days and expires_at, and writes them
//     through SetRetention. The deploy pointer is not on that path at all.
//
// internal/serve rests on the first of those. It reads a site's newest deploy and then the site's
// row, so a row that says nothing is serving is known to have said so when the deploy was read, and
// the two observations describe one moment. What holds that up is this interface rather than the
// deploy path's own care, which is why Update refuses to run outside a transaction and why the
// retention change has a method of its own instead of writing the row back whole.
//
// The lifecycle columns (deleted_at, deleted_reason, lease_until) belong to SoftDelete, ClaimExpired
// and ClaimForPurge; nothing else writes them.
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
	// Update writes the mutable columns of a live row by id, all of them from s: slug, owner_id,
	// current_deploy_id, retention_days, expires_at and updated_at. It leaves the lifecycle columns
	// (deleted_at, deleted_reason, lease_until) to the methods below and returns ErrNotFound when the
	// row is missing or already soft-deleted, so a stale Site cannot resurrect it or clear its lease.
	//
	// It is the only method that writes current_deploy_id, and it may be called only on a Site the
	// caller re-read inside the transaction it is writing in. There is no version guard: every column
	// above is carried from s, so a caller holding a row read earlier reverts whatever committed in
	// between. That is not hypothetical. The retention change did exactly this, and a deploy flipping
	// inside its request had its pointer written back to null, which left a published site answering
	// "nothing is serving" on every replica; the redeploy variant put a site back on a deploy the
	// reaper then purged.
	//
	// So a call outside a transaction is ErrWholeRowOutsideTx rather than a lost update nobody sees.
	// That leaves one caller, the flip in internal/deploy, which re-reads both rows in its own
	// transaction. Any other caller wants a field-scoped write, and SetRetention is the one this
	// interface has; adding another is the cheaper answer than widening this one.
	Update(ctx context.Context, s *Site) error
	// SetRetention writes retention_days, expires_at and updated_at of a live row by id, and nothing
	// else. A nil days is pinned retention, and a nil expiresAt goes with it. ErrNotFound when the row
	// is missing or already soft-deleted.
	//
	// It takes the two fields rather than a Site so that there is no column a caller could carry into
	// it by accident: a stale copy of the row cannot revert the deploy pointer, the slug, the owner or
	// the lifecycle columns, because none of them is on this path. It needs no transaction for the
	// same reason, which is what lets the retention change read, decide and write without holding one.
	SetRetention(ctx context.Context, id string, days *int, expiresAt *time.Time, at time.Time) error
	// SoftDelete sets deleted_at and the reason. ErrNotFound when the row is missing or already deleted.
	SoftDelete(ctx context.Context, id, reason string, at time.Time) error
	// ClaimExpired atomically marks up to limit expired live sites as deleted with ReasonExpired and returns them.
	ClaimExpired(ctx context.Context, now time.Time, limit int) ([]Site, error)
	// ClaimForPurge atomically leases up to limit soft-deleted sites whose deleted_at is at or before
	// deletedBefore and whose lease is absent or lapsed. The cutoff is the grace period between expiry
	// and purge: other replicas hold a deleted site in their slug cache for its TTL, and purging inside
	// that window makes them answer 503 for a site that should be a 404.
	ClaimForPurge(ctx context.Context, deletedBefore, now, leaseUntil time.Time, limit int) ([]Site, error)
	HardDelete(ctx context.Context, id string) error
}

type DeployRepo interface {
	Create(ctx context.Context, d *Deploy) error // ErrConflict when the site already has a pending deploy
	Get(ctx context.Context, id string) (*Deploy, error)
	Update(ctx context.Context, d *Deploy) error // whole row by id
	RenewLease(ctx context.Context, id string, until time.Time) error
	ListBySite(ctx context.Context, siteID string) ([]Deploy, error) // newest first
	// ClaimLapsedPending leases pending deploys whose lease_until is before now.
	ClaimLapsedPending(ctx context.Context, now, leaseUntil time.Time, limit int) ([]Deploy, error)
	// ClaimUnpurged leases deploys of the given status with purged_at null whose superseded_at (or finished_at
	// for failed deploys) is at or before the cutoff, and whose lease is absent or lapsed.
	ClaimUnpurged(ctx context.Context, status DeployStatus, cutoff, now, leaseUntil time.Time, limit int) ([]Deploy, error)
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

// Store is the root. Tx runs fn against a transaction-scoped Store; returning an error rolls back.
type Store interface {
	Users() UserRepo
	Identities() IdentityRepo
	Sites() SiteRepo
	Deploys() DeployRepo
	Tokens() TokenRepo
	Tx(ctx context.Context, fn func(tx Store) error) error
	Migrate(ctx context.Context) error
	Ping(ctx context.Context) error
	Close() error
}
