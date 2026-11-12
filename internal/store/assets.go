package store

import (
	"context"
	"time"
)

// Asset statuses (design 2026-10-04 section 15). A pending asset is a reservation whose bytes already
// count against the drop's cap while the upload streams; a ready one is served.
const (
	AssetPending = "pending"
	AssetReady   = "ready"
)

// Asset is one asset a drop's visitor uploaded. Its object is at deploy.AssetKey(DropID, ID).
type Asset struct {
	DropID, ID, Name, ContentType string
	Size                          int64
	SHA256                        string // empty while pending
	Status                        string
	CreatedBy                     string
	CreatedAt                     time.Time
}

// AssetQuery is one page of a drop's ready assets: CreatedBy filters by uploader, After is the cursor a
// previous page returned.
type AssetQuery struct {
	CreatedBy string
	Limit     int
	After     string
}

// AssetPage is a page of assets and the cursor of the next, "" on the last.
type AssetPage struct {
	Items []Asset
	Next  string
}

type AssetRepo interface {
	// Reserve inserts f as pending and adds f.Size to the drop's usage, both or neither, under a
	// conditional update that refuses with *QuotaExceeded{Quota: "assets"} when usage + f.Size > maxBytes.
	Reserve(ctx context.Context, f *Asset, maxBytes int64) error
	// MarkReady sets a pending row ready with its hash. ErrNotFound when there is no pending row: the
	// reaper released it, so the upload abandons its object rather than answer for an asset that is gone.
	MarkReady(ctx context.Context, dropID, id, sha256 string) error
	// Release deletes the row, pending or ready, and subtracts its size from usage in one
	// transaction. ErrNotFound when there is no row, so a second release frees nothing.
	Release(ctx context.Context, dropID, id string) error
	// ReleasePending is Release for a row that is still pending, and ErrNotFound for any other, so the
	// reaper sweeping a stale reservation can never take an asset whose upload has just finished.
	ReleasePending(ctx context.Context, dropID, id string) error
	// Get answers the row whatever its status. ErrNotFound when missing.
	Get(ctx context.Context, dropID, id string) (*Asset, error)
	// List answers ready assets, newest first (created_at, then id, descending), one page.
	// ErrInvalidCursor for a cursor this store did not issue.
	List(ctx context.Context, dropID string, q AssetQuery) (AssetPage, error)
	// Usage answers the drop's reserved and stored bytes.
	Usage(ctx context.Context, dropID string) (int64, error)
	// ListStalePending answers pending rows created before cutoff, oldest first, at most limit.
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]Asset, error)
	DeleteByDrop(ctx context.Context, dropID string) error
}

// DropLimits is one drop's own limits (design 2026-10-04 section 14.1); nil is the instance
// default.
type DropLimits struct {
	DropID string
	// MaxAssetSize is one asset; MaxAssetBytes is every asset on the drop together, which the instance
	// spells platform.assets.maxBytesPerDrop; MaxDocBytes is the drop's database.
	MaxAssetSize, MaxAssetBytes, MaxDocBytes *int64
}

type DropLimitsRepo interface {
	// Get answers the drop's own limits, every field nil when it has none.
	Get(ctx context.Context, dropID string) (*DropLimits, error)
	// Set replaces the drop's own limits, or deletes the row when every field is nil.
	Set(ctx context.Context, l *DropLimits) error
	DeleteByDrop(ctx context.Context, dropID string) error
}
