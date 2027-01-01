// Package connector lets a drop read company data through sources an admin connects (design
// 2026-10-26). It holds what every kind of connector shares: the driver interface, the queries file
// and its placeholders, sealing, scope and access, and the per-replica runtime. A driver lives in a
// package of its own and registers itself; nothing outside a driver knows which database it is.
//
// The package imports store, auth, config and obs only, never admin, deploy or serve.
package connector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// BindStyle is how a driver binds parameters: Postgres numbers them and reuses a number for every
// use of a name; Snowflake takes one positional value per occurrence.
type BindStyle int

const (
	BindNumbered BindStyle = iota
	BindPositional
)

// Driver talks to one product within a kind (design section 12).
type Driver interface {
	Name() string // "postgres", "snowflake"
	Kind() string // "sql"
	Bind() BindStyle
	ValidateConfig(cfg json.RawMessage) error
	ValidateSecret(secret []byte) error
	// DeniedFunctions are functions that read data a plan does not show or that belongs to other
	// queries; a query calling one is refused at deploy (design section 8.4).
	DeniedFunctions() []DenyRule
	// DeniedRelations are relations no query may read whatever the scope says.
	DeniedRelations() []DenyRule
	Open(ctx context.Context, cfg json.RawMessage, secret []byte, o OpenOptions) (Source, error)
}

// DenyRule matches a lowercased name exactly, or every name starting with Name when Prefix is set.
type DenyRule struct {
	Name   string
	Prefix bool
}

// Matches reports whether the rule covers name, compared lowercased.
func (r DenyRule) Matches(name string) bool {
	if r.Prefix {
		return len(name) >= len(r.Name) && equalFold(name[:len(r.Name)], r.Name)
	}
	return equalFold(name, r.Name)
}

// RunInfo says which drop and query a run is for: Snowflake tags its query history with it.
// RunQueryInfo is an ad hoc run.
type RunInfo struct{ DropSlug, Query string }

var RunQueryInfo = RunInfo{DropSlug: "-", Query: "run_query"}

type OpenOptions struct {
	MaxConns int
	Timeout  time.Duration
}

// Source is one open connection pool to a source's database.
type Source interface {
	Ping(ctx context.Context) error
	// Catalog lists what the role can read: schemas, tables, views and their columns, never rows.
	Catalog(ctx context.Context) (Catalog, error)
	// Check is ErrNotReadOnly unless q is one read-only SELECT, and otherwise the relations its plan reads.
	Check(ctx context.Context, q Prepared) (Relations, error)
	// Describe is the columns q returns.
	Describe(ctx context.Context, q Prepared) ([]Column, error)
	// Run streams q's answer into w, within lim: ErrTooManyRows, ErrTooLarge, ErrTimeout.
	Run(ctx context.Context, q Prepared, args []any, lim Limits, info RunInfo, w RowWriter) error
	Close() error
}

// Relation is a table or view, fully qualified as the database spells it. Database is empty on
// Postgres, whose source names one database.
type Relation struct {
	Database string `json:"database,omitempty"`
	Schema   string `json:"schema"`
	Name     string `json:"name"`
}

func (r Relation) String() string {
	if r.Database != "" {
		return r.Database + "." + r.Schema + "." + r.Name
	}
	return r.Schema + "." + r.Name
}

type Relations []Relation

// CatalogRelation is one table or view the role can read. DependsOn is what a view reads.
type CatalogRelation struct {
	Relation
	View      bool
	Columns   []Column
	DependsOn []Relation
}

type Catalog struct{ Relations []CatalogRelation }

// ColumnType is the portable type a page sees (design section 9).
type ColumnType string

const (
	TypeString    ColumnType = "string"
	TypeInt       ColumnType = "int"
	TypeNumber    ColumnType = "number"
	TypeBool      ColumnType = "bool"
	TypeDate      ColumnType = "date"
	TypeTimestamp ColumnType = "timestamp"
	TypeJSON      ColumnType = "json"
	TypeBytes     ColumnType = "bytes"
)

type Column struct {
	Name string     `json:"name"`
	Type ColumnType `json:"type"`
}

type Limits struct {
	MaxRows  int
	MaxBytes int64
	Timeout  time.Duration
}

