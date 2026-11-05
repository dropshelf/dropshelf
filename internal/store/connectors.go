package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Connectors (design 2026-10-26): sources an admin connects, the queries a drop's version declares,
// their approvals per drop, and run counters per day.

// A grant's rules: its policy, and which drops may run queries under it (grants addendum 10). The
// open policy serves a query at once; package connector names the policies there are.
const (
	PolicyOpen = "open"

	GrantVisibilityAny        = "any"
	GrantVisibilityRestricted = "restricted"
)

// Query approval states (design section 8.6). Blocked is set and lifted only by a scope change.
const (
	QueryApproved = "approved"
	QueryPending  = "pending"
	QueryDenied   = "denied"
	QueryBlocked  = "blocked"
)

// ScopeEntry is a schema, or one table or view in it. Database is set on Snowflake and empty on
// Postgres (design section 6.6).
type ScopeEntry struct {
	Database string `json:"database,omitempty"`
	Schema   string `json:"schema"`
	Table    string `json:"table,omitempty"`
}

// Grant kinds (grants addendum, section 2): a person by email, or every member; package connector
// names the kinds there are. GrantRole names a binding to the source's whole role, which only an
// admin's deploy makes; no grant row has it.
const (
	GrantEmail    = "email"
	GrantEveryone = "everyone"
	GrantRole     = "role"
)

// SourceGrant is who may use a source and what they may read: everything the role reads (All), or
// the schemas and tables in Scope. A grant is named by its kind and value.
type SourceGrant struct {
	// ID is the grant's own: a save keeps it, so changing who the grant is for keeps its queries.
	// Empty on a grant not saved yet; the store gives it one.
	ID    string       `json:"id,omitempty"`
	Kind  string       `json:"kind"`
	Value string       `json:"value"`
	All   bool         `json:"all"`
	Scope []ScopeEntry `json:"scope,omitempty"`
	// Policy is open (a query under the grant is approved at deploy) or another policy package
	// connector names; Visibility is any or restricted (only restricted and private drops may use it). The
	// store writes an empty one as open and any (grants addendum 10).
	Policy     string `json:"policy"`
	Visibility string `json:"visibility"`
	// Note is the admin's own words on why the grant is there; nobody else sees it.
	Note string `json:"note,omitempty"`
}