// RowWriter receives an answer: the columns once, then each row's values in column order.
type RowWriter interface {
	Columns([]Column) error
	Row([]any) error
}

var (
	ErrTimeout     = errors.New("connector: the query ran out of time")
	ErrTooManyRows = errors.New("connector: the query returned more rows than the source allows")
	ErrTooLarge    = errors.New("connector: the query's answer is larger than the source allows")
	ErrNotReadOnly = errors.New("connector: only a single SELECT (or WITH ... SELECT) is accepted")
)

// ReadLimitError is ErrTooLarge for an answer the server stopped reading at a limit of its own,
// before the source's limit on what is kept came into it. Limit is that limit, in bytes, so the
// failure can name the limit that was passed.
type ReadLimitError struct{ Limit int64 }

func (e *ReadLimitError) Error() string {
	return fmt.Sprintf("connector: the answer is larger than the %d bytes this server reads of one", e.Limit)
}

// Is makes a ReadLimitError an ErrTooLarge to everything that only asks whether an answer was too large.
func (e *ReadLimitError) Is(target error) bool { return target == ErrTooLarge }

// DeniedFunctionError is a query whose plan calls a denied function: the lexer's check found
// nothing, and the database's own plan did (design section 8.4).
type DeniedFunctionError struct{ Name string }

func (e *DeniedFunctionError) Error() string {
	return "connector: the query calls " + e.Name + ", which reads data outside what dropshelf can check"
}

// CalledFunctions is every function text calls, lowercased, read with the same rules as a query's
// SQL. Drivers use it on the expressions of a plan.
func CalledFunctions(text string) []string { return scanSQL(text).called }

// DeniedCall is the first of names that rules deny, or "".
func DeniedCall(names []string, rules []DenyRule) string {
	for _, n := range names {
		for _, r := range rules {
			if r.Matches(n) {
				return n
			}
		}
	}
	return ""
}

// SourceError is the database's own message. It can name tables and columns, so only a drop's
// managers on a preview address see it (design section 9).
// Errors of a source that signs each member in, whatever its kind.
var (
	// ErrNotConnected is a member with no connection to the source.
	ErrNotConnected = errors.New("connector: not connected to the source")
	// ErrNeedsReauth is a connection the source no longer accepts: the member signs in again.
	ErrNeedsReauth = errors.New("connector: sign in to the source again")
	// ErrToolNotAllowed is a tool the source does not let a drop call: not on its list, or one
	// that does not say of itself that it only reads.
	ErrToolNotAllowed = errors.New("connector: the source does not allow this tool")
	// ErrToolFailed is a tool that ran and reported an error; it wraps the tool's own words.
	ErrToolFailed = errors.New("connector: the tool reported an error")
)

type SourceError struct{ Msg string }

func (e *SourceError) Error() string { return "connector: the source failed: " + e.Msg }

// ParamType is a declared parameter's type (design section 8.1).
type ParamType string

const (
	ParamString    ParamType = "string"
	ParamInt       ParamType = "int"
	ParamNumber    ParamType = "number"
	ParamBool      ParamType = "bool"
	ParamDate      ParamType = "date"
	ParamTimestamp ParamType = "timestamp"
	ParamEnum      ParamType = "enum"
)

// Param is one declared parameter. Values are an enum's; Default is the text of the default, or nil
// when the parameter is required.
type Param struct {
	Name    string    `json:"name"`
	Type    ParamType `json:"type"`
	Values  []string  `json:"values,omitempty"`
	Default *string   `json:"default,omitempty"`
}

// Prepared is a query ready for a driver: SQL with the driver's placeholders, Binds naming the
// value each placeholder takes in order, the declared Params and the viewer parameters it uses.
type Prepared struct {
	SQL          string
	Binds        []string
	Params       []Param
	ViewerParams []string
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Driver{}
)

// Register adds a driver; a driver package calls it from init. A second driver of one name panics,
// which is a build mistake rather than a runtime condition.
func Register(d Driver) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := registry[d.Name()]; dup {
		panic("connector: driver " + d.Name() + " registered twice")
	}
	registry[d.Name()] = d
}

func LookupDriver(name string) (Driver, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	d, ok := registry[name]
	return d, ok
}

// DriverNames is every registered driver, sorted.
func DriverNames() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