// GrantRef names a grant a query is bound to, or the role (Kind GrantRole, Value empty). A binding
// carries the grant's ID, which is what it is matched by, so a grant given to someone else keeps its
// queries; Kind and Value say who it was for when the query was bound, and a reader shows the
// grant's present grantee in their place while the grant exists.
type GrantRef struct {
	ID    string `json:"id,omitempty"`
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

// Names reports whether r is g, by the grant's id; the role names no grant.
func (r GrantRef) Names(g SourceGrant) bool { return r.ID != "" && r.ID == g.ID }

// RefOf is a binding to g.
func RefOf(g SourceGrant) GrantRef { return GrantRef{ID: g.ID, Kind: g.Kind, Value: g.Value} }

// ConnectorSource is one connected database. Exactly one of SecretSealed and SecretRef is set.
type ConnectorSource struct {
	ID, Name, Kind, Driver string
	// Config is the driver's non-secret fields.
	Config        json.RawMessage
	SecretSealed  []byte
	SecretRef     string
	CacheDefault  time.Duration
	CacheMin      time.Duration
	Timeout       time.Duration
	MaxRows       int
	MaxConcurrent int
	MaxBytes      int64
	// Grants are filled by every read; CreateSource stores them, and SetGrants replaces them and
	// moves GrantsVersion.
	Grants        []SourceGrant
	GrantsVersion int64
	CreatedBy     string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// DropQuery is one named query of one version, as its queries file declared it. SQL is the
// author's text; SQLHash keys its approval (design section 8.5).
type DropQuery struct {
	DeployID, Name, SourceID, SQL, SQLHash string
	Params                                 json.RawMessage
	ViewerParams                           []string
	// Cache is the query's own cache time; nil means the source's default.
	Cache   *time.Duration
	Columns json.RawMessage
	// Relations are what the planner reported the query reads, and Named the relations its text
	// names, each [{database?, schema, name}]; BoundTo is the grant or grants it runs under.
	Relations, Named json.RawMessage
	BoundTo          []GrantRef
}

// QueryApproval is a query's state in one drop, keyed by drop, source and hash, so it carries across
// versions until the SQL or its parameters change (design section 8.6).
type QueryApproval struct {
	DropID, SourceID, SQLHash, State, Reason, PriorState, DecidedBy, FirstName string
	// Note is the admins' own words on the query, kept across decisions; only admins see it.
	Note      string
	DecidedAt time.Time
}

// QueryStat is one day of one query's runs. DropID is "-" for run_query.
type QueryStat struct {
	DropID, SourceID, SQLHash string
	Day                       time.Time
	Runs, CacheHits, Errors   int64
	TotalMS, MaxMS            int64
	LastRunAt                 *time.Time
	LastError                 string
}

// SourceQuery is one distinct query of a source in one drop, with its SQL and approval, for a scope
// re-check.
type SourceQuery struct {
	DropID, DropSlug, SQLHash, SQL, State, PriorState string
	Params                                            json.RawMessage
	// BoundTo is what the query runs under in the same version as SQL: the serving one, else the
	// newest, an upload still in flight included.
	BoundTo []GrantRef
}

// ServedQuery is one query a drop serves on a source, as a re-check needs it: its approval, and the
// row of its serving version (the live version when it has the query, else the newest kept one).
type ServedQuery struct {
	DropID, DropSlug, SourceID, SQLHash, Name, State, PriorState string
	Reason, DeployedBy                                           string
	Relations, Named                                             json.RawMessage
	BoundTo                                                      []GrantRef
}

// SourceUsage is a source's footprint on the admin's list: the drops out of the trash with a kept
// version (live, ready or superseded, not purged) that reads it, their queries waiting for an
// admin, and the errors of its runs on one day.
type SourceUsage struct {
	Drops, Waiting int
	ErrorsDay      int64
}

// ApprovalRow is one line of the admin's Queries list.
type ApprovalRow struct {
	QueryApproval
	DropSlug, SourceName, SQL, DeployedBy string
	// BoundTo is what the query runs under, from the same version as SQL.
	BoundTo []GrantRef
	// Stats7d sums the seven days up to ApprovalListOptions.Now.
	Stats7d QueryStat
}

// ApprovalListOptions filters the Queries list. Now anchors the seven days of stats; zero is the
// clock.
type ApprovalListOptions struct {
	SourceID, DropID, State string
	// Under, when set, keeps the queries bound to the role, or to any of its grants.
	Under  *BoundUnder
	Limit  int
	Cursor string
	Now    time.Time
}

// BoundUnder is what the Queries list is filtered to: the role, or grants by id.
type BoundUnder struct {
	Role bool
	IDs  []string
}

// ErrSourceInUse is a delete of a source a kept version still names.
var ErrSourceInUse = errors.New("store: source is used by a kept version")

// InUseError names the drops whose kept versions use the source.
type InUseError struct{ Slugs []string }

func (e *InUseError) Error() string {
	return "store: source is used by a kept version of " + strings.Join(e.Slugs, ", ")
}
func (e *InUseError) Is(target error) bool { return target == ErrSourceInUse }

type ConnectorRepo interface {
	// CreateSource stores the source and its grants. ErrConflict on a taken name.
	CreateSource(ctx context.Context, s *ConnectorSource) error
	// UpdateSource writes every field but its grants, CreatedBy and CreatedAt. ErrNotFound when missing.
	UpdateSource(ctx context.Context, s *ConnectorSource) error
	GetSource(ctx context.Context, id string) (*ConnectorSource, error)
	GetSourceByName(ctx context.Context, name string) (*ConnectorSource, error)
	ListSources(ctx context.Context) ([]ConnectorSource, error)
	// DeleteSource refuses with an *InUseError while a version that is not purged names the source,
	// and removes the purged versions' rows with it. ErrNotFound when missing.
	DeleteSource(ctx context.Context, id string) error
	// SetGrants replaces a source's grants while its grants version is still want, and answers the
	// new version; ErrConflict when it moved, and then nothing changes.
	SetGrants(ctx context.Context, sourceID string, g []SourceGrant, want int64) (int64, error)
	// GrantsVersion is the source's grants version now, for a deploy's check inside its transaction.
	GrantsVersion(ctx context.Context, sourceID string) (int64, error)

	PutDeployQueries(ctx context.Context, deployID string, qs []DropQuery) error
	DeployQueries(ctx context.Context, deployID string) ([]DropQuery, error)
	// DeployQuery is ErrNotFound when the version declares no such query.
	DeployQuery(ctx context.Context, deployID, name string) (*DropQuery, error)
	// DeleteDeployQueries is what purging a version does to its queries.
	DeleteDeployQueries(ctx context.Context, deployID string) error

	// EnsureApproval inserts a when no row holds its key, and either way leaves the stored row in a.
	EnsureApproval(ctx context.Context, a *QueryApproval) (created bool, err error)
	GetApproval(ctx context.Context, dropID, sourceID, hash string) (*QueryApproval, error)
	// SetApproval writes state, reason, prior_state, decided_by and decided_at. ErrNotFound when missing.
	SetApproval(ctx context.Context, a *QueryApproval) error
	// SetApprovalNote sets an approval's note, and nothing else. ErrNotFound when missing.
	SetApprovalNote(ctx context.Context, dropID, sourceID, hash, note string) error
	// SetApprovalIf is SetApproval only while the row's state is still want; it reports whether it wrote.
	SetApprovalIf(ctx context.Context, a *QueryApproval, want string) (bool, error)
	// ListApprovals is newest decision first.
	ListApprovals(ctx context.Context, opts ApprovalListOptions) (Page[ApprovalRow], error)
	QueriesForSource(ctx context.Context, sourceID string) ([]SourceQuery, error)
	// ResealSecret writes a source's sealed credential alone, and only while it is still from, so a
	// reseal never reverts an admin's change made since it read the source. It reports whether it wrote.
	ResealSecret(ctx context.Context, sourceID string, from, to []byte) (bool, error)
	// SourceUsage is every source's usage, keyed by source id, with the errors of day (UTC).
	SourceUsage(ctx context.Context, day time.Time) (map[string]SourceUsage, error)
	// PlannedQuery is what the newest version holding a drop's query recorded: its columns, its
	// relations and the relations its text names. ErrNotFound when no version holds it.
	PlannedQuery(ctx context.Context, dropID, sourceID, hash string) (columns, relations, named json.RawMessage, err error)
	// ServedQueries is every approval on the source that is not denied and that some version serves,
	// with that version's row.
	ServedQueries(ctx context.Context, sourceID string) ([]ServedQuery, error)
	// ServedByDrop is ServedQueries for one drop, across its sources.
	ServedByDrop(ctx context.Context, dropID string) ([]ServedQuery, error)

	// AddStats adds counters into the day's rows, keeping the larger MaxMS and the later run.
	AddStats(ctx context.Context, rows []QueryStat) error
	DeleteStatsBefore(ctx context.Context, day time.Time) (int, error)
	// DeleteByDrop removes a drop's approvals and stats, for the drop purge.
	DeleteByDrop(ctx context.Context, dropID string) error
	// NotifyInvalidation announces payload to every replica's runtime; inside a transaction it is
	// sent when the transaction commits.
	NotifyInvalidation(ctx context.Context, payload string) error
}
